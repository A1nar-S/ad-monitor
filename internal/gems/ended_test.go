package gems

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/A1nar-S/advertisiment-monitoring/internal/events"
	"github.com/A1nar-S/advertisiment-monitoring/internal/gems/gemsdb"
)

// ids are n IDs, from first on.
func ids(first, n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("p%03d", first+i)
	}
	return out
}

func crawlOf(order ...[]string) crawled {
	c := crawled{ids: map[string]bool{}, order: slices.Concat(order...)}
	for _, id := range c.order {
		c.ids[id] = true
	}
	return c
}

func TestPassed(t *testing.T) {
	last := ids(0, 200)
	reversed := ids(0, 100)
	slices.Reverse(reversed)
	every2nd := func(xs []string) (out []string) {
		for i := 0; i < len(xs); i += 2 {
			out = append(out, xs[i])
		}
		return out
	}
	for name, tc := range map[string]struct {
		seen crawled
		want int // how many, from the top
	}{
		"as before":                      {crawlOf(ids(0, 100)), 70},
		"new ones on top":                {crawlOf(ids(500, 60), ids(0, 100)), 70},
		"some renewed, two sold":         {crawlOf(ids(150, 20), ids(40, 5), ids(0, 10), ids(12, 28), ids(45, 55)), 70},
		"a new one near the end":         {crawlOf(ids(0, 90), ids(500, 1), ids(90, 10)), 70},
		"still among the renewed":        {crawlOf(reversed), 0},
		"renewed in the same order":      {crawlOf(every2nd(last)), 0},
		"too short to tell":              {crawlOf(ids(0, 29)), 0},
		"nothing in common":              {crawlOf(ids(500, 100)), 0},
		"nothing":                        {crawlOf(), 0},
		"a part of the feed was skipped": {crawlOf(ids(0, 50), ids(120, 60)), 0},
	} {
		got := passed(last, tc.seen)
		want := map[string]bool{}
		for _, id := range last[:tc.want] {
			want[id] = true
		}
		if len(got) != tc.want || slices.ContainsFunc(last[:tc.want], func(id string) bool { return !got[id] }) {
			t.Errorf("%s: %d passed, want the first %d", name, len(got), tc.want)
		}
	}
	if got := passed(nil, crawlOf(last)); got != nil {
		t.Errorf("no earlier crawl: %d passed, want none", len(got))
	}
}

// A full scan that breaks off marks sold what it got past, and only that.
func TestScanBrokeOff(t *testing.T) {
	svc := newTestService(t)
	const perPage = 20
	pagesOf := func(order []string) (pages [][]events.ListingDiscovered) {
		for page := range slices.Chunk(order, perPage) {
			var ls []events.ListingDiscovered
			for _, id := range page {
				ls = append(ls, thing(id, 9000, "red", 2020))
			}
			pages = append(pages, ls)
		}
		return pages
	}
	timeout := statusErr(504)
	for name, tc := range map[string]struct {
		feedErrs         []error
		maxPages         int
		status, note     string
		empty            int // from this page on the site shows nothing; 0 = never
		gone, stillThere []string
	}{
		"a page fails": {feedErrs: []error{nil, nil, nil, nil, nil, timeout, timeout, timeout}, maxPages: 50,
			status: "failed", note: "the crawl failed; sold ones updated only among the first", gone: []string{"p005", "p050"}, stillThere: []string{"p150"}},
		"capped": {maxPages: 5,
			status: "done", note: "stopped after 5 pages before the end; sold ones updated only among the first", gone: []string{"p005", "p050"}, stillThere: []string{"p150"}},
		"the site stops short": {maxPages: 50, empty: 6,
			status: "done", note: "far fewer than the 200 before; sold ones updated only among the first", gone: []string{"p005", "p050"}, stillThere: []string{"p150"}},
		"too early to tell": {maxPages: 1,
			status: "done", note: "stopped after 1 pages before the end; sold ones not updated", stillThere: []string{"p005", "p050", "p150"}},
	} {
		store, site := newStore(), &fakeSite{pages: pagesOf(ids(0, 200))}
		if scan := runScan(t, svc, newScanner(svc, site, store, &pacing{}, 50)); !scan.Complete || scan.Gone != 0 {
			t.Fatalf("%s: the scan before: %+v", name, scan)
		}
		// Three sold, one renewed from the far end and one new on top.
		left := slices.DeleteFunc(ids(0, 200), func(id string) bool { return slices.Contains([]string{"p005", "p050", "p150", "p190"}, id) })
		site.pages = pagesOf(slices.Concat([]string{"new", "p190"}, left))
		if tc.empty > 0 {
			site.pages = append(site.pages[:tc.empty-1:tc.empty-1], nil)
		}
		site.feedErrs, site.fetches, store.scanned = tc.feedErrs, 0, map[string]bool{}
		sc := newScanner(svc, site, store, &pacing{}, tc.maxPages)
		scan := runScan(t, svc, sc)
		if scan.Status != tc.status || scan.Complete || !strings.Contains(scan.Note, tc.note) || scan.Gone != len(tc.gone) {
			t.Errorf("%s: %+v; want %s, %d gone, %q", name, scan, tc.status, len(tc.gone), tc.note)
		}
		for id, ad := range store.ads {
			if ad.Active == slices.Contains(tc.gone, id) {
				t.Errorf("%s: %s active = %v", name, id, ad.Active)
			}
		}
		for _, id := range tc.stillThere {
			if !store.ads[id].Active {
				t.Errorf("%s: %s was marked sold", name, id)
			}
		}
	}
}

