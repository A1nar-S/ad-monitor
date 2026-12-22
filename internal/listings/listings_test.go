package listings

import (
	"context"
	"errors"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/A1nar-S/advertisiment-monitoring/internal/events"
)

// Needs a real Postgres: TEST_DATABASE_URL=postgres://... go test ./internal/listings
func newTestService(t *testing.T) (*Service, *pgxpool.Pool) {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	if _, err := pool.Exec(ctx, `DROP TABLE IF EXISTS listings, listings_outbox, feed_state, listings_migrations`); err != nil {
		t.Fatal(err)
	}
	svc := NewService(pool, DefaultSeedWindow)
	for i := 0; i < 2; i++ { // second run proves migrations are idempotent
		if err := svc.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
	}
	return svc, pool
}

func listing(id, feed string) events.ListingDiscovered {
	price := 300.0
	return events.ListingDiscovered{
		Source: "ss.com", ExternalID: id, Title: "Flat", URL: "https://x/" + id, Feed: feed,
		Attrs: map[string]any{"rooms": 2.0}, PriceValue: &price, Price: "300 €/mēn.", PostedAt: time.Now(),
	}
}

func TestIngestUpsert(t *testing.T) {
	svc, pool := newTestService(t)
	ctx := context.Background()

	l := listing("1", "")
	if isNew, err := svc.Ingest(ctx, l); err != nil || !isNew {
		t.Fatalf("first ingest: new=%v err=%v", isNew, err)
	}
	l.Title = "Flat (renamed)"
	if isNew, err := svc.Ingest(ctx, l); err != nil || isNew {
		t.Fatalf("second ingest: new=%v err=%v", isNew, err)
	}

	var title string
	var seenLater bool
	if err := pool.QueryRow(ctx,
		`SELECT title, last_seen_at > first_seen_at FROM listings WHERE external_id = '1'`).Scan(&title, &seenLater); err != nil {
		t.Fatal(err)
	}
	if title != "Flat (renamed)" || !seenLater {
		t.Errorf("title=%q seenLater=%v", title, seenLater)
	}
}

// The first feed sticks, but a narrower one that sees the ad again replaces
// it: an ad from the all-deals car feed later seen on the sale feed is a sale.
func TestFeedNarrows(t *testing.T) {
	svc, pool := newTestService(t)
	ctx := context.Background()
	for _, step := range []struct{ seenOn, want string }{
		{"transport/cars", "transport/cars"},
		{"transport/cars/sell", "transport/cars/sell"},
		{"transport/cars", "transport/cars/sell"},     // broader again: kept
		{"transport/cars/buy", "transport/cars/sell"}, // a sibling: kept
		{"transport/carsx/sell", "transport/cars/sell"},
	} {
		if _, err := svc.Ingest(ctx, listing("1", step.seenOn)); err != nil {
			t.Fatal(err)
		}
		var feed string
		if err := pool.QueryRow(ctx, `SELECT feed FROM listings WHERE external_id = '1'`).Scan(&feed); err != nil {
			t.Fatal(err)
		}
		if feed != step.want {
			t.Errorf("after %s: feed %q, want %q", step.seenOn, feed, step.want)
		}
	}
}

func TestSeedingAndOutbox(t *testing.T) {
	svc, pool := newTestService(t)
	ctx := context.Background()

	// A feed's first listings are stored but not announced.
	if _, err := svc.Ingest(ctx, listing("1", "riga/centre/hand_over")); err != nil {
		t.Fatal(err)
	}
	var queued int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM listings_outbox`).Scan(&queued); err != nil {
		t.Fatal(err)
	}
	if queued != 0 {
		t.Fatalf("seed window: outbox has %d rows, want 0", queued)
	}

	// Once the feed is old enough, new listings are queued exactly once.
	if _, err := pool.Exec(ctx, `UPDATE feed_state SET first_seen_at = now() - interval '1 hour'`); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err := svc.Ingest(ctx, listing("2", "riga/centre/hand_over")); err != nil {
			t.Fatal(err)
		}
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM listings_outbox`).Scan(&queued); err != nil {
		t.Fatal(err)
	}
	if queued != 1 {
		t.Fatalf("outbox has %d rows, want 1", queued)
	}

	var got []string
	n, err := svc.RelayOutbox(ctx, 10, func(_ context.Context, l events.ListingDiscovered) error {
		got = append(got, l.ExternalID)
		return nil
	})
	if err != nil || n != 1 || len(got) != 1 || got[0] != "2" {
		t.Fatalf("relay: n=%d got=%v err=%v", n, got, err)
	}
	if n, _ := svc.RelayOutbox(ctx, 10, func(context.Context, events.ListingDiscovered) error { return nil }); n != 0 {
		t.Errorf("second relay published %d, want 0", n)
	}
}

