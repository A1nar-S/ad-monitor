// Package listings is the slice that owns stored advertisements: persistence,
// new-listing detection and lifecycle. Other slices reach it only through
// Service and the events package. Only ingest writes its tables; the other
// services read them and send what to write as events (ad pages read, ads a
// gem scan saw).
//
// Schema lives in migrations/ (goose), queries in queries/ and the typed code
// in listingsdb/ is generated from both by sqlc: run `go generate ./...`.
package listings

//go:generate go run github.com/sqlc-dev/sqlc/cmd/sqlc@v1.31.1 generate

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/A1nar-S/advertisiment-monitoring/internal/events"
	"github.com/A1nar-S/advertisiment-monitoring/internal/listings/listingsdb"
	"github.com/A1nar-S/advertisiment-monitoring/internal/platform/db"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

// Service ingests discovered listings.
type Service struct {
	pool       *pgxpool.Pool
	q          *listingsdb.Queries
	seedWindow time.Duration
}

func NewService(pool *pgxpool.Pool, seedWindow time.Duration) *Service {
	return &Service{pool: pool, q: listingsdb.New(pool), seedWindow: seedWindow}
}

// Migrate brings this slice's schema up to date. Only ingest, its owner,
// calls it; readers call AwaitSchema.
func (s *Service) Migrate(ctx context.Context) error {
	sub, err := fs.Sub(migrationFiles, "migrations")
	if err != nil {
		return err
	}
	return db.Migrate(ctx, s.pool, "listings", sub)
}

// AwaitSchema waits until ingest has migrated the schema this build reads.
func (s *Service) AwaitSchema(ctx context.Context) error {
	sub, err := fs.Sub(migrationFiles, "migrations")
	if err != nil {
		return err
	}
	return db.AwaitMigrated(ctx, s.pool, "listings", sub)
}

// DefaultSeedWindow is how long after a feed is first seen its listings are
// stored without being announced. It must outlast the scraper's first fetch of
// that feed (up to a few pages plus Kafka lag). The cost of too long a window
// is that a genuinely new ad inside it goes unannounced.
const DefaultSeedWindow = 2 * time.Minute

// Ingest stores one discovered listing. If it was never seen before and its
// feed is past the seed window, it also queues the listing in the outbox, in
// the same transaction, for the relay to publish. It reports whether the
// listing was new. A listing a gem scan saw (Scanned) is only stored.
func (s *Service) Ingest(ctx context.Context, l events.ListingDiscovered) (bool, error) {
	if l.Scanned {
		err := s.storeScanned(ctx, l)
		if err == nil {
			ingested.WithLabelValues("scanned").Inc()
		}
		return false, err
	}
	var isNew, repost bool
	var result string
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)

		seeding := false
		if l.Feed != "" {
			age, err := q.TouchFeed(ctx, listingsdb.TouchFeedParams{Source: l.Source, Feed: l.Feed})
			if err != nil {
				return fmt.Errorf("touch feed: %w", err)
			}
			seeding = time.Duration(age*float64(time.Second)) < s.seedWindow
		}

		params, err := upsertParams(l)
		if err != nil {
			return err
		}
		// An ad only a full scan stored is still unseen to the feeds.
		scannedOnly, err := q.ScannedOnly(ctx, listingsdb.ScannedOnlyParams{Source: l.Source, ExternalID: l.ExternalID})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("check %s/%s: %w", l.Source, l.ExternalID, err)
		}
		if isNew, err = q.UpsertListing(ctx, params); err != nil {
			return fmt.Errorf("upsert %s/%s: %w", l.Source, l.ExternalID, err)
		}
		if isNew {
			if err := retireReplaced(ctx, q, l); err != nil {
				return err
			}
		}
		isNew = isNew || scannedOnly != nil && *scannedOnly
		if !isNew || seeding {
			result = "known"
			if isNew {
				result = "seeded"
			}
			return nil
		}
		result = "new"
		if l.RepostOf, err = repostOf(ctx, q, l); err != nil {
			return err
		}
		repost = l.RepostOf != nil
		payload, err := json.Marshal(l)
		if err != nil {
			return err
		}
		slog.Debug("new listing", "source", l.Source, "id", l.ExternalID, "title", l.Title)
		return q.InsertOutbox(ctx, payload)
	})
	if err == nil {
		ingested.WithLabelValues(result).Inc()
		if repost {
			reposts.Inc()
		}
	}
	return isNew, err
}