// An ad that ended leaves the finder at once, and stays out though a scan
// that read it before goes on to save.
func TestEnded(t *testing.T) {
	svc := newTestService(t)
	ctx := context.Background()
	listed := func() []string {
		t.Helper()
		p, err := svc.List(ctx, "site", "things", Query{})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, g := range p.Items {
			out = append(out, g.ExternalID)
		}
		slices.Sort(out)
		return out
	}
	want := func(when string, ids ...string) {
		t.Helper()
		if got := listed(); !slices.Equal(got, ids) {
			t.Errorf("%s: listed %v, want %v", when, got, ids)
		}
	}
	page := []events.ListingDiscovered{thing("a", 100, "red", 2020), thing("b", 200, "red", 2020), thing("c", 300, "red", 2020)}
	site, store := &fakeSite{pages: [][]events.ListingDiscovered{page}}, newStore()
	sc := newScanner(svc, site, store, &pacing{}, 10)

	// While the scan reads ad pages; the store does not know of it yet.
	wait := sc.Wait
	told := false
	sc.Wait = func(ctx context.Context, source string) bool {
		if len(site.reads) > 0 && !told {
			told = true
			if err := sc.Ended(ctx, "site", "b"); err != nil {
				t.Error(err)
			}
			want("told during a scan", "a", "c")
		}
		return wait(ctx, source)
	}
	runScan(t, svc, sc)
	if !told {
		t.Fatal("the scan read no ad page: nothing tested")
	}
	want("after the scan", "a", "c")

	// Between scans, and twice; another site's ad of that ID is another ad.
	for range 2 {
		if err := sc.Ended(ctx, "site", "a"); err != nil {
			t.Fatal(err)
		}
	}
	if err := sc.Ended(ctx, "elsewhere", "c"); err != nil {
		t.Fatal(err)
	}
	want("told between scans", "c")

	// Back on the site later: the next scan lists it again.
	for k := range sc.ended {
		sc.ended[k] = time.Now().Add(-time.Hour)
	}
	runScan(t, svc, sc)
	want("listed again", "a", "b", "c")
}

func TestListLastSeen(t *testing.T) {
	svc := newTestService(t)
	seen := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	store := newStore()
	for id, at := range map[string]time.Time{"a": seen, "b": {}} {
		l := thing(id, 5000, "red", 2020)
		l.Feed = "things/sell"
		store.ads[id] = &Item{Listing: l, Active: true, Detailed: true, LastSeen: at}
	}
	sc := newScanner(svc, &fakeSite{}, store, &pacing{}, 10)
	ctx := context.Background()
	if _, err := svc.RequestScan(ctx, "site", "things", Rate); err != nil {
		t.Fatal(err)
	}
	r, err := svc.q.ClaimScan(ctx, []string{"site"})
	if err != nil {
		t.Fatal(err)
	}
	sc.run(ctx, scanOf(r))
	p, err := svc.List(ctx, "site", "things", Query{})
	if err != nil || len(p.Items) != 2 {
		t.Fatalf("%d listed, %v", len(p.Items), err)
	}
	for _, g := range p.Items {
		if known := g.ExternalID == "a"; known != (g.LastSeen != nil) || known && !g.LastSeen.Equal(seen) {
			t.Errorf("%s last seen %v", g.ExternalID, g.LastSeen)
		}
	}
}

