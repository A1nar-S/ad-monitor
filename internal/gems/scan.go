package gems

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/A1nar-S/advertisiment-monitoring/internal/events"
	"github.com/A1nar-S/advertisiment-monitoring/internal/gems/gemsdb"
	"github.com/A1nar-S/advertisiment-monitoring/internal/platform/textutil"
	"github.com/A1nar-S/advertisiment-monitoring/internal/sources"
)

// Store is what a scan reads of the stored listings. Ingest owns them: a
// scan sends what it saw through Scanner.Keep and Scanner.KeepAdPage.
type Store interface {
	// UnseenSince lists active ads not seen since since (Source, ExternalID,
	// Feed and Location only).
	UnseenSince(ctx context.Context, source string, since time.Time) ([]events.ListingDiscovered, error)
	// Stored lists every stored ad of source with a price whose Location
	// starts with location, ad-page details merged.
	Stored(ctx context.Context, source, location string) ([]Item, error)
	// CountSeenSince counts the ads among ids stored or seen at or after
	// since: how far ingest has kept up with a crawl.
	CountSeenSince(ctx context.Context, source string, ids []string, since time.Time) (int, error)
}

// Scanner runs the scans admins request, one at a time. A full scan has
// two passes: it reads every listing of the category's feed and rates each
// from what the list shows (saved at once, so the finder is usable), then
// reads the ad page of every potential buy not read before (the category's
// Candidate) and rates everything again. A recalculation (Rate) skips the
// list pages: the stored listings are rated, then pass 2 as above.
type Scanner struct {
	Service *Service
	Store   Store
	// Keep hands ingest an ad the crawl saw (Scanned set: stored, not
	// announced); KeepAdPage what an ad page showed, or that the ad is gone.
	Keep       func(context.Context, events.ListingDiscovered) error
	KeepAdPage func(context.Context, events.AdPageRead) error
	// AwaitStored bounds the wait for ingest to store a crawl before rating
	// it; 0 = 5 minutes.
	AwaitStored time.Duration
	Sources     sources.Registry
	// Wait spaces a source's requests; shared with its regular scraping,
	// so a scan does not double the load on the site.
	Wait func(ctx context.Context, source string) bool
	// DetailGap is an extra pause before each ad page, on top of Wait,
	// stretched by up to half again at random.
	DetailGap time.Duration
	// Sleep pauses; nil is a real sleep. Tests skip the waiting.
	Sleep func(ctx context.Context, d time.Duration) bool
	// MaxPages caps a scan; one that reaches it marks nothing sold.
	MaxPages  int
	PollEvery time.Duration
	// RerateEvery queues a recalculation (Rate) of a category this long
	// after its last scan finished, so the finder follows what the regular
	// scraping stores: new and changed ads rated, new candidates' ad pages
	// read (a removed one is found sold then). Ads sold meanwhile are only
	// all found by a full scan. Only a category an admin scanned once is
	// kept up; 0 = never.
	RerateEvery time.Duration
	// FullEvery queues a full scan of a category this long after the last one
	// began, so ads that ended, were replaced or changed do not stay in the
	// finder; as RerateEvery, only where an admin scanned once; 0 = never.
	FullEvery time.Duration
	// Now is the clock; nil is time.Now. Tests set it.
	Now func() time.Time
}

// Pass 2's manners: a longer break (20–40 s) and a save (re-rating
// everything) every 100 ad pages, and on a site pushing back (429, 403,
// 5xx) a pause of 1, 2, 4 minutes; the third push without a good read
// between ends the pass, as do 10 failed reads without one.
const (
	breakEvery   = 100
	breakFor     = 20 * time.Second // to 40 s
	saveEvery    = 100
	pushbackWait = time.Minute
	maxPushbacks = 3
	maxFailures  = 10
)

// A list page is read at most maxPageTries times, pausing as above between;
// a full scan that failed is queued again after fullRetry.
const (
	maxPageTries = 3
	fullRetry    = 3 * time.Hour
)

// scannable are the sources that can scan at least one of the service's
// categories.
func (s *Scanner) scannable() []string {
	var names []string
	for _, n := range s.Sources.Names() {
		sc, ok := s.Sources.Lookup(n).(sources.Scannable)
		if !ok {
			continue
		}
		if slices.ContainsFunc(s.Service.cats, func(c Category) bool { _, ok := sc.ScanScope(c.ID()); return ok }) {
			names = append(names, n)
		}
	}
	return names
}