// retireReplaced marks gone the ads whose address the new ad l now has.
func retireReplaced(ctx context.Context, q *listingsdb.Queries, l events.ListingDiscovered) error {
	n, err := q.RetireReplaced(ctx, listingsdb.RetireReplacedParams{Source: l.Source, Url: l.URL, ExternalID: l.ExternalID})
	if err != nil {
		return fmt.Errorf("retire ads replaced by %s/%s: %w", l.Source, l.ExternalID, err)
	}
	if n > 0 {
		slog.Info("address reused", "source", l.Source, "id", l.ExternalID, "retired", n)
	}
	return nil
}

// repostOf looks for earlier ads of l's item; nil when there are none or
// the source cannot tell.
func repostOf(ctx context.Context, q *listingsdb.Queries, l events.ListingDiscovered) (*events.Repost, error) {
	if l.Fingerprint == "" {
		return nil, nil
	}
	if err := q.LockFingerprint(ctx, listingsdb.LockFingerprintParams{Source: l.Source, Fingerprint: l.Fingerprint}); err != nil {
		return nil, fmt.Errorf("lock %s/%s: %w", l.Source, l.ExternalID, err)
	}
	r, err := q.EarlierListing(ctx, listingsdb.EarlierListingParams{Source: l.Source, Fingerprint: l.Fingerprint, ExternalID: l.ExternalID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("earlier ads of %s/%s: %w", l.Source, l.ExternalID, err)
	}
	slog.Debug("repost", "source", l.Source, "id", l.ExternalID, "earlier", r.ExternalID, "times", r.Times)
	return &events.Repost{
		ExternalID: r.ExternalID, FirstListed: r.FirstListed.Time, Times: int(r.Times),
		Price: r.Price, PriceValue: r.PriceValue,
	}, nil
}

// RelayOutbox publishes up to batch unpublished outbox entries through
// publish and marks them done, all in one transaction: if publish fails for
// an entry, the earlier ones in the batch are still marked and the rest are
// retried on the next call. Returns how many it took off the outbox
// (published, or dropped as unreadable).
func (s *Service) RelayOutbox(ctx context.Context, batch int32, publish func(context.Context, events.ListingDiscovered) error) (int, error) {
	var published, dropped int
	var pubErr error
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		rows, err := q.ClaimOutbox(ctx, batch)
		if err != nil {
			return err
		}
		var ids []int64
		for _, r := range rows {
			var l events.ListingDiscovered
			if err := json.Unmarshal(r.Payload, &l); err != nil {
				slog.Error("bad outbox payload, dropping", "id", r.ID, "err", err)
				dropped++
			} else if pubErr = publish(ctx, l); pubErr != nil {
				break
			}
			ids = append(ids, r.ID)
		}
		published = len(ids) - dropped
		if len(ids) > 0 {
			if err := q.MarkOutboxPublished(ctx, ids); err != nil {
				published, dropped = 0, 0
				return err
			}
		}
		return nil // commit what was published; pubErr is reported below
	})
	relayed.WithLabelValues("published").Add(float64(published))
	relayed.WithLabelValues("dropped").Add(float64(dropped))
	if pubErr != nil {
		relayed.WithLabelValues("failed").Inc()
	}
	if err == nil {
		err = pubErr
	}
	return published + dropped, err
}

// KnownIDs reports which of ids are already stored for source.
func (s *Service) KnownIDs(ctx context.Context, source string, ids []string) (map[string]bool, error) {
	rows, err := s.q.KnownIDs(ctx, listingsdb.KnownIDsParams{Source: source, Ids: ids})
	if err != nil {
		return nil, err
	}
	known := make(map[string]bool, len(rows))
	for _, id := range rows {
		known[id] = true
	}
	return known, nil
}

// FeedSeen reports whether feed was ever ingested.
func (s *Service) FeedSeen(ctx context.Context, source, feed string) (bool, error) {
	return s.q.FeedSeen(ctx, listingsdb.FeedSeenParams{Source: source, Feed: feed})
}

// Summary is a stored listing as shown in the dashboard.
type Summary struct {
	ExternalID string         `json:"externalId"`
	Title      string         `json:"title"`
	URL        string         `json:"url"`
	Location   string         `json:"location"`
	Price      string         `json:"price"`
	ImageURL   string         `json:"imageUrl"`
	Attrs      map[string]any `json:"attrs"`
	FirstSeen  time.Time      `json:"firstSeen"`
	Active     bool           `json:"active"`
}