// Ads renewed while the crawl runs jump to the top, where it has been: they
// are found there, and not marked sold.
func TestScanRenewedMeanwhile(t *testing.T) {
	const perPage = 20
	pagesOf := func(order []string) (pages [][]events.ListingDiscovered) {
		for page := range slices.Chunk(order, perPage) {
			var ls []events.ListingDiscovered
			for _, id := range page {
				ls = append(ls, thing(id, 90000, "red", 2020)) // no candidate: list pages only
			}
			pages = append(pages, ls)
		}
		return pages
	}
	without := func(xs []string, gone ...string) []string {
		return slices.DeleteFunc(slices.Clone(xs), func(id string) bool { return slices.Contains(gone, id) })
	}
	before := ids(0, 200) // 10 pages, and 2 more to see the end
	for name, tc := range map[string]struct {
		renewed  []string // while the crawl was past page 3, the last one on top
		feedErrs []error
		reread   int // list pages read again
		missed   int // of the renewed, still marked sold
	}{
		"none renewed":             {nil, nil, 1, 0},
		"a few":                    {ids(150, 5), nil, 1, 0},
		"also ones already read":   {slices.Concat(ids(0, 5), ids(150, 15), ids(21, 35)), nil, 3, 0},
		"the site does not answer": {ids(150, 5), append(make([]error, 12), statusErr(504), statusErr(504), statusErr(504)), 3, 5},
	} {
		svc := newTestService(t)
		store, site := newStore(), &fakeSite{pages: pagesOf(before)}
		runScan(t, svc, newScanner(svc, site, store, &pacing{}, 50))

		// p199 is sold; the rest are renewed after page 3 was read.
		left := without(before, "p199")
		site.pages, site.fetches, site.feedErrs, store.scanned = pagesOf(left), 0, tc.feedErrs, map[string]bool{}
		sc := newScanner(svc, site, store, &pacing{}, 50)
		sc.Wait = func(ctx context.Context, _ string) bool {
			if site.fetches == 3 {
				up := without(tc.renewed, "p199")
				slices.Reverse(up)
				site.pages = pagesOf(slices.Concat(up, without(left, up...)))
			}
			return ctx.Err() == nil
		}
		scan := runScan(t, svc, sc)
		var sold []string
		for id, ad := range store.ads {
			if !ad.Active && id != "p199" {
				sold = append(sold, id)
			}
		}
		if !scan.Complete || store.ads["p199"].Active || len(sold) != tc.missed {
			t.Errorf("%s: %+v; p199 active %v, also sold: %v, want %d", name, scan, store.ads["p199"].Active, sold, tc.missed)
		}
		if got := site.fetches - (len(site.pages) + 2); got != tc.reread {
			t.Errorf("%s: %d list pages read again, want %d", name, got, tc.reread)
		}
		// The order kept is the feed's now.
		order, err := svc.q.FeedOrder(context.Background(), gemsdb.FeedOrderParams{Source: "site", Category: "things"})
		if err != nil {
			t.Fatal(err)
		}
		if name == "also ones already read" {
			var now []string
			for _, p := range site.pages {
				for _, l := range p {
					now = append(now, l.ExternalID)
				}
			}
			if !slices.Equal(order, now) {
				t.Errorf("%s: order kept %v, want %v", name, order, now)
			}
		}
	}
}

// However many were renewed, only so many pages are read again.
func TestRereadTopStops(t *testing.T) {
	svc := newTestService(t)
	site := &fakeSite{}
	for i := range 20 {
		site.pages = append(site.pages, []events.ListingDiscovered{thing(fmt.Sprintf("new%d", i), 90000, "red", 2020)})
	}
	store := newStore()
	seen := crawlOf(ids(0, 40))
	if err := newScanner(svc, site, store, &pacing{}, 50).rereadTop(context.Background(), Scan{}, site, "things/sell", 2, 20, &seen); err != nil {
		t.Fatal(err)
	}
	if site.fetches != maxTopPages || len(store.ads) != maxTopPages || len(seen.ids) != 40+maxTopPages ||
		seen.order[0] != "new0" || seen.order[maxTopPages] != "p000" || len(seen.order) != 40+maxTopPages {
		t.Errorf("%d pages read, %d kept, order %v", site.fetches, len(store.ads), seen.order)
	}
}

// A scraper shut down mid-crawl still marks what the crawl got past.
func TestScanShutDown(t *testing.T) {
	svc := newTestService(t)
	page := func(ids []string) (ls []events.ListingDiscovered) {
		for _, id := range ids {
			ls = append(ls, thing(id, 9000, "red", 2020))
		}
		return ls
	}
	store, site := newStore(), &fakeSite{pages: [][]events.ListingDiscovered{page(ids(0, 50)), page(ids(50, 50)), page(ids(100, 50))}}
	runScan(t, svc, newScanner(svc, site, store, &pacing{}, 10))
	site.pages[0], store.scanned = page(ids(1, 49)), map[string]bool{} // p000 is sold

	if _, err := svc.RequestScan(context.Background(), "site", "things", Full); err != nil {
		t.Fatal(err)
	}
	r, err := svc.q.ClaimScan(context.Background(), []string{"site"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sc := newScanner(svc, site, store, &pacing{}, 10)
	reads := 0
	sc.Wait = func(ctx context.Context, _ string) bool {
		if reads++; reads == 3 {
			cancel()
		}
		return ctx.Err() == nil
	}
	sc.run(ctx, scanOf(r))
	scan, _, err := svc.LatestScan(context.Background(), "site", "things")
	if err != nil || scan.Status != "failed" || scan.Gone != 1 || store.ads["p000"].Active || !store.ads["p149"].Active {
		t.Errorf("%+v, %v; p000 active %v; want failed, 1 gone", scan, err, store.ads["p000"].Active)
	}
}