// Run looks for requested scans until ctx is done. Scans left running by a
// previous run (the scraper restarted) are marked failed first.
func (s *Scanner) Run(ctx context.Context) {
	names := s.scannable()
	if len(names) == 0 {
		return
	}
	if n, err := s.Service.q.InterruptScans(ctx, names); err != nil {
		slog.Error("mark interrupted gem scans", "err", err)
	} else if n > 0 {
		slog.Info("gem scans interrupted by a restart", "scans", n)
	}
	for {
		r, err := s.Service.q.ClaimScan(ctx, names)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			s.schedule(ctx, names)
		case err != nil:
			if ctx.Err() == nil {
				slog.Error("claim gem scan", "err", err)
			}
		default:
			s.run(ctx, scanOf(r))
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(s.PollEvery):
		}
	}
}

// schedule queues what the categories of names are due: a full scan
// FullEvery after their last one, else a recalculation RerateEvery after
// their last scan of either kind. The next poll claims it.
func (s *Scanner) schedule(ctx context.Context, names []string) {
	if s.RerateEvery <= 0 && s.FullEvery <= 0 {
		return
	}
	now := time.Now()
	if s.Now != nil {
		now = s.Now()
	}
	for _, name := range names {
		sc, _ := s.Sources.Lookup(name).(sources.Scannable)
		for _, cat := range s.Service.cats {
			if _, ok := sc.ScanScope(cat.ID()); !ok {
				continue
			}
			last, ok, err := s.Service.LatestScan(ctx, name, cat.ID())
			if err != nil || !ok || last.FinishedAt == nil {
				continue // never scanned, or still going
			}
			mode := Rate
			if full, err := s.fullDue(ctx, name, cat.ID(), now); err != nil {
				slog.Warn("last full gem scan", "source", name, "category", cat.ID(), "err", err)
				continue
			} else if full {
				mode = Full
			} else if s.RerateEvery <= 0 || now.Sub(*last.FinishedAt) < s.RerateEvery {
				continue
			}
			if _, err := s.Service.RequestScan(ctx, name, cat.ID(), mode); err == nil {
				slog.Info("gem scan queued", "source", name, "category", cat.ID(), "mode", mode, "last", last.FinishedAt)
			} else if !errors.Is(err, ErrBusy) && ctx.Err() == nil {
				slog.Warn("queue gem scan", "source", name, "category", cat.ID(), "mode", mode, "err", err)
			}
		}
	}
}

// fullDue: the last full scan that got through began FullEvery ago, and the
// last one that did not ended long enough ago to try again.
func (s *Scanner) fullDue(ctx context.Context, source, category string, now time.Time) (bool, error) {
	if s.FullEvery <= 0 {
		return false, nil
	}
	r, err := s.Service.q.LastFull(ctx, gemsdb.LastFullParams{Source: source, Category: category})
	if err != nil {
		return false, err
	}
	return now.Sub(r.DoneStarted.Time) >= s.FullEvery && now.Sub(r.LastFinished.Time) >= min(fullRetry, s.FullEvery), nil
}

// outcome is what a scan did, for its record.
type outcome struct {
	gone, rated int
	complete    bool
	notes       []string // why it was not complete, or what it skipped
	// goneIDs are the ads relist found sold: ingest may not have marked
	// them yet when the scan reads the stored ones back.
	goneIDs map[string]bool
}

func (s *Scanner) run(ctx context.Context, scan Scan) {
	slog.Info("gem scan started", "id", scan.ID, "source", scan.Source, "category", scan.Category)
	out, err := s.scan(ctx, scan)
	status, msg := "done", ""
	note := strings.Join(out.notes, "; ")
	if err != nil {
		status, msg = "failed", err.Error()
		slog.Error("gem scan failed", "id", scan.ID, "err", err)
	} else {
		slog.Info("gem scan done", "id", scan.ID, "gone", out.gone, "rated", out.rated, "complete", out.complete, "note", note)
	}
	// A fresh context: a scan cut short by shutdown still records it.
	fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := s.Service.q.FinishScan(fctx, gemsdb.FinishScanParams{
		ID: scan.ID, Status: status, Gone: int32(out.gone), Rated: int32(out.rated), Error: msg,
		Complete: out.complete, Note: note,
	}); err != nil {
		slog.Error("finish gem scan", "id", scan.ID, "err", err)
	}
}