// Summaries returns the stored listings among ids, keyed by external ID.
// Purged ones are simply missing.
func (s *Service) Summaries(ctx context.Context, source string, ids []string) (map[string]Summary, error) {
	rows, err := s.q.GetListings(ctx, listingsdb.GetListingsParams{Source: source, Ids: ids})
	if err != nil {
		return nil, err
	}
	out := make(map[string]Summary, len(rows))
	for _, r := range rows {
		var attrs map[string]any
		_ = json.Unmarshal(r.Attrs, &attrs)
		out[r.ExternalID] = Summary{
			ExternalID: r.ExternalID, Title: r.Title, URL: r.Url, Location: r.Location, Price: r.Price,
			ImageURL: r.ImageUrl, Attrs: attrs, FirstSeen: r.FirstSeenAt.Time, Active: r.IsActive,
		}
	}
	return out, nil
}

// ErrNotFound: no stored listing with that ID (or it was purged).
var ErrNotFound = errors.New("listing not found")

// Stored is a stored listing as the matcher sees one (ad-page details merged
// into Attrs), plus what only the store knows.
type Stored struct {
	ID         int64
	Listing    events.ListingDiscovered
	FirstSeen  time.Time
	Active     bool
	DetailedAt *time.Time // when the ad page was last read; nil = never
}

// Recent returns up to limit of a source's newest stored listings.
func (s *Service) Recent(ctx context.Context, source string, limit int32) ([]Stored, error) {
	rows, err := s.q.RecentListings(ctx, listingsdb.RecentListingsParams{Source: source, MaxRows: limit})
	if err != nil {
		return nil, err
	}
	out := make([]Stored, 0, len(rows))
	for _, r := range rows {
		out = append(out, Stored{
			ID:        r.ID,
			Listing:   fromRow(source, r.ExternalID, r.Feed, r.Title, r.Url, r.Location, r.Price, r.PriceValue, r.ImageUrl, r.Attrs, r.PostedAt),
			FirstSeen: r.FirstSeenAt.Time,
			Active:    r.IsActive,
		})
	}
	return out, nil
}

// Get returns one stored listing by its row ID.
func (s *Service) Get(ctx context.Context, id int64) (Stored, error) {
	r, err := s.q.GetListingByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Stored{}, ErrNotFound
	}
	if err != nil {
		return Stored{}, err
	}
	st := Stored{
		ID:        r.ID,
		Listing:   fromRow(r.Source, r.ExternalID, r.Feed, r.Title, r.Url, r.Location, r.Price, r.PriceValue, r.ImageUrl, r.Attrs, r.PostedAt),
		FirstSeen: r.FirstSeenAt.Time,
		Active:    r.IsActive,
	}
	if r.DetailedAt.Valid {
		st.DetailedAt = &r.DetailedAt.Time
	}
	return st, nil
}

// SaveDetails keeps what an ad page added to a listing (read: before with
// the page's facts), so the dashboard can show it and previews can filter on
// it. The feed's attrs are left alone: every scrape rewrites them.
func (s *Service) SaveDetails(ctx context.Context, before, read events.ListingDiscovered) error {
	was, err := attrsJSON(before)
	if err != nil {
		return err
	}
	now, err := attrsJSON(read)
	if err != nil {
		return err
	}
	return s.q.SaveListingDetails(ctx, listingsdb.SaveListingDetailsParams{
		Before: was, Read: now, Source: read.Source, ExternalID: read.ExternalID,
	})
}

// attrsJSON is l's attrs for a JSONB parameter. None is an empty object: "null"
// would be valid JSON but not one.
func attrsJSON(l events.ListingDiscovered) ([]byte, error) {
	if l.Attrs == nil {
		return []byte("{}"), nil
	}
	return json.Marshal(l.Attrs)
}

// PeerQuery picks the stored ads a car is priced against.
type PeerQuery struct {
	Source, Make, Model string
	YearMin, YearMax    int
	Exclude             string // the car's own external ID
	Fingerprint         string // its item's; its earlier ads are left out too. "" = none
}

// Peer is a stored ad a car may be priced against. Feed and Location let the
// caller ask the source whether it is a car for sale.
type Peer struct {
	Feed, Location string
	Price          float64
	Year           int
	MileageKm      float64  // 0 = unknown
	Fuel           string   // as the source writes it; "" = unknown
	EngineL        float64  // 0 = unknown
	Equipment      []string // from the ad page, as the source names it; none = never read, or nothing ticked
}