func TestPurgeKeepsRecentlySeen(t *testing.T) {
	svc, pool := newTestService(t)
	ctx := context.Background()

	for _, id := range []string{"old", "kept"} {
		if _, err := svc.Ingest(ctx, listing(id, "")); err != nil {
			t.Fatal(err)
		}
	}
	// "old" was first seen long ago and not since; "kept" is old but still on a feed.
	if _, err := pool.Exec(ctx, `UPDATE listings SET first_seen_at = now() - interval '30 days',
		last_seen_at = now() - interval '10 days' WHERE external_id = 'old'`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE listings SET first_seen_at = now() - interval '30 days' WHERE external_id = 'kept'`); err != nil {
		t.Fatal(err)
	}

	n, err := svc.Purge(ctx, 7*24*time.Hour)
	if err != nil || n != 1 {
		t.Fatalf("purge: n=%d err=%v", n, err)
	}
	var left string
	if err := pool.QueryRow(ctx, `SELECT external_id FROM listings`).Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left != "kept" {
		t.Errorf("left = %q, want kept", left)
	}
}

func TestDetailsSurviveScrapes(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()

	l := listing("1", "riga/centre/hand_over")
	if _, err := svc.Ingest(ctx, l); err != nil {
		t.Fatal(err)
	}
	enriched := l
	enriched.Attrs = map[string]any{"rooms": 2.0, "house_type": "Ķieģeļu"}
	if err := svc.SaveDetails(ctx, l, enriched); err != nil {
		t.Fatal(err)
	}
	// The next scrape rewrites attrs from the list page and must not lose
	// what the ad page added, nor the feed the ad was first found on.
	l.Attrs = map[string]any{"rooms": 3.0}
	l.Feed = "riga/all/hand_over"
	if _, err := svc.Ingest(ctx, l); err != nil {
		t.Fatal(err)
	}

	recent, err := svc.Recent(ctx, "ss.com", 10)
	if err != nil || len(recent) != 1 {
		t.Fatalf("recent = %v, %v", recent, err)
	}
	got := recent[0]
	if got.Listing.Attrs["house_type"] != "Ķieģeļu" || got.Listing.Attrs["rooms"] != 3.0 {
		t.Errorf("attrs = %v, want the ad page's house_type and the feed's new rooms", got.Listing.Attrs)
	}
	if got.Listing.Feed != "riga/centre/hand_over" {
		t.Errorf("feed = %q, want the first one", got.Listing.Feed)
	}

	one, err := svc.Get(ctx, got.ID)
	if err != nil || one.DetailedAt == nil || one.Listing.ExternalID != "1" {
		t.Fatalf("get = %+v, %v", one, err)
	}
	if err := svc.MarkGone(ctx, "ss.com", "1"); err != nil {
		t.Fatal(err)
	}
	if one, _ = svc.Get(ctx, got.ID); one.Active {
		t.Error("still active after MarkGone")
	}
	if _, err := svc.Get(ctx, got.ID+100); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing listing: err = %v, want ErrNotFound", err)
	}
}

// Reading an ad's page again keeps what the first read added: it is the
// listing as stored, details merged, that comes back enriched.
func TestDetailsReadAgain(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	l := listing("1", "")
	l.Attrs = map[string]any{"rooms": 2.0, "fuel": "petrol"}
	if _, err := svc.Ingest(ctx, l); err != nil {
		t.Fatal(err)
	}
	read := l
	read.Attrs = map[string]any{"rooms": 2.0, "fuel": "petrol/gas", "region": "Rīga"}
	for range 2 {
		if err := svc.KeepAdPage(ctx, events.AdPageRead{Listing: l, Read: &read}); err != nil {
			t.Fatal(err)
		}
		recent, err := svc.Recent(ctx, "ss.com", 1)
		if err != nil || len(recent) != 1 || !reflect.DeepEqual(recent[0].Listing.Attrs, read.Attrs) {
			t.Fatalf("attrs = %v (err %v), want %v", recent, err, read.Attrs)
		}
		l = recent[0].Listing
	}
	// What the page no longer says goes.
	read.Attrs = map[string]any{"rooms": 2.0, "fuel": "petrol/gas"}
	if err := svc.KeepAdPage(ctx, events.AdPageRead{Listing: l, Read: &read}); err != nil {
		t.Fatal(err)
	}
	if recent, _ := svc.Recent(ctx, "ss.com", 1); !reflect.DeepEqual(recent[0].Listing.Attrs, read.Attrs) {
		t.Errorf("attrs = %v, want %v", recent[0].Listing.Attrs, read.Attrs)
	}
}

// A read that was under way when the list's facts changed does not bring the
// old ones back, then or at a later read.
func TestDetailsReadMeanwhile(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	l := listing("1", "")
	ingest := func(km float64) events.ListingDiscovered {
		t.Helper()
		l.Attrs = map[string]any{"mileage_km": km, "fuel": "petrol"}
		if _, err := svc.Ingest(ctx, l); err != nil {
			t.Fatal(err)
		}
		return l
	}
	keep := func(before events.ListingDiscovered, page map[string]any) events.ListingDiscovered {
		t.Helper()
		read := before
		read.Attrs = maps.Clone(before.Attrs)
		maps.Copy(read.Attrs, page)
		if err := svc.KeepAdPage(ctx, events.AdPageRead{Listing: before, Read: &read}); err != nil {
			t.Fatal(err)
		}
		recent, err := svc.Recent(ctx, "ss.com", 1)
		if err != nil || len(recent) != 1 {
			t.Fatalf("recent = %v, %v", recent, err)
		}
		return recent[0].Listing
	}
	page := map[string]any{"fuel": "petrol/gas", "gearbox": "manual"}
	want := map[string]any{"mileage_km": 190000.0, "fuel": "petrol/gas", "gearbox": "manual"}

	before := ingest(19000)
	ingest(190000)
	got := keep(before, page)
	if !reflect.DeepEqual(got.Attrs, want) {
		t.Errorf("attrs = %v, want %v", got.Attrs, want)
	}
	if got = keep(got, page); !reflect.DeepEqual(got.Attrs, want) {
		t.Errorf("read again: attrs = %v, want %v", got.Attrs, want)
	}
}

// An edited ad (another title) is to be read again; its old details stay
// until then.
func TestEditedAdIsReadAgain(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	l := listing("1", "")
	for _, scanned := range []bool{false, true} {
		l.Scanned, l.Title = false, "before"
		if _, err := svc.Ingest(ctx, l); err != nil {
			t.Fatal(err)
		}
		read := l
		read.Attrs = map[string]any{"region": "Rīga"}
		if err := svc.SaveDetails(ctx, l, read); err != nil {
			t.Fatal(err)
		}
		detailed := func() StoredAd {
			ads, err := svc.ByURL(ctx, "ss.com", l.URL)
			if err != nil || len(ads) != 1 {
				t.Fatalf("stored = %+v, err %v", ads, err)
			}
			return ads[0]
		}
		l.Scanned = scanned
		if _, err := svc.Ingest(ctx, l); err != nil || !detailed().Detailed {
			t.Fatalf("scanned %v: seen again unchanged: detailed %v, err %v", scanned, detailed().Detailed, err)
		}
		l.Title = "after"
		if _, err := svc.Ingest(ctx, l); err != nil {
			t.Fatal(err)
		}
		if a := detailed(); a.Detailed || a.Listing.Attrs["region"] != "Rīga" {
			t.Errorf("scanned %v: edited: detailed %v, attrs %v; want unread, region kept", scanned, a.Detailed, a.Listing.Attrs)
		}
	}
}

// A new ad at an address another ad had: that one is off the site. A known
// one seen again changes nothing.
func TestAddressReused(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	at := func(id, url string, scanned bool) events.ListingDiscovered {
		l := listing(id, "")
		l.URL, l.Scanned = url, scanned
		return l
	}
	active := func(want ...string) {
		t.Helper()
		got := []string{}
		ads, err := svc.StoredIn(ctx, "ss.com", "")
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range ads {
			if a.Active {
				got = append(got, a.Listing.ExternalID)
			}
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Fatalf("active = %v, want %v", got, want)
		}
	}
	ingest := func(ls ...events.ListingDiscovered) {
		t.Helper()
		for _, l := range ls {
			if _, err := svc.Ingest(ctx, l); err != nil {
				t.Fatal(err)
			}
		}
	}
	ingest(at("1", "https://x/a", false), at("2", "https://x/b", false), at("3", "", false), at("4", "", false))
	active("1", "2", "3", "4")
	ingest(at("5", "https://x/a", false))
	active("2", "3", "4", "5")
	ingest(at("6", "https://x/b", true))
	active("3", "4", "5", "6")
	ingest(at("5", "https://x/a", false), at("6", "https://x/b", true))
	active("3", "4", "5", "6")
	ads, err := svc.ByURL(ctx, "ss.com", "https://x/a")
	if err != nil || len(ads) != 2 || ads[0].Listing.ExternalID != "5" || ads[1].Active {
		t.Errorf("by address = %+v (err %v), want 5, then the retired 1", ads, err)
	}
}

func TestStoredLike(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	for id, model := range map[string]string{"1": "A4", "2": "A4", "3": "A6"} {
		l := listing(id, "")
		l.Location, l.Attrs = "transport/cars/audi/"+strings.ToLower(model), map[string]any{"make": "Audi", "model": model}
		if _, err := svc.Ingest(ctx, l); err != nil {
			t.Fatal(err)
		}
	}
	ads, err := svc.StoredLike(ctx, "ss.com", "transport/cars/", "Audi", "A4")
	if err != nil || len(ads) != 2 {
		t.Fatalf("like A4 = %+v (err %v), want 2", ads, err)
	}
	if ago := time.Since(ads[0].LastSeen); ago < -time.Minute || ago > time.Minute {
		t.Errorf("last seen %v, want now", ads[0].LastSeen)
	}
}

func TestCarPeers(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()

	car := func(id, model, fuel string, year float64, km any, price float64) events.ListingDiscovered {
		attrs := map[string]any{"make": "BMW", "model": model, "year": year, "fuel": fuel}
		if km != nil {
			attrs["mileage_km"] = km
		}
		return events.ListingDiscovered{
			Source: "ss.com", ExternalID: id, Title: "BMW", URL: "https://x/" + id,
			Feed: "transport/cars/bmw/sell", Location: "transport/cars/bmw/" + model,
			Attrs: attrs, PriceValue: &price, Price: "€",
		}
	}
	petrol := car("d", "520", "petrol", 2016, 150000.0, 11000)
	petrol.Attrs["engine_l"] = 2.0
	for _, l := range []events.ListingDiscovered{
		car("self", "520", "diesel", 2016, 180000.0, 9000),
		car("a", "520", "diesel", 2015, 200000.0, 10000),
		car("b", "520", "diesel", 2018, nil, 14000),     // no mileage: 0
		car("c", "520", "diesel", 2019, 90000.0, 18000), // out of years
		petrol,
		car("e", "530", "diesel", 2016, 150000.0, 12000),
		car("f", "520", "diesel", 2017, "?", 12500), // odd mileage: unknown, not an error
	} {
		if _, err := svc.Ingest(ctx, l); err != nil {
			t.Fatal(err)
		}
	}
	noPrice := car("g", "520", "diesel", 2016, 1.0, 0)
	noPrice.PriceValue = nil
	if _, err := svc.Ingest(ctx, noPrice); err != nil {
		t.Fatal(err)
	}
	// Ad "a"'s page was read: its equipment comes from the details.
	before := car("a", "520", "diesel", 2015, 200000.0, 10000)
	read := before
	read.Attrs = map[string]any{"equipment": []any{"cruise", "xenon"}}
	for k, v := range before.Attrs {
		read.Attrs[k] = v
	}
	if err := svc.SaveDetails(ctx, before, read); err != nil {
		t.Fatal(err)
	}

	peers, err := svc.CarPeers(ctx, PeerQuery{Source: "ss.com", Make: "BMW", Model: "520", YearMin: 2014, YearMax: 2018, Exclude: "self"})
	if err != nil {
		t.Fatal(err)
	}
	got := map[float64]Peer{}
	for _, p := range peers {
		got[p.Price] = p
	}
	at := func(price float64, year int, km float64, fuel string, eq ...string) Peer {
		return Peer{Feed: "transport/cars/bmw/sell", Location: "transport/cars/bmw/520", Price: price, Year: year, MileageKm: km, Fuel: fuel, Equipment: eq}
	}
	want := map[float64]Peer{
		10000: at(10000, 2015, 200000, "diesel", "cruise", "xenon"),
		14000: at(14000, 2018, 0, "diesel"),
		12500: at(12500, 2017, 0, "diesel"),
		11000: at(11000, 2016, 150000, "petrol"),
	}
	p := want[11000]
	p.EngineL = 2
	want[11000] = p
	if len(got) != len(want) || len(peers) != len(want) {
		t.Fatalf("peers = %+v, want %+v", peers, want)
	}
	for k, w := range want {
		if !reflect.DeepEqual(got[k], w) {
			t.Errorf("peer at %v = %+v, want %+v", k, got[k], w)
		}
	}

	// The car's own earlier ad (a repost) is no peer.
	earlier := car("h", "520", "diesel", 2016, 180000.0, 9500)
	earlier.Fingerprint = "car|sell|bmw|520|2016"
	if _, err := svc.Ingest(ctx, earlier); err != nil {
		t.Fatal(err)
	}
	q := PeerQuery{Source: "ss.com", Make: "BMW", Model: "520", YearMin: 2014, YearMax: 2018, Exclude: "self"}
	if all, _ := svc.CarPeers(ctx, q); len(all) != 5 {
		t.Errorf("%d peers, want 5 with the earlier ad", len(all))
	}
	q.Fingerprint = earlier.Fingerprint
	if mine, _ := svc.CarPeers(ctx, q); len(mine) != 4 {
		t.Errorf("%d peers, want 4: its own earlier ad left out", len(mine))
	}
}

func TestReposts(t *testing.T) {
	svc, pool := newTestService(t)
	ctx := context.Background()

	ad := func(id string, price float64) events.ListingDiscovered {
		l := listing(id, "") // no feed: announced at once
		l.Fingerprint, l.PriceValue, l.Price = "car|sell|bmw|520|2016|2|diesel|189000", &price, "€"
		return l
	}
	announced := func() []events.ListingDiscovered {
		t.Helper()
		var out []events.ListingDiscovered
		if _, err := svc.RelayOutbox(ctx, 10, func(_ context.Context, l events.ListingDiscovered) error {
			out = append(out, l)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return out
	}

	for _, l := range []events.ListingDiscovered{ad("1", 9000), listing("other", "")} {
		if _, err := svc.Ingest(ctx, l); err != nil {
			t.Fatal(err)
		}
	}
	if got := announced(); len(got) != 2 || got[0].RepostOf != nil || got[1].RepostOf != nil {
		t.Fatalf("first sight: %+v, want two plain new ads", got)
	}
	var firstSeen time.Time
	if err := pool.QueryRow(ctx, `SELECT first_seen_at FROM listings WHERE external_id = '1'`).Scan(&firstSeen); err != nil {
		t.Fatal(err)
	}

	// Deleted and posted again, cheaper: a new ID, the same item.
	if _, err := svc.Ingest(ctx, ad("2", 8500)); err != nil {
		t.Fatal(err)
	}
	got := announced()
	if len(got) != 1 || got[0].RepostOf == nil {
		t.Fatalf("repost: %+v, want one announced as a repost", got)
	}
	r := got[0].RepostOf
	if r.ExternalID != "1" || r.Times != 1 || r.PriceValue == nil || *r.PriceValue != 9000 || !r.FirstListed.Equal(firstSeen) {
		t.Errorf("repost of = %+v, want ad 1 at 9000 first seen %v", r, firstSeen)
	}

	// A third time: the latest earlier ad, but the item's first sighting.
	if _, err := svc.Ingest(ctx, ad("3", 8000)); err != nil {
		t.Fatal(err)
	}
	if got := announced(); len(got) != 1 || got[0].RepostOf.ExternalID != "2" || got[0].RepostOf.Times != 2 || !got[0].RepostOf.FirstListed.Equal(firstSeen) {
		t.Errorf("second repost = %+v", got)
	}

	// Seeing an ad again is no repost, and an ad without a fingerprint
	// keeps the one it had.
	again := ad("1", 9000)
	again.Fingerprint = ""
	if _, err := svc.Ingest(ctx, again); err != nil {
		t.Fatal(err)
	}
	if got := announced(); len(got) != 0 {
		t.Errorf("known ad announced: %+v", got)
	}
	var fp string
	if err := pool.QueryRow(ctx, `SELECT fingerprint FROM listings WHERE external_id = '1'`).Scan(&fp); err != nil || fp == "" {
		t.Errorf("fingerprint after a scrape without one = %q (err %v), want it kept", fp, err)
	}
}

// A full scan stores ads without announcing them, yet a scanned ad's first
// regular sight is still new: the scan neither floods nor swallows alerts.
func TestStoreScanned(t *testing.T) {
	svc, pool := newTestService(t)
	ctx := context.Background()
	outbox := func() (n int) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM listings_outbox`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	known := listing("known", "")
	if _, err := svc.Ingest(ctx, known); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	for _, l := range []events.ListingDiscovered{listing("scanned", ""), known} {
		l.Scanned = true
		if isNew, err := svc.Ingest(ctx, l); err != nil || isNew {
			t.Fatalf("scanned %s: new=%v err=%v, want stored silently", l.ExternalID, isNew, err)
		}
	}
	if n, err := svc.CountSeenSince(ctx, "ss.com", []string{"known", "scanned", "other"}, start); err != nil || n != 2 {
		t.Errorf("seen since the scan began = %d (err %v), want 2", n, err)
	}
	if n := outbox(); n != 1 {
		t.Fatalf("outbox has %d, want only the regular ingest's 1", n)
	}
	ids, err := svc.KnownIDs(ctx, "ss.com", []string{"known", "scanned"})
	if err != nil || !ids["known"] || ids["scanned"] {
		t.Errorf("known = %v (err %v), want only the regularly seen ad", ids, err)
	}

	// The feeds see it: new, announced once; the known ad stays known.
	if isNew, err := svc.Ingest(ctx, listing("scanned", "")); err != nil || !isNew {
		t.Errorf("first regular sight: new=%v err=%v, want new", isNew, err)
	}
	if isNew, _ := svc.Ingest(ctx, listing("scanned", "")); isNew {
		t.Error("second regular sight is new again")
	}
	if isNew, _ := svc.Ingest(ctx, known); isNew {
		t.Error("a scan made a known ad new")
	}
	if n := outbox(); n != 2 {
		t.Errorf("outbox has %d, want 2", n)
	}

	// After the scan: the ad it did not see is gone.
	if _, err := pool.Exec(ctx, `UPDATE listings SET last_seen_at = now() - interval '1 hour' WHERE external_id = 'known'`); err != nil {
		t.Fatal(err)
	}
	unseen, err := svc.UnseenSince(ctx, "ss.com", start)
	if err != nil || len(unseen) != 1 || unseen[0].ExternalID != "known" {
		t.Fatalf("unseen = %+v (err %v), want the known ad", unseen, err)
	}
	if err := svc.KeepAdPage(ctx, events.AdPageRead{Listing: unseen[0], Gone: true}); err != nil {
		t.Fatal(err)
	}
	if err := svc.KeepAdPage(ctx, events.AdPageRead{Listing: unseen[0]}); !errors.Is(err, ErrNoRead) {
		t.Errorf("an ad page read with no result: err = %v, want ErrNoRead", err)
	}
	if cars, err := svc.StoredIn(ctx, "ss.com", "transport/cars/"); err != nil || len(cars) != 0 {
		t.Errorf("stored cars = %d (err %v), want 0: the test ads are not under transport/cars/", len(cars), err)
	}
	all, err := svc.StoredIn(ctx, "ss.com", "")
	if err != nil {
		t.Fatal(err)
	}
	active := 0
	for _, a := range all {
		if a.Active {
			active++
		}
	}
	if len(all) != 2 || active != 1 {
		t.Errorf("stored = %d, %d active; want both, the scanned one active", len(all), active)
	}
}

// An ad keeps the prices it asked before, however it was seen again.
func TestPastPrices(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	stored := func() StoredAd {
		t.Helper()
		ads, err := svc.StoredIn(ctx, "ss.com", "")
		if err != nil || len(ads) != 1 {
			t.Fatalf("stored = %+v, err %v", ads, err)
		}
		return ads[0]
	}
	ask := func(price float64, scanned bool) {
		t.Helper()
		l := listing("1", "")
		l.PriceValue, l.Scanned = &price, scanned
		if _, err := svc.Ingest(ctx, l); err != nil {
			t.Fatal(err)
		}
	}
	ask(9000, false)
	ask(9000, true)
	if a := stored(); len(a.PastPrices) != 0 || a.FirstSeen.IsZero() || !a.OnSaleSince.Equal(a.FirstSeen) {
		t.Fatalf("new = %+v", a)
	}
	ask(8500.5, true)
	ask(8500.5, false)
	ask(8000, false)
	l := listing("1", "") // no price: "negotiable"
	l.PriceValue = nil
	if _, err := svc.Ingest(ctx, l); err != nil {
		t.Fatal(err)
	}
	ask(7000, false)
	var got []float64
	for _, p := range stored().PastPrices {
		got = append(got, p.Price)
		if ago := time.Since(p.Seen); ago < -time.Minute || ago > time.Minute {
			t.Errorf("seen at %v on %v, want now", p.Price, p.Seen)
		}
	}
	if want := []float64{9000, 8500.5, 8000}; !slices.Equal(got, want) {
		t.Errorf("past prices = %v, want %v", got, want)
	}
	for i := range 60 {
		ask(float64(100+i), i%2 == 0)
	}
	if past := stored().PastPrices; len(past) != 50 || past[0].Price != 9000 || past[49].Price != 158 {
		t.Errorf("%d past prices, first %v, last %v; want 50, the first kept", len(past), past[0], past[len(past)-1])
	}
}

// A purged ad leaves its past to the next one of its item.
func TestPurgeKeepsHistory(t *testing.T) {
	svc, pool := newTestService(t)
	ctx := context.Background()
	add := func(id, print string, price float64, first, last int) {
		t.Helper()
		l := listing(id, "")
		l.PriceValue, l.Fingerprint, l.URL = &price, print, "https://x/"+id
		if _, err := svc.Ingest(ctx, l); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `UPDATE listings SET first_seen_at = now() - make_interval(days => $2),
			last_seen_at = now() - make_interval(days => $3) WHERE external_id = $1`, id, first, last); err != nil {
			t.Fatal(err)
		}
	}
	add("a1", "car", 9900, 100, 60)
	add("a2", "car", 9500, 59, 40)
	add("a3", "car", 9000, 39, 0)
	add("a4", "car", 8000, 5, 0) // a later one: a3 was the next
	add("b1", "other", 5000, 90, 40)
	add("b2", "other", 5000, 80, 0) // for sale at the same time as b1
	add("c1", "", 1000, 90, 40)
	add("c2", "", 1000, 30, 0)
	if _, err := pool.Exec(ctx, `UPDATE listings SET past_prices = jsonb_build_array(jsonb_build_object('price', 9100, 'seen', now() - interval '20 days'))
		WHERE external_id = 'a3'`); err != nil {
		t.Fatal(err)
	}
	for range 2 { // again: nothing more to hand over
		if _, err := svc.Purge(ctx, 30*24*time.Hour); err != nil {
			t.Fatal(err)
		}
	}
	ads, err := svc.StoredIn(ctx, "ss.com", "")
	if err != nil {
		t.Fatal(err)
	}
	type past struct {
		days   int
		prices []float64
	}
	got := map[string]past{}
	for _, a := range ads {
		p := past{days: int(time.Since(a.OnSaleSince).Hours()/24 + 0.5)}
		for _, x := range a.PastPrices {
			p.prices = append(p.prices, x.Price)
		}
		got[a.Listing.ExternalID] = p
	}
	want := map[string]past{"a3": {100, []float64{9900, 9500, 9100}}, "a4": {5, nil}, "b2": {80, nil}, "c2": {30, nil}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("after the purge: %+v, want %+v", got, want)
	}
}