func (s *Scanner) scan(ctx context.Context, scan Scan) (outcome, error) {
	var out outcome
	cat, ok := s.Service.Category(scan.Category)
	if !ok {
		return out, fmt.Errorf("unknown category %q", scan.Category)
	}
	src, err := s.Sources.Get(scan.Source)
	if err != nil {
		return out, err
	}
	sc, ok := src.(sources.Scannable)
	var scope sources.ScanScope
	if ok {
		scope, ok = sc.ScanScope(cat.ID())
	}
	if !ok {
		return out, fmt.Errorf("%s cannot be scanned for %s", scan.Source, cat.ID())
	}

	// Pass 1: every listing, rated from the list page. A recalculation
	// rates the stored ones as they are.
	if scan.Mode != Rate {
		if err := s.relist(ctx, scan, src, cat, scope, &out); err != nil {
			return out, err
		}
	}
	items, err := s.Store.Stored(ctx, scan.Source, scope.Location)
	if err != nil {
		return out, fmt.Errorf("stored listings: %w", err)
	}
	for i := range items {
		if out.goneIDs[items[i].Listing.ExternalID] {
			items[i].Active = false
		}
	}
	r, ok := cat.Rater(src, items)
	if !ok {
		return out, fmt.Errorf("%s cannot be rated for %s", scan.Source, cat.ID())
	}
	rated, unread, err := s.save(ctx, scan, items, r)
	if err != nil {
		return out, err
	}
	out.rated = rated

	// Pass 2: the potential buys' ad pages, then everything rated again
	// (what the others are compared with changed too).
	gone, note, err := s.detail(ctx, scan, src, items, r, unread)
	out.gone += gone
	if note != "" {
		out.notes = append(out.notes, note)
	}
	// Cut short by shutdown, what was read is still saved.
	sctx := ctx
	if ctx.Err() != nil {
		var cancel context.CancelFunc
		sctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
	}
	rated, _, serr := s.save(sctx, scan, items, r)
	if serr != nil {
		return out, serr
	}
	out.rated = rated
	return out, err
}

// relist reads every list page of the category again, waits for ingest to
// store them and marks sold the listings it no longer has.
func (s *Scanner) relist(ctx context.Context, scan Scan, src sources.Source, cat Category, scope sources.ScanScope, out *outcome) error {
	before, err := s.Service.q.LastFull(ctx, gemsdb.LastFullParams{Source: scan.Source, Category: scan.Category})
	if err != nil {
		return fmt.Errorf("last full scan: %w", err)
	}
	seen, complete, err := s.crawl(ctx, scan, src, scope.Feed)
	if err != nil {
		return err
	}
	if scan.StartedAt == nil {
		return nil
	}
	if note := s.awaitStored(ctx, src.Name(), seen, *scan.StartedAt); note != "" {
		out.notes = append(out.notes, note)
	}
	if !complete {
		out.notes = append(out.notes, fmt.Sprintf("stopped after %d pages before the end; sold ones not updated", s.MaxPages))
		return nil
	}
	if before.CompleteAds > 0 && float64(len(seen)) < minSeenShare*float64(before.CompleteAds) {
		out.notes = append(out.notes, fmt.Sprintf("the site listed %d, far fewer than the %d before; sold ones not updated", len(seen), before.CompleteAds))
		return nil
	}
	var note string
	out.goneIDs, note, err = s.markGone(ctx, src, cat, *scan.StartedAt, seen)
	out.gone = len(out.goneIDs)
	if err != nil {
		return err
	}
	out.complete = note == ""
	if note != "" {
		out.notes = append(out.notes, note)
	}
	return nil
}

// errEmptyStart: the feed's first page listed nothing. A block or a layout
// change looks like that; it is never a real end.
var errEmptyStart = errors.New("the first page listed nothing; the site may be blocking us or have changed")