// CarPeers returns stored ads of the same make and model as q, newest first.
func (s *Service) CarPeers(ctx context.Context, q PeerQuery) ([]Peer, error) {
	rows, err := s.q.CarPeers(ctx, listingsdb.CarPeersParams{
		Source: q.Source, Make: q.Make, Model: q.Model,
		YearMin: float64(q.YearMin), YearMax: float64(q.YearMax), Exclude: q.Exclude, Fingerprint: q.Fingerprint,
	})
	if err != nil {
		return nil, err
	}
	out := make([]Peer, len(rows))
	for i, r := range rows {
		out[i] = Peer{Feed: r.Feed, Location: r.Location, Price: r.Price, Year: int(r.Year), MileageKm: r.MileageKm, Fuel: r.Fuel, EngineL: r.EngineL}
		if json.Unmarshal(r.Equipment, &out[i].Equipment) != nil || len(out[i].Equipment) == 0 {
			out[i].Equipment = nil // none, or a list of something else
		}
	}
	return out, nil
}

// storeScanned keeps what a full scan saw, announcing nothing: a new row
// stays unseen for the feeds, so its first regular sight is still new.
func (s *Service) storeScanned(ctx context.Context, l events.ListingDiscovered) error {
	params, err := upsertParams(l)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		isNew, err := q.StoreScanned(ctx, listingsdb.StoreScannedParams(params))
		if err != nil || !isNew {
			return err
		}
		return retireReplaced(ctx, q, l)
	})
}

// UnseenSince lists the active ads of source not seen since since, with
// only Source, ExternalID, Feed and Location set.
func (s *Service) UnseenSince(ctx context.Context, source string, since time.Time) ([]events.ListingDiscovered, error) {
	rows, err := s.q.UnseenSince(ctx, listingsdb.UnseenSinceParams{Source: source, Since: pgtype.Timestamptz{Time: since, Valid: true}})
	if err != nil {
		return nil, err
	}
	out := make([]events.ListingDiscovered, len(rows))
	for i, r := range rows {
		out[i] = events.ListingDiscovered{Source: source, ExternalID: r.ExternalID, Feed: r.Feed, Location: r.Location}
	}
	return out, nil
}

// CountSeenSince counts the ads among ids stored or seen at or after since.
func (s *Service) CountSeenSince(ctx context.Context, source string, ids []string, since time.Time) (int, error) {
	n, err := s.q.CountSeenSince(ctx, listingsdb.CountSeenSinceParams{
		Source: source, Ids: ids, Since: pgtype.Timestamptz{Time: since, Valid: true},
	})
	return int(n), err
}

// StoredAd is a stored ad with a price, ad-page details merged.
type StoredAd struct {
	ID       int64
	Listing  events.ListingDiscovered
	Active   bool
	Detailed bool // its ad page was read
	LastSeen time.Time
	// FirstSeen is when it was first seen, OnSaleSince when its item was: an
	// earlier ad of it, purged since, counts too.
	FirstSeen, OnSaleSince time.Time
	PastPrices             []PastPrice // oldest first
}

// PastPrice is a price an ad asked before, and when it was last seen at it.
type PastPrice struct {
	Price float64   `json:"price"`
	Seen  time.Time `json:"seen"`
}

// StoredIn returns every stored ad of source with a price whose Location
// starts with location.
func (s *Service) StoredIn(ctx context.Context, source, location string) ([]StoredAd, error) {
	rows, err := s.q.StoredIn(ctx, listingsdb.StoredInParams{Source: source, Location: location})
	if err != nil {
		return nil, err
	}
	return storedAds(source, rows, func(r listingsdb.StoredInRow) listingsdb.StoredInRow { return r }), nil
}

// StoredLike is StoredIn of one make and model, the latest 5000.
func (s *Service) StoredLike(ctx context.Context, source, location, carMake, model string) ([]StoredAd, error) {
	rows, err := s.q.StoredLike(ctx, listingsdb.StoredLikeParams{Source: source, Location: location, Make: carMake, Model: model})
	if err != nil {
		return nil, err
	}
	return storedAds(source, rows, func(r listingsdb.StoredLikeRow) listingsdb.StoredInRow { return listingsdb.StoredInRow(r) }), nil
}