// crawl reads every page of feed, handing what it finds to ingest, and
// returns the IDs it saw. complete is false when it stopped at MaxPages
// rather than at the end of the feed: past the last page a site shows
// nothing, or a page again. Two such pages in a row are the end; a single
// one may be the site's hiccup.
func (s *Scanner) crawl(ctx context.Context, scan Scan, src sources.Source, feed string) (seen map[string]bool, complete bool, err error) {
	seen = map[string]bool{}
	stale := 0 // pages in a row with nothing new
	for page := 1; page <= s.MaxPages; page++ {
		ls, err := s.listPage(ctx, src, feed, page)
		if err != nil {
			return seen, false, fmt.Errorf("page %d: %w", page, err)
		}
		if len(ls) == 0 && page == 1 {
			return seen, false, errEmptyStart
		}
		fresh := 0
		for _, l := range ls {
			if seen[l.ExternalID] {
				continue
			}
			seen[l.ExternalID] = true
			fresh++
			l.Feed, l.Scanned = feed, true
			if err := s.Keep(ctx, l); err != nil {
				return seen, false, fmt.Errorf("keep %s: %w", l.ExternalID, err)
			}
		}
		if err := s.Service.q.ScanProgress(ctx, gemsdb.ScanProgressParams{ID: scan.ID, Pages: int32(page), Ads: int32(len(seen))}); err != nil {
			return seen, false, err
		}
		if fresh > 0 {
			stale = 0
		} else if stale++; stale == 2 {
			return seen, true, nil
		}
	}
	return seen, false, nil
}

// listPage reads one list page, trying again after a pause when it fails: a
// scan reads hundreds, and one the site was slow to answer must not end it.
func (s *Scanner) listPage(ctx context.Context, src sources.Source, feed string, page int) ([]events.ListingDiscovered, error) {
	for try := 1; ; try++ {
		if !s.Wait(ctx, src.Name()) {
			return nil, ctx.Err()
		}
		ls, err := src.FetchFeed(ctx, feed, page)
		if err == nil || try == maxPageTries || ctx.Err() != nil {
			return ls, err
		}
		slog.Warn("gem scan: list page unavailable", "page", page, "try", try, "err", err)
		if !s.sleep(ctx, pushbackWait<<(try-1)) {
			return nil, ctx.Err()
		}
	}
}

// Waiting for ingest: every awaitEvery, up to Scanner.AwaitStored,
// counting awaitChunk IDs per query.
const (
	awaitEvery = 2 * time.Second
	awaitChunk = 5000
)

// awaitStored waits until ingest has stored every ad the crawl saw (since
// the scan began), so they are rated with the rest; note says when it gave
// up waiting.
func (s *Scanner) awaitStored(ctx context.Context, source string, seen map[string]bool, since time.Time) (note string) {
	ids := slices.Sorted(maps.Keys(seen))
	limit := cmp.Or(s.AwaitStored, 5*time.Minute)
	deadline := time.Now().Add(limit)
	for {
		stored := 0
		for chunk := range slices.Chunk(ids, awaitChunk) {
			n, err := s.Store.CountSeenSince(ctx, source, chunk, since)
			if err != nil {
				slog.Warn("gem scan: count stored", "err", err)
				break
			}
			stored += n
		}
		if stored >= len(ids) {
			return ""
		}
		if time.Now().After(deadline) || !s.sleep(ctx, awaitEvery) {
			return fmt.Sprintf("ingest had stored %d of %d listings after %s; the rest are rated next scan", stored, len(ids), limit)
		}
	}
}

// maxGoneShare: if more of the stored listings than this went missing in
// one scan, the crawl more likely broke off (an empty page mid-feed) than
// half the market sold, so nothing is marked.
const maxGoneShare = 0.5

// minSeenShare: a crawl that saw less than this of what the last complete
// one did broke off early, whatever its end looked like.
const minSeenShare = 0.8

// markGone marks sold the category's listings the scan did not see, and
// returns them; note says so when it refused to.
func (s *Scanner) markGone(ctx context.Context, src sources.Source, cat Category, since time.Time, seen map[string]bool) (map[string]bool, string, error) {
	unseen, err := s.Store.UnseenSince(ctx, src.Name(), since)
	if err != nil {
		return nil, "", fmt.Errorf("unseen: %w", err)
	}
	var gone []events.ListingDiscovered
	for _, l := range unseen {
		if cat.Belongs(src, l) && !seen[l.ExternalID] {
			gone = append(gone, l)
		}
	}
	if len(gone) == 0 {
		return nil, "", nil
	}
	if share := float64(len(gone)) / float64(len(gone)+len(seen)); share > maxGoneShare {
		return nil, fmt.Sprintf("%d of %d stored listings were missing, too many to be sold; sold ones not updated", len(gone), len(gone)+len(seen)), nil
	}
	ids := map[string]bool{}
	for _, l := range gone {
		l.Source = src.Name()
		if err := s.KeepAdPage(ctx, events.AdPageRead{Listing: l, Gone: true}); err != nil {
			return ids, "", fmt.Errorf("mark %s sold: %w", l.ExternalID, err)
		}
		ids[l.ExternalID] = true
	}
	return ids, "", nil
}

// detail reads the ad pages of todo (the potential buys not read before,
// best first), paced by Wait plus DetailGap and backing off when the site
// pushes back. It saves the re-rated listings every saveEvery pages, so
// progress shows. A removed ad is marked sold. note says why it stopped
// early; err is only ctx's or a failed save.
func (s *Scanner) detail(ctx context.Context, scan Scan, src sources.Source, items []Item, r Rater, todo []int) (gone int, note string, err error) {
	enricher, ok := src.(sources.Enricher)
	if !ok {
		return 0, "", nil
	}
	progress := func(done int) error {
		return s.Service.q.DetailProgress(ctx, gemsdb.DetailProgressParams{ID: scan.ID, DetailTotal: int32(len(todo)), Detailed: int32(done)})
	}
	if err := progress(0); err != nil || len(todo) == 0 {
		return 0, "", err
	}
	slog.Info("gem scan: reading ad pages", "id", scan.ID, "candidates", len(todo))

	read, pushbacks, failures := 0, 0, 0
	for n, i := range todo {
		if n > 0 && n%breakEvery == 0 && !s.sleep(ctx, jittered(breakFor, 1)) {
			return gone, "", ctx.Err()
		}
		if !s.sleep(ctx, jittered(s.DetailGap, 0.5)) || !s.Wait(ctx, src.Name()) {
			return gone, "", ctx.Err()
		}
		l := items[i].Listing
		enriched, err := enricher.Enrich(ctx, l)
		switch {
		case ctx.Err() != nil:
			return gone, "", ctx.Err()
		case errors.Is(err, sources.ErrGone):
			pushbacks, failures = 0, 0
			if err := s.KeepAdPage(ctx, events.AdPageRead{Listing: l, Gone: true}); err != nil {
				slog.Warn("gem scan: mark removed", "id", l.ExternalID, "err", err)
			} else if items[i].Active {
				gone++
			}
			items[i].Active = false
			r.Update(i, items[i])
		case pushedBack(err):
			pushbacks++
			slog.Warn("gem scan: the site pushed back", "id", l.ExternalID, "err", err, "times", pushbacks)
			if pushbacks >= maxPushbacks {
				return gone, fmt.Sprintf("%s pushed back (%v); read %d of %d ad pages, the rest next scan", src.Name(), err, read, len(todo)), nil
			}
			if !s.sleep(ctx, pushbackWait<<(pushbacks-1)) {
				return gone, "", ctx.Err()
			}
		case err != nil:
			failures++
			slog.Warn("gem scan: ad page unavailable", "id", l.ExternalID, "err", err)
			if failures >= maxFailures {
				return gone, fmt.Sprintf("%d ad pages in a row failed (%v); read %d of %d, the rest next scan", failures, err, read, len(todo)), nil
			}
		default:
			pushbacks, failures = 0, 0
			if err := s.KeepAdPage(ctx, events.AdPageRead{Listing: l, Read: &enriched}); err != nil {
				slog.Warn("gem scan: keep ad page", "id", l.ExternalID, "err", err)
			}
			items[i].Listing, items[i].Detailed = enriched, true
			r.Update(i, items[i])
			read++
		}
		if err := progress(n + 1); err != nil {
			return gone, "", err
		}
		if (n+1)%saveEvery == 0 {
			if _, _, err := s.save(ctx, scan, items, r); err != nil {
				return gone, "", err
			}
		}
	}
	return gone, "", nil
}