// ByURL returns the ads of source stored at an address, the one seen last
// first. A site can give one ad's address to another.
func (s *Service) ByURL(ctx context.Context, source, url string) ([]StoredAd, error) {
	rows, err := s.q.ListingsByURL(ctx, listingsdb.ListingsByURLParams{Source: source, Url: url})
	if err != nil {
		return nil, err
	}
	return storedAds(source, rows, func(r listingsdb.ListingsByURLRow) listingsdb.StoredInRow { return listingsdb.StoredInRow(r) }), nil
}

func storedAds[R any](source string, rows []R, as func(R) listingsdb.StoredInRow) []StoredAd {
	out := make([]StoredAd, len(rows))
	for i, row := range rows {
		r := as(row)
		l := fromRow(source, r.ExternalID, r.Feed, r.Title, r.Url, r.Location, r.Price, r.PriceValue, r.ImageUrl, r.Attrs, r.PostedAt)
		l.Fingerprint = r.Fingerprint
		out[i] = StoredAd{
			ID: r.ID, Listing: l, Active: r.IsActive, Detailed: r.Detailed, LastSeen: r.LastSeenAt.Time,
			FirstSeen: r.FirstSeenAt.Time, OnSaleSince: r.OnSaleSince.Time,
		}
		_ = json.Unmarshal(r.PastPrices, &out[i].PastPrices)
	}
	return out
}

// MarkGone records that a listing's ad page is gone.
func (s *Service) MarkGone(ctx context.Context, source, externalID string) error {
	return s.q.MarkListingGone(ctx, listingsdb.MarkListingGoneParams{Source: source, ExternalID: externalID})
}

// ErrNoRead: an AdPageRead neither gone nor with what was read. Retrying
// cannot fix it.
var ErrNoRead = errors.New("ad page read without a result")

// KeepAdPage stores what another service read on an ad page: the facts it
// added, or that the ad is gone. Ingest consumes these from
// events.TopicListingDetails.
func (s *Service) KeepAdPage(ctx context.Context, p events.AdPageRead) error {
	switch {
	case p.Gone:
		return s.MarkGone(ctx, p.Listing.Source, p.Listing.ExternalID)
	case p.Read == nil:
		return ErrNoRead
	}
	return s.SaveDetails(ctx, p.Listing, *p.Read)
}

func fromRow(source, externalID, feed, title, url, location, price string, priceValue *float64,
	imageURL string, attrs []byte, postedAt pgtype.Timestamptz) events.ListingDiscovered {
	l := events.ListingDiscovered{
		Source: source, ExternalID: externalID, Feed: feed, Location: location,
		Title: title, URL: url, ImageURL: imageURL, Price: price, PriceValue: priceValue,
		PostedAt: postedAt.Time,
	}
	// Numbers come back as float64, as after the Kafka round trip the
	// matcher normally sees.
	_ = json.Unmarshal(attrs, &l.Attrs)
	return l
}

// Purge deletes listings not seen on any feed for olderThan, and published
// outbox entries older than a day. What a listing says of its item's past
// goes to the item's next one, if there is one.
func (s *Service) Purge(ctx context.Context, olderThan time.Duration) (int64, error) {
	var n int64
	// One transaction, so both go by the same now().
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if err := q.KeepHistories(ctx, olderThan.Seconds()); err != nil {
			return fmt.Errorf("keep histories: %w", err)
		}
		var err error
		n, err = q.PurgeStaleListings(ctx, olderThan.Seconds())
		return err
	})
	if err != nil {
		return 0, err
	}
	if _, err := s.q.PurgePublishedOutbox(ctx, (24 * time.Hour).Seconds()); err != nil {
		return n, err
	}
	return n, nil
}

func upsertParams(l events.ListingDiscovered) (listingsdb.UpsertListingParams, error) {
	attrs, err := attrsJSON(l)
	if err != nil {
		return listingsdb.UpsertListingParams{}, err
	}
	return listingsdb.UpsertListingParams{
		Source:      l.Source,
		ExternalID:  l.ExternalID,
		Feed:        l.Feed,
		Title:       l.Title,
		Url:         l.URL,
		Location:    l.Location,
		Attrs:       attrs,
		Price:       l.Price,
		PriceValue:  l.PriceValue,
		ImageUrl:    l.ImageURL,
		PostedAt:    pgtype.Timestamptz{Time: l.PostedAt, Valid: !l.PostedAt.IsZero()},
		Fingerprint: l.Fingerprint,
	}, nil
}