// pushedBack: the site answered with a status that says to slow down.
func pushedBack(err error) bool {
	var h interface{ HTTPStatus() int }
	if !errors.As(err, &h) {
		return false
	}
	code := h.HTTPStatus()
	return code == 429 || code == 403 || code >= 500
}

func (s *Scanner) sleep(ctx context.Context, d time.Duration) bool {
	if s.Sleep != nil {
		return s.Sleep(ctx, d)
	}
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// jittered is d stretched by a random share of itself up to jitter.
func jittered(d time.Duration, jitter float64) time.Duration {
	return d + time.Duration(rand.Float64()*jitter*float64(d))
}

// save rates the items and replaces the gems of the scan's category with
// them, in one transaction. Each item is rated and its row written before
// the next is rated, so only one is held at a time: a whole category's rows
// (texts as JSON) are several times its listings and, held together, did
// not fit the scraper's memory. Readers see the old gems until the commit.
// rated is how many were rated; unread are the candidates whose ad page was
// not read yet, best first.
func (s *Scanner) save(ctx context.Context, scan Scan, items []Item, r Rater) (rated int, unread []int, err error) {
	type candidate struct {
		item  int
		score float64
	}
	var cands []candidate
	err = pgx.BeginFunc(ctx, s.Service.pool, func(tx pgx.Tx) error {
		q := s.Service.q.WithTx(tx)
		if err := q.ClearGems(ctx, gemsdb.ClearGemsParams{Source: scan.Source, Category: scan.Category}); err != nil {
			return err
		}
		for i, it := range items {
			x, ok := r.Rate(i)
			if !ok {
				continue
			}
			rated++
			if x.Candidate && !it.Detailed {
				cands = append(cands, candidate{i, x.Score})
			}
			if it.Listing.PriceValue == nil { // a category rates only priced ones; never store a row without
				continue
			}
			if err := q.InsertGem(ctx, row(scan, it, x)); err != nil {
				return fmt.Errorf("save %s: %w", it.Listing.ExternalID, err)
			}
		}
		return nil
	})
	if err != nil {
		return 0, nil, err
	}
	slices.SortStableFunc(cands, func(a, b candidate) int {
		return cmp.Or(cmp.Compare(b.score, a.score), cmp.Compare(items[a.item].Listing.ExternalID, items[b.item].Listing.ExternalID))
	})
	for _, c := range cands {
		unread = append(unread, c.item)
	}
	return rated, unread, nil
}

func row(scan Scan, it Item, x Rated) gemsdb.InsertGemParams {
	l := it.Listing
	fields, _ := json.Marshal(nonNil(x.Fields))
	lines, _ := json.Marshal(nonNil(x.Lines))
	components, _ := json.Marshal(nonNil(x.Components))
	attrs, _ := json.Marshal(x.Attrs)
	tr := x.Translations
	if tr == nil {
		tr = map[string]Text{}
	}
	translations, _ := json.Marshal(tr)
	score := x.Score
	if math.IsInf(score, -1) || math.IsNaN(score) {
		score = -1e9 // Postgres takes -Infinity, but JSON and sorting are simpler without
	}
	photos, _ := json.Marshal(nonNil(x.Photos))
	return gemsdb.InsertGemParams{
		Source: l.Source, Category: scan.Category, ExternalID: l.ExternalID, ScanID: scan.ID,
		Title: l.Title, Url: l.URL, ImageUrl: l.ImageURL, Price: l.Price, PriceValue: *l.PriceValue,
		Buy: x.Buy, Score: score, DisplayScore: int32(x.Display), PriceDiff: x.PriceDiff,
		Heading: x.Heading, Overall: x.Overall, Fields: fields, Components: components,
		Detailed: it.Detailed, Attrs: attrs, Lines: lines, Translations: translations,
		SearchText: textutil.Normalize(clean(x.Text)),
		Photos:     photos, Description: clean(x.Description),
		LastSeen: pgtype.Timestamptz{Time: it.LastSeen, Valid: !it.LastSeen.IsZero()},
	}
}

func nonNil[T any](xs []T) []T {
	if xs == nil {
		return []T{}
	}
	return xs
}
