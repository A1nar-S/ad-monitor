package gems

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/A1nar-S/advertisiment-monitoring/internal/events"
	"github.com/A1nar-S/advertisiment-monitoring/internal/sources"
)

// Needs a real Postgres: TEST_DATABASE_URL=postgres://... go test ./internal/gems
func newTestService(t *testing.T) *Service {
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
	if _, err := pool.Exec(ctx, `DROP TABLE IF EXISTS gem_feed_order, gems, gem_scans, gems_migrations`); err != nil {
		t.Fatal(err)
	}
	svc := NewService(pool, things{})
	for range 2 { // the second run proves migrations are idempotent
		if err := svc.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
	}
	return svc
}

// things is a category to test the engine with: an item is rated by its
// price alone (cheaper is better), and one under 10 000 is worth its ad
// page, which adds a shape (narrowing the colour, as a model a make).
type things struct{}

func (things) ID() string { return "things" }
func (things) Spec() Spec {
	return Spec{
		Fields: []Field{
			{Key: "colour", Kind: Choice, Control: "chips", Card: true},
			{Key: "shape", Kind: Choice, Control: "chips", Detail: true, DependsOn: "colour"},
			{Key: "year", Kind: Range, Control: "range", Known: true},
			{Key: "marks", Kind: List, Control: Has, Options: []string{"dent", "scratch"}},
		},
		Sorts: []Sort{{ID: "newest", Key: "year", Desc: true}},
	}
}
func (things) Brief(_ sources.Source, l events.ListingDiscovered) (string, map[string]any) {
	return "Thing " + l.ExternalID, map[string]any{"colour": l.Attrs["colour"]}
}
func (things) Belongs(_ sources.Source, l events.ListingDiscovered) bool {
	return strings.HasSuffix(l.Feed, "/sell")
}
func (things) Rater(_ sources.Source, items []Item) (Rater, bool) {
	return &thingRater{items: items}, true
}

// Identify: a number that starts with a colour says the thing is of it.
func (things) Identify(_ sources.Source, l events.ListingDiscovered, number string) (Identity, events.ListingDiscovered) {
	colour, _, ok := strings.Cut(number, "-")
	if !ok {
		return Identity{Problem: "length"}, l
	}
	l.Attrs = map[string]any{"colour": colour}
	return Identity{Kind: "vin", Generation: colour}, l
}

type thingRater struct{ items []Item }

func (r *thingRater) Update(i int, it Item) { r.items[i] = it }
func (r *thingRater) Rate(i int) (Rated, bool) {
	it := r.items[i]
	l := it.Listing
	if !it.Active || l.PriceValue == nil || !strings.HasSuffix(l.Feed, "/sell") {
		return Rated{}, false
	}
	p := *l.PriceValue
	x := Rated{Item: i, Score: -p / 1000, Display: int(100 - p/200), Buy: "average", Heading: "Thing " + l.ExternalID,
		Overall: "fine", Candidate: p < 10000, Attrs: map[string]any{}}
	if p < 8000 {
		x.Buy = "good"
	}
	if p > 50000 {
		x.Score = math.Inf(-1)
	}
	d := p/10000 - 1
	x.PriceDiff = &d
	text, _ := l.Str("text")
	x.Text = l.Title + " " + text
	x.Description = text
	if ps, ok := l.Attrs["photos"].([]string); ok {
		x.Photos = ps
	}
	x.Components = []Component{{Key: "price", X: -d, Weight: 3, Points: -3 * d, Why: "priced"}}
	x.Fields = []events.Field{{Name: "Price", Value: "fine"}}
	x.Translations = map[string]Text{"lv": {Overall: "labi", Fields: []events.Field{{Name: "Cena", Value: "laba"}},
		Why: map[string]string{"price": "cena"}}}
	for _, k := range []string{"colour", "shape"} {
		if v, ok := l.Str(k); ok {
			x.Attrs[k] = v
		}
	}
	if y, ok := l.Num("year"); ok {
		x.Attrs["year"] = y
	}
	if ms, ok := l.Attrs["marks"]; ok {
		x.Attrs["marks"] = ms
	}
	return x, true
}

// fakeSite lists things for sale on "things/sell", one page per element of
// pages; past the end it repeats the last page, as sites do.
type fakeSite struct {
	pages     [][]events.ListingDiscovered
	fetches   int             // list pages read
	feedErrs  []error         // what the next list page reads fail with
	reads     []string        // ad pages read
	enrichErr error           // every ad page fails with it
	removed   map[string]bool // ads whose page says they were removed
}

func (*fakeSite) Name() string { return "site" }
func (f *fakeSite) FetchFeed(_ context.Context, _ string, page int) ([]events.ListingDiscovered, error) {
	f.fetches++
	if len(f.feedErrs) > 0 {
		err := f.feedErrs[0]
		if f.feedErrs = f.feedErrs[1:]; err != nil {
			return nil, err
		}
	}
	return slices.Clone(f.pages[min(page, len(f.pages))-1]), nil
}
func (*fakeSite) PlanFeeds(w []string, _ int) []string            { return w }
func (*fakeSite) InScope([]string, events.ListingDiscovered) bool { return true }
func (*fakeSite) ScanScope(category string) (sources.ScanScope, bool) {
	return sources.ScanScope{Feed: "things/sell", Location: "things/"}, category == "things"
}
func (*fakeSite) EnrichableKeys() []string { return []string{"shape"} }
func (f *fakeSite) Enrich(_ context.Context, l events.ListingDiscovered) (events.ListingDiscovered, error) {
	f.reads = append(f.reads, l.ExternalID)
	if f.enrichErr != nil {
		return l, f.enrichErr
	}
	if f.removed[l.ExternalID] {
		return l, sources.ErrGone
	}
	out := l
	out.Attrs = map[string]any{"shape": "round"}
	for k, v := range l.Attrs {
		out.Attrs[k] = v
	}
	return out, nil
}

// fakeStore keeps stored ads in memory, and stands in for ingest: what a
// scan hands it (keep, keepAdPage) is stored at once.
type fakeStore struct {
	ads     map[string]*Item
	scanned map[string]bool
}

func newStore() *fakeStore { return &fakeStore{ads: map[string]*Item{}, scanned: map[string]bool{}} }

func (s *fakeStore) keep(_ context.Context, l events.ListingDiscovered) error {
	if !l.Scanned {
		return errors.New("a scan kept an ad not marked Scanned")
	}
	if c, ok := s.ads[l.ExternalID]; ok {
		c.Listing, c.Active = l, true
	} else {
		s.ads[l.ExternalID] = &Item{Listing: l, Active: true}
	}
	s.scanned[l.ExternalID] = true
	return nil
}
func (s *fakeStore) UnseenSince(context.Context, string, time.Time) ([]events.ListingDiscovered, error) {
	var out []events.ListingDiscovered
	for id, c := range s.ads {
		if c.Active && !s.scanned[id] {
			out = append(out, events.ListingDiscovered{ExternalID: id, Feed: c.Listing.Feed, Location: c.Listing.Location})
		}
	}
	return out, nil
}
func (s *fakeStore) keepAdPage(_ context.Context, p events.AdPageRead) error {
	c := s.ads[p.Listing.ExternalID]
	if p.Gone {
		c.Active = false
	} else {
		c.Listing, c.Detailed = *p.Read, true
	}
	return nil
}
func (s *fakeStore) CountSeenSince(_ context.Context, _ string, ids []string, _ time.Time) (int, error) {
	n := 0
	for _, id := range ids {
		if s.scanned[id] {
			n++
		}
	}
	return n, nil
}
func (s *fakeStore) Stored(_ context.Context, _, location string) ([]Item, error) {
	var out []Item
	for _, c := range s.ads {
		if strings.HasPrefix(c.Listing.Location, location) {
			out = append(out, *c)
		}
	}
	return out, nil
}

func thing(id string, price float64, colour string, year float64) events.ListingDiscovered {
	return events.ListingDiscovered{
		Source: "site", ExternalID: id, Title: "A thing", URL: "https://x/" + id, Location: "things/" + colour,
		Price: "€", PriceValue: &price, Attrs: map[string]any{"colour": colour, "year": year},
	}
}

// pacing records a scanner's waits and pauses without spending the time.
type pacing struct {
	waits  int
	pauses []time.Duration
}

func (p *pacing) wait(ctx context.Context, _ string) bool { p.waits++; return ctx.Err() == nil }
func (p *pacing) sleep(ctx context.Context, d time.Duration) bool {
	p.pauses = append(p.pauses, d)
	return ctx.Err() == nil
}

func newScanner(svc *Service, site *fakeSite, store *fakeStore, pace *pacing, maxPages int) *Scanner {
	return &Scanner{
		Service: svc, Store: store, Keep: store.keep, KeepAdPage: store.keepAdPage, Sources: sources.NewRegistry(site),
		Wait: pace.wait, Sleep: pace.sleep, DetailGap: time.Second, MaxPages: maxPages, PollEvery: time.Millisecond,
	}
}

// runScan requests, claims and runs one scan, returning its record.
func runScan(t *testing.T, svc *Service, scanner *Scanner) Scan {
	t.Helper()
	ctx := context.Background()
	if _, err := svc.RequestScan(ctx, "site", "things", Full); err != nil {
		t.Fatal(err)
	}
	r, err := svc.q.ClaimScan(ctx, []string{"site"})
	if err != nil {
		t.Fatal(err)
	}
	scanner.run(ctx, scanOf(r))
	scan, _, err := svc.LatestScan(ctx, "site", "things")
	if err != nil {
		t.Fatal(err)
	}
	return scan
}

func TestScan(t *testing.T) {
	svc := newTestService(t)
	ctx := context.Background()

	site := &fakeSite{pages: [][]events.ListingDiscovered{
		{thing("a", 5000, "red", 2020), thing("b", 9000, "blue", 2015), thing("c", 12000, "red", 2018)},
		{thing("d", 7000, "blue", 2022), thing("huge", 90000, "red", 2010)},
	}}
	store := newStore()
	sold := thing("sold", 6000, "red", 2019)
	sold.Feed = "things/sell"
	store.ads["sold"] = &Item{Listing: sold, Active: true}
	pace := &pacing{}
	scanner := newScanner(svc, site, store, pace, 10)

	if _, err := svc.RequestScan(ctx, "site", "things", Full); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RequestScan(ctx, "site", "things", Full); !errors.Is(err, ErrBusy) {
		t.Fatalf("second request: err = %v, want ErrBusy", err)
	}
	if _, err := svc.RequestScan(ctx, "site", "flats", Full); !errors.Is(err, ErrBadQuery) {
		t.Errorf("unknown category: err = %v, want ErrBadQuery", err)
	}
	r, err := svc.q.ClaimScan(ctx, []string{"site"})
	if err != nil {
		t.Fatal(err)
	}
	scanner.run(ctx, scanOf(r))

	scan, ok, err := svc.LatestScan(ctx, "site", "things")
	if err != nil || !ok {
		t.Fatalf("latest: %v %v", ok, err)
	}
	if scan.Status != "done" || scan.Category != "things" || scan.Pages != 5 || scan.Ads != 5 || scan.Gone != 1 || scan.Rated != 5 {
		t.Errorf("scan = %+v, want done after 5 pages (two repeats, the top again), 5 ads, 1 gone, 5 rated", scan)
	}
	if store.ads["sold"].Active {
		t.Error("the ad no longer listed is still active")
	}
	// Pass 2: the candidates' ad pages, best first.
	if !slices.Equal(site.reads, []string{"a", "d", "b"}) {
		t.Errorf("ad pages read = %v, want a, d, b (under 10 000, best first)", site.reads)
	}
	if scan.Phase != "detailing" || scan.DetailTotal != 3 || scan.Detailed != 3 {
		t.Errorf("detail progress = %s %d/%d, want detailing 3/3", scan.Phase, scan.Detailed, scan.DetailTotal)
	}
	if pace.waits != 5+3 {
		t.Errorf("%d throttle waits, want one per feed page (5) and ad page (3)", pace.waits)
	}
	for _, d := range pace.pauses {
		if d < time.Second || d > 3*time.Second/2 {
			t.Errorf("pause %v, want the 1 s gap stretched by at most half", d)
		}
	}

	page, err := svc.List(ctx, "site", "things", Query{})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 5 || len(page.Items) != 5 || page.Detailed != 3 || page.All != 5 {
		t.Fatalf("listed %d of %d, %d of %d detailed; want 5, 3 detailed", len(page.Items), page.Total, page.Detailed, page.All)
	}
	best, last := page.Items[0], page.Items[4]
	if best.ExternalID != "a" || best.Heading != "Thing a" || best.Buy != "good" || best.Score != 75 || !best.Detailed ||
		best.Attrs["shape"] != "round" || best.Attrs["year"] != 2020.0 || best.PriceDiff == nil || len(best.Components) != 1 {
		t.Errorf("best = %+v", best)
	}
	if last.ExternalID != "huge" {
		t.Errorf("last = %s, want the one with too little known", last.ExternalID)
	}
	if best.Overall != "fine" || best.Fields[0].Value != "fine" || best.Components[0].Why != "priced" {
		t.Errorf("in English: %q %v %v", best.Overall, best.Fields, best.Components)
	}
	for lang, want := range map[string]string{"lv": "labi", "de": "fine"} {
		p, err := svc.List(ctx, "site", "things", Query{Lang: lang})
		if err != nil {
			t.Fatal(err)
		}
		g := p.Items[0]
		if lang == "lv" && (g.Overall != want || g.Fields[0].Value != "laba" || g.Components[0].Why != "cena") ||
			lang != "lv" && g.Overall != want {
			t.Errorf("in %s: %q %v %v", lang, g.Overall, g.Fields, g.Components)
		}
	}
	f := page.Facets
	if len(f["colour"]) != 2 || f["colour"][0] != (Facet{Value: "blue", Count: 2}) || len(f["shape"]) != 2 ||
		f["shape"][1] != (Facet{Value: "round", Parent: "red", Count: 1}) {
		t.Errorf("facets = %+v", f)
	}
	if n := countOf(page.Buys); n["good"] != 2 || n["good"]+n["average"]+n["bad"]+n["check"] != 5 {
		t.Errorf("verdict counts = %+v", page.Buys)
	}

	// Each filter narrows the others' counts, never its own: its other
	// values stay on offer. A colour's counts ignore the shape too (picking
	// a colour clears the shape it narrows).
	for _, tt := range []struct {
		name          string
		q             Query
		colour, shape map[string]int
		buys          map[string]int
	}{
		{"red", Query{Choices: map[string][]string{"colour": {"red"}}},
			map[string]int{"red": 3, "blue": 2}, map[string]int{"round": 1}, map[string]int{"good": 1, "average": 2}},
		{"round", Query{Choices: map[string][]string{"shape": {"round"}}},
			map[string]int{"red": 3, "blue": 2}, map[string]int{"round": 3}, map[string]int{"good": 2, "average": 1}},
		{"6000 to 10 000", Query{MinPrice: 6000, MaxPrice: 10000},
			map[string]int{"blue": 2}, map[string]int{"round": 2}, map[string]int{"good": 1, "average": 1}},
		{"good buys", Query{Buy: "good"},
			map[string]int{"red": 1, "blue": 1}, map[string]int{"round": 2}, map[string]int{"good": 2, "average": 3}},
	} {
		p, err := svc.List(ctx, "site", "things", tt.q)
		if err != nil {
			t.Fatal(err)
		}
		if c, sh, b := countOf(p.Facets["colour"]), countOf(p.Facets["shape"]), countOf(p.Buys); !maps.Equal(c, tt.colour) ||
			!maps.Equal(sh, tt.shape) || !maps.Equal(b, tt.buys) {
			t.Errorf("%s: colours %v, shapes %v, verdicts %v; want %v, %v, %v", tt.name, c, sh, b, tt.colour, tt.shape, tt.buys)
		}
	}

	for _, tt := range []struct {
		name string
		q    Query
		want []string
	}{
		{"good buys", Query{Buy: "good"}, []string{"a", "d"}},
		{"red", Query{Choices: map[string][]string{"colour": {"red"}}}, []string{"a", "c", "huge"}},
		{"red or blue, round", Query{Choices: map[string][]string{"colour": {"red", "blue"}, "shape": {"round"}}}, []string{"a", "d", "b"}},
		{"from 2018", Query{Ranges: map[string][2]float64{"year": {2018, 0}}}, []string{"a", "d", "c"}},
		{"2015 to 2020", Query{Ranges: map[string][2]float64{"year": {2015, 2020}}}, []string{"a", "b", "c"}},
		{"price 6000 to 10 000", Query{MinPrice: 6000, MaxPrice: 10000}, []string{"d", "b"}},
		{"read only", Query{DetailedOnly: true}, []string{"a", "d", "b"}},
		{"cheapest", Query{Sort: "price"}, []string{"a", "d", "b", "c", "huge"}},
		{"newest", Query{Sort: "newest"}, []string{"d", "a", "c", "b", "huge"}},
		{"furthest below", Query{Sort: "discount"}, []string{"a", "d", "b", "c", "huge"}},
	} {
		p, err := svc.List(ctx, "site", "things", tt.q)
		var got []string
		for _, g := range p.Items {
			got = append(got, g.ExternalID)
		}
		if err != nil || !slices.Equal(got, tt.want) || p.Total != len(tt.want) {
			t.Errorf("%s: %v (total %d, err %v), want %v", tt.name, got, p.Total, err, tt.want)
		}
	}
	for _, q := range []Query{
		{Buy: "maybe"}, {Sort: "colour"}, {Choices: map[string][]string{"year": {"2020"}}},
		{Ranges: map[string][2]float64{"colour": {1, 0}}}, {Choices: map[string][]string{"smell": {"x"}}},
	} {
		if _, err := svc.List(ctx, "site", "things", q); !errors.Is(err, ErrBadQuery) {
			t.Errorf("%+v: err = %v, want ErrBadQuery", q, err)
		}
	}
	if _, err := svc.List(ctx, "site", "flats", Query{}); !errors.Is(err, ErrBadQuery) {
		t.Errorf("unknown category: err = %v", err)
	}

	// Words: all of them, whatever the case and accents, in the title or the
	// ad's text (an ad not read is known by its title only); the counts
	// follow, and LIKE's own signs are just characters.
	texts := map[string]string{"a": "Pilnpiedziņa QUATTRO, 100% kārtībā", "d": "quattro, a_b, atpakaļskata kamera", "b": `back\slash`}
	for _, page := range site.pages {
		for _, l := range page {
			if text, ok := texts[l.ExternalID]; ok {
				l.Attrs["text"] = text
			}
		}
	}
	runScan(t, svc, scanner)
	for text, want := range map[string][]string{
		"": {"a", "d", "b", "c", "huge"}, "  ": {"a", "d", "b", "c", "huge"}, "thing": {"a", "d", "b", "c", "huge"},
		"quattro": {"a", "d"}, "Quattro pilnpiedzina": {"a"}, "ATPAKALSKATA": {"d"}, "quattro xenon": nil,
		"100%": {"a"}, "%": {"a"}, "a_b": {"d"}, "_": {"d"}, `\`: {"b"}, "'": nil, "quat\x00tro": {"a", "d"}, "\xff": {"a", "d", "b", "c", "huge"},
	} {
		p, err := svc.List(ctx, "site", "things", Query{Text: text})
		var got []string
		for _, g := range p.Items {
			got = append(got, g.ExternalID)
		}
		n, buys := 0, 0
		for _, c := range p.Facets["colour"] {
			n += c.Count
		}
		for _, b := range p.Buys {
			buys += b.Count
		}
		if err != nil || !slices.Equal(got, want) || p.Total != len(want) || n != len(want) || buys != len(want) {
			t.Errorf("words %q: %v (total %d, facets %d, verdicts %d, err %v), want %v", text, got, p.Total, n, buys, err, want)
		}
	}

	// Done, a new scan may be requested; ad pages read before are not read
	// again.
	site.reads = nil
	if scan := runScan(t, svc, scanner); scan.Status != "done" || scan.DetailTotal != 0 || len(site.reads) != 0 {
		t.Errorf("second scan: %+v, read %v; want nothing new to read", scan, site.reads)
	}
}

// countOf is facets as value → count, a value seen twice (under two
// parents) summed.
func countOf(fs []Facet) map[string]int {
	m := map[string]int{}
	for _, f := range fs {
		m[f.Value] += f.Count
	}
	return m
}

// statusErr is a site's HTTP error, as sources report one.
type statusErr int

func (e statusErr) Error() string   { return "status " + strconv.Itoa(int(e)) }
func (e statusErr) HTTPStatus() int { return int(e) }

func cheapThings(n int) []events.ListingDiscovered {
	var ads []events.ListingDiscovered
	for i := range n {
		ads = append(ads, thing("t"+strconv.Itoa(i), 5000+float64(i)*50, "red", 2020))
	}
	return ads
}

// A site pushing back on ad pages is given longer pauses, then left alone.
func TestExport(t *testing.T) {
	svc := newTestService(t)
	ctx := context.Background()
	store := newStore()
	seen := time.Date(2026, 12, 20, 10, 30, 0, 0, time.UTC)
	add := func(id string, price float64, colour string, more map[string]any) {
		l := thing(id, price, colour, 2015)
		l.Feed, l.ImageURL = "things/sell", "https://i/"+id+".t.jpg"
		maps.Copy(l.Attrs, more)
		store.ads[id] = &Item{Listing: l, Active: true, Detailed: more != nil, LastSeen: seen}
	}
	for i := range 7 {
		add("10"+strconv.Itoa(i), 5000+float64(i)*1000, map[bool]string{true: "red", false: "blue"}[i%2 == 0], nil)
	}
	add("200", 11000, "red", map[string]any{"text": "Labs, zvanīt 29123456, a@b.lv, VIN WAUZZZ4F8BN012345, AB-1234. Nobraukums 297 746 km",
		"photos": []string{"https://i/1.800.jpg", "https://i/2.800.jpg"}})
	rate := func(id int64) {
		t.Helper()
		items, _ := store.Stored(ctx, "", "things/")
		r, _ := things{}.Rater(nil, items)
		if _, _, err := (&Scanner{Service: svc}).save(ctx, Scan{ID: id, Source: "site", Category: "things"}, items, r); err != nil {
			t.Fatal(err)
		}
	}
	rate(1)

	type item struct {
		ID, Colour, Text string
		Price, Year      float64
		PriceDiff        *float64 `json:"price_diff"`
		Score            int
		Detailed         bool
		Photos           []string
		LastSeen         time.Time `json:"last_seen"`
		Overall          any
	}
	export := func(q ExportQuery) (Export, []item) {
		t.Helper()
		if q.Limit == 0 {
			q.Limit = DefaultExportLimit
		}
		e, err := svc.Export(ctx, "site", "things", q)
		if err != nil {
			t.Fatal(err)
		}
		var items []item
		for _, raw := range e.Items {
			var x item
			if err := json.Unmarshal(raw, &x); err != nil {
				t.Fatal(err)
			}
			items = append(items, x)
		}
		return e, items
	}

	if _, err := svc.pool.Exec(ctx, `UPDATE gems SET url = 'https://x/reused' WHERE external_id IN ('100', '200')`); err != nil {
		t.Fatal(err)
	}
	at, err := svc.At(ctx, "site", "things", []string{"https://x/reused", "https://x/none"})
	if ad := at["https://x/reused"]; err != nil || len(at) != 1 || ad.ExternalID != "200" || ad.Attrs["colour"] != "red" || len(ad.Components) == 0 ||
		!strings.HasPrefix(ad.Text, "Labs, zvanīt […]") || strings.Contains(ad.Text, "WAUZZZ") || strings.Contains(ad.Text, "29123456") {
		t.Errorf("at an address two ads had: %+v, %v; want the newer one, without contact details", at, err)
	}

	e, items := export(ExportQuery{})
	if e.Total != 8 || len(items) != 8 || e.NextCursor != nil {
		t.Fatalf("all: %d of %d, next %v", len(items), e.Total, e.NextCursor)
	}
	x := items[0] // the newest: by ID
	if x.ID != "200" || x.Colour != "red" || x.Year != 2015 || x.Price != 11000 || x.PriceDiff == nil || *x.PriceDiff != 0.1 || !x.Detailed ||
		x.Score != 45 || len(x.Photos) != 2 || !x.LastSeen.Equal(seen) || x.Text != "" || x.Overall != nil {
		t.Errorf("item = %+v", x)
	}
	if ps := items[1].Photos; len(ps) != 1 || ps[0] != "https://i/106.t.jpg" {
		t.Errorf("photos before the ad page is read = %v, want the list's", ps)
	}

	// With the text, without contact details.
	_, items = export(ExportQuery{WithText: true})
	for _, secret := range []string{"29123456", "a@b.lv", "WAUZZZ", "1234"} {
		if strings.Contains(items[0].Text, secret) {
			t.Errorf("text %q gives %q away", items[0].Text, secret)
		}
	}
	if !strings.Contains(items[0].Text, "Nobraukums 297 746 km") {
		t.Errorf("text = %q", items[0].Text)
	}

	// The list's filters.
	e, items = export(ExportQuery{Query: Query{Choices: map[string][]string{"colour": {"red"}}, MaxPrice: 9000}, Limit: 2})
	if e.Total != 3 || len(items) != 2 || items[0].ID != "104" || items[1].ID != "102" || e.NextCursor == nil {
		t.Errorf("red up to 9000: %+v, %d in all", items, e.Total)
	}

	// With and without what a list says, and with a field known: the export,
	// the list and its counts agree. An ad that says nothing of marks passes
	// only without.
	for id, marks := range map[string][]string{"501": {"dent", "scratch"}, "502": {"scratch"}, "503": {}} {
		add(id, 5000, "white", map[string]any{"marks": marks})
	}
	add("504", 5000, "white", nil)
	delete(store.ads["504"].Listing.Attrs, "year")
	rate(1)
	for _, tc := range []struct {
		without, known, having []string
		want                   string
		scratches              int // of those, as the filter offers it
	}{
		{nil, nil, nil, "504 503 502 501", 2},
		{[]string{"dent"}, nil, nil, "504 503 502", 1},
		{[]string{"dent", "scratch"}, nil, nil, "504 503", 0},
		{[]string{"dent"}, []string{"year"}, nil, "503 502", 1},
		{nil, nil, []string{"scratch"}, "502 501", 2},
		{nil, nil, []string{"scratch", "dent"}, "501", 1},
		{[]string{"dent"}, nil, []string{"scratch"}, "502", 1},
	} {
		q := Query{Choices: map[string][]string{"colour": {"white"}}, Known: tc.known,
			Without: map[string][]string{"marks": tc.without}, Having: map[string][]string{"marks": tc.having}}
		e, items := export(ExportQuery{Query: q})
		var got []string
		for _, x := range items {
			got = append(got, x.ID)
		}
		page, err := svc.List(ctx, "site", "things", q)
		if err != nil {
			t.Fatal(err)
		}
		n := len(got)
		if strings.Join(got, " ") != tc.want || e.Total != n || page.Total != n || len(page.Items) != n || page.Buys[0].Count != n ||
			!slices.Contains(page.Facets["colour"], Facet{Value: "white", Count: n}) {
			t.Errorf("without %v, known %v: %v (total %d); the list %d of %d, verdicts %v, colours %v, want %s", tc.without, tc.known, got, e.Total,
				len(page.Items), page.Total, page.Buys, page.Facets["colour"], tc.want)
		}
		scratches := 0
		for _, f := range page.Facets["marks"] {
			if f.Value == "scratch" {
				scratches = f.Count
			}
		}
		if scratches != tc.scratches {
			t.Errorf("without %v, having %v: marks %v, want %d scratches", tc.without, tc.having, page.Facets["marks"], tc.scratches)
		}
	}
	for _, id := range []string{"501", "502", "503", "504"} {
		delete(store.ads, id)
	}
	rate(1)

	// Part by part: each once, though the gems are rated again (and one is
	// new, one gone) in between.
	var ids []string
	cursor := ""
	for n := 0; ; n++ {
		e, items = export(ExportQuery{Limit: 3, Cursor: cursor})
		for _, x := range items {
			ids = append(ids, x.ID)
		}
		if e.NextCursor == nil {
			break
		}
		if cursor = *e.NextCursor; n == 0 {
			add("300", 1000, "red", nil)
			delete(store.ads, "101")
			rate(2)
		}
	}
	if want := []string{"200", "106", "105", "104", "103", "102", "100"}; !slices.Equal(ids, want) {
		t.Errorf("in parts: %v, want %v", ids, want)
	}

	// A response is capped: the rest is left to the next one.
	for i := range 5 {
		add("40"+strconv.Itoa(i), 5000, "green", map[string]any{"text": strings.Repeat("ļoti labs ", 60000)})
	}
	rate(3)
	green := ExportQuery{Query: Query{Choices: map[string][]string{"colour": {"green"}}}, WithText: true}
	e, items = export(green)
	if len(items) != 3 || e.NextCursor == nil || *e.NextCursor != "402" {
		t.Errorf("capped: %d of 5, next %v", len(items), e.NextCursor)
	} else {
		green.Cursor = *e.NextCursor
		if _, items = export(green); len(items) != 2 || items[0].ID != "401" {
			t.Errorf("after the cap: %d", len(items))
		}
	}

	for name, q := range map[string]ExportQuery{
		"no limit": {}, "too many": {Limit: MaxExportLimit + 1}, "cursor": {Limit: 1, Cursor: "\x00"},
		"filter":  {Limit: 1, Query: Query{Choices: map[string][]string{"weight": {"x"}}}},
		"without": {Limit: 1, Query: Query{Without: map[string][]string{"marks": {"rust"}}}},
		"having":  {Limit: 1, Query: Query{Having: map[string][]string{"marks": {"rust"}}}},
		"choice":  {Limit: 1, Query: Query{Having: map[string][]string{"colour": {"red"}}}},
		"known":   {Limit: 1, Query: Query{Known: []string{"colour"}}},
	} {
		if _, err := svc.Export(ctx, "site", "things", q); !errors.Is(err, ErrBadQuery) {
			t.Errorf("%s: err = %v, want ErrBadQuery", name, err)
		}
	}
	if _, err := svc.Export(ctx, "site", "flats", ExportQuery{Limit: 1}); !errors.Is(err, ErrBadQuery) {
		t.Errorf("unknown category: %v", err)
	}
}

func TestScanBacksOff(t *testing.T) {
	svc := newTestService(t)
	site := &fakeSite{pages: [][]events.ListingDiscovered{cheapThings(8)}, enrichErr: statusErr(429)}
	pace := &pacing{}
	scan := runScan(t, svc, newScanner(svc, site, newStore(), pace, 10))
	if scan.Status != "done" || !strings.Contains(scan.Note, "pushed back") || !strings.Contains(scan.Note, "read 0 of 8") {
		t.Errorf("scan = %+v, want done, noting the push back", scan)
	}
	if len(site.reads) != maxPushbacks {
		t.Errorf("%d ad pages tried, want %d", len(site.reads), maxPushbacks)
	}
	var backoffs []time.Duration
	for _, d := range pace.pauses {
		if d >= time.Minute {
			backoffs = append(backoffs, d)
		}
	}
	if !slices.Equal(backoffs, []time.Duration{time.Minute, 2 * time.Minute}) {
		t.Errorf("backoffs = %v, want 1m, 2m before giving up", backoffs)
	}
	if scan.Rated != 8 {
		t.Errorf("rated %d, want all 8 from their list page", scan.Rated)
	}
}

// A recalculation rates what is stored without reading a list page, and
// reads the ad pages of the potential buys not read yet.
func TestRecalculate(t *testing.T) {
	svc := newTestService(t)
	ctx := context.Background()
	store := newStore()
	for _, l := range append(cheapThings(5), thing("dear", 30000, "red", 2020)) {
		l.Feed = "things/sell"
		store.ads[l.ExternalID] = &Item{Listing: l, Active: true}
	}
	store.ads["t0"].Detailed = true // read by an earlier scan
	site := &fakeSite{}
	scanner := newScanner(svc, site, store, &pacing{}, 10)

	if _, err := svc.RequestScan(ctx, "site", "things", "sometimes"); !errors.Is(err, ErrBadQuery) {
		t.Errorf("unknown mode: err = %v, want ErrBadQuery", err)
	}
	if _, err := svc.RequestScan(ctx, "site", "things", Rate); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RequestScan(ctx, "site", "things", Full); !errors.Is(err, ErrBusy) {
		t.Errorf("a full scan while a recalculation waits: err = %v, want ErrBusy", err)
	}
	r, err := svc.q.ClaimScan(ctx, []string{"site"})
	if err != nil {
		t.Fatal(err)
	}
	scanner.run(ctx, scanOf(r))
	scan, _, err := svc.LatestScan(ctx, "site", "things")
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(site.reads)
	if scan.Mode != Rate || scan.Status != "done" || scan.Rated != 6 || scan.Gone != 0 || scan.Pages != 0 {
		t.Errorf("scan = %+v, want a done recalculation of the 6 stored", scan)
	}
	if site.fetches != 0 || !slices.Equal(site.reads, []string{"t1", "t2", "t3", "t4"}) {
		t.Errorf("read %d list pages and ad pages %v; want none and the 4 cheap ones not read yet", site.fetches, site.reads)
	}
	if !store.ads["dear"].Active {
		t.Error("a recalculation marked a listing sold")
	}
}

// An ad whose page says it was removed is marked sold and leaves the list.
func TestScanDropsRemoved(t *testing.T) {
	svc := newTestService(t)
	site := &fakeSite{pages: [][]events.ListingDiscovered{cheapThings(6)}, removed: map[string]bool{"t2": true}}
	store := newStore()
	scan := runScan(t, svc, newScanner(svc, site, store, &pacing{}, 10))
	if scan.Status != "done" || scan.Gone != 1 || scan.Rated != 5 || store.ads["t2"].Active {
		t.Errorf("scan = %+v, t2 active %v; want 1 gone, 5 rated", scan, store.ads["t2"].Active)
	}
	page, err := svc.List(context.Background(), "site", "things", Query{})
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range page.Items {
		if g.ExternalID == "t2" {
			t.Error("the removed ad is still listed")
		}
	}
}

// A scan that cannot have seen the whole feed marks nothing sold.
func TestScanIncomplete(t *testing.T) {
	svc := newTestService(t)
	storeWith := func(n int) *fakeStore {
		s := newStore()
		for i := range n {
			l := thing("old"+string(rune('a'+i)), 10000, "red", 2020)
			l.Feed = "things/sell"
			s.ads[l.ExternalID] = &Item{Listing: l, Active: true}
		}
		return s
	}
	active := func(s *fakeStore) (n int) {
		for _, c := range s.ads {
			if c.Active {
				n++
			}
		}
		return n
	}

	// An empty first page is a block or a redesign, never the end.
	store := storeWith(3)
	scan := runScan(t, svc, newScanner(svc, &fakeSite{pages: [][]events.ListingDiscovered{{}}}, store, &pacing{}, 10))
	if scan.Status != "failed" || !strings.Contains(scan.Error, "first page") || active(store) != 3 {
		t.Errorf("empty first page: %+v, %d active; want failed, nothing sold", scan, active(store))
	}

	// Capped before the end: rated, but sold ones untouched, and said so.
	store = storeWith(3)
	site := &fakeSite{pages: [][]events.ListingDiscovered{{thing("a", 9000, "red", 2020)}, {thing("b", 9100, "red", 2020)}}}
	scan = runScan(t, svc, newScanner(svc, site, store, &pacing{}, 1))
	if scan.Status != "done" || scan.Complete || !strings.Contains(scan.Note, "stopped after 1 pages") || active(store) != 4 {
		t.Errorf("capped: %+v, %d active; want done, incomplete, nothing sold", scan, active(store))
	}

	// An empty page mid-feed ends the crawl early: most stored ones look
	// gone, which is implausible, so none is marked.
	store = storeWith(5)
	site = &fakeSite{pages: [][]events.ListingDiscovered{{thing("a", 9000, "red", 2020)}, {}}}
	scan = runScan(t, svc, newScanner(svc, site, store, &pacing{}, 10))
	if scan.Complete || !strings.Contains(scan.Note, "too many") || scan.Gone != 0 || active(store) != 6 {
		t.Errorf("empty mid-feed: %+v, %d active; want nothing sold", scan, active(store))
	}

	// Far fewer listed than the scan before saw: the crawl broke off.
	store = storeWith(0)
	runScan(t, svc, newScanner(svc, &fakeSite{pages: [][]events.ListingDiscovered{cheapThings(10)}}, store, &pacing{}, 10))
	site = &fakeSite{pages: [][]events.ListingDiscovered{cheapThings(7)}}
	store.scanned = map[string]bool{}
	for range 2 { // the second is not measured by the first
		scan = runScan(t, svc, newScanner(svc, site, store, &pacing{}, 10))
		if scan.Status != "done" || scan.Complete || !strings.Contains(scan.Note, "far fewer") || active(store) != 10 {
			t.Errorf("far fewer: %+v, %d active; want nothing sold", scan, active(store))
		}
		store.scanned = map[string]bool{}
	}
	// Two weeks on, that is what there is.
	if _, err := svc.pool.Exec(context.Background(), `UPDATE gem_scans SET started_at = started_at - interval '15 days'`); err != nil {
		t.Fatal(err)
	}
	scan = runScan(t, svc, newScanner(svc, site, store, &pacing{}, 10))
	if !scan.Complete || scan.Gone != 3 {
		t.Errorf("two weeks on: %+v, want complete with 3 sold", scan)
	}

	// A single empty page is the site's hiccup: the crawl goes on.
	store = storeWith(0)
	site = &fakeSite{pages: [][]events.ListingDiscovered{cheapThings(5), {}, {thing("late", 9000, "red", 2020)}}}
	scan = runScan(t, svc, newScanner(svc, site, store, &pacing{}, 10))
	if !scan.Complete || scan.Ads != 6 {
		t.Errorf("hiccup: %+v, want complete with 6 ads", scan)
	}

	// A page that fails is read again after a pause; three times is enough.
	site = &fakeSite{pages: [][]events.ListingDiscovered{cheapThings(6)}, feedErrs: []error{errors.New("timeout"), statusErr(503)}}
	pace := &pacing{}
	scan = runScan(t, svc, newScanner(svc, site, newStore(), pace, 10))
	if !scan.Complete || scan.Ads != 6 || len(pace.pauses) < 2 || pace.pauses[0] != time.Minute || pace.pauses[1] != 2*time.Minute {
		t.Errorf("two failures: %+v, paused %v; want complete", scan, pace.pauses)
	}
	site = &fakeSite{pages: [][]events.ListingDiscovered{cheapThings(6)}, feedErrs: []error{nil, statusErr(403), statusErr(403), statusErr(403)}}
	scan = runScan(t, svc, newScanner(svc, site, newStore(), &pacing{}, 10))
	if scan.Status != "failed" || site.fetches != 4 {
		t.Errorf("failing for good: %+v after %d reads, want failed after 4", scan, site.fetches)
	}

	// A plausible share gone is marked, and the scan is complete.
	store = storeWith(1)
	site = &fakeSite{pages: [][]events.ListingDiscovered{cheapThings(6)}}
	scan = runScan(t, svc, newScanner(svc, site, store, &pacing{}, 10))
	if !scan.Complete || scan.Note != "" || scan.Gone != 1 {
		t.Errorf("normal: %+v, want complete with 1 sold", scan)
	}
}

// A scraper starting up marks the scans it left running as interrupted, so
// a new one can be requested at once.
func TestRunInterruptsLeftovers(t *testing.T) {
	svc := newTestService(t)
	ctx := context.Background()
	if _, err := svc.RequestScan(ctx, "site", "things", Full); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.q.ClaimScan(ctx, []string{"site"}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RequestScan(ctx, "site", "things", Full); !errors.Is(err, ErrBusy) {
		t.Fatalf("while running: err = %v, want ErrBusy", err)
	}
	short, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	newScanner(svc, &fakeSite{pages: [][]events.ListingDiscovered{{}}}, newStore(), &pacing{}, 10).Run(short)
	scan, _, err := svc.LatestScan(ctx, "site", "things")
	if err != nil || scan.Status != "failed" || !strings.Contains(scan.Error, "interrupted") {
		t.Errorf("left running: %+v (err %v), want failed as interrupted", scan, err)
	}
	if _, err := svc.RequestScan(ctx, "site", "things", Full); err != nil {
		t.Errorf("request after the restart: %v", err)
	}
}

// A category scanned once is recalculated RerateEvery after its last scan
// finished, and not before; one never scanned is left to the admins.
func TestScheduleRerates(t *testing.T) {
	svc := newTestService(t)
	ctx := context.Background()
	site := &fakeSite{pages: [][]events.ListingDiscovered{{thing("a", 9000, "red", 2020)}}}
	scanner := newScanner(svc, site, newStore(), &pacing{}, 10)
	scanner.RerateEvery = time.Hour
	now := time.Now()
	scanner.Now = func() time.Time { return now }
	latest := func() Scan {
		t.Helper()
		scan, _, err := svc.LatestScan(ctx, "site", "things")
		if err != nil {
			t.Fatal(err)
		}
		return scan
	}

	scanner.schedule(ctx, []string{"site"})
	if _, ok, _ := svc.LatestScan(ctx, "site", "things"); ok {
		t.Fatal("recalculation queued for a category never scanned")
	}

	first := runScan(t, svc, scanner)
	scanner.schedule(ctx, []string{"site"})
	if got := latest(); got.ID != first.ID {
		t.Fatalf("queued %+v right after a scan", got)
	}

	now = first.FinishedAt.Add(time.Hour + time.Minute)
	scanner.schedule(ctx, []string{"site"})
	scanner.schedule(ctx, []string{"site"}) // once is enough
	got := latest()
	if got.ID == first.ID || got.Mode != Rate || got.Status != "requested" {
		t.Fatalf("an hour later: latest %+v, want a requested recalculation", got)
	}
}

// A scraper that starts recalculates what was scanned before, unless the last
// scan did not end well.
func TestRerateOnStart(t *testing.T) {
	svc := newTestService(t)
	ctx := context.Background()
	site := &fakeSite{pages: [][]events.ListingDiscovered{{thing("a", 9000, "red", 2020)}}}
	scanner := newScanner(svc, site, newStore(), &pacing{}, 10)
	names := []string{"site"}
	queued := func() bool {
		t.Helper()
		scanner.rerateOnStart(ctx, names)
		r, err := svc.q.ClaimScan(ctx, names)
		if err != nil {
			return false
		}
		if Mode(r.Mode) != Rate {
			t.Errorf("queued a %q scan", r.Mode)
		}
		return true
	}

	scanner.RerateEvery = time.Hour
	if queued() {
		t.Error("queued for a category never scanned")
	}
	runScan(t, svc, scanner)
	scanner.RerateEvery = 0
	if queued() {
		t.Error("queued with recalculations off")
	}
	scanner.RerateEvery = time.Hour
	if !queued() {
		t.Error("not queued at the start")
	}
	// The scraper died during that one, and starts again.
	if _, err := svc.q.InterruptScans(ctx, names); err != nil {
		t.Fatal(err)
	}
	if queued() {
		t.Error("queued after a scan that was cut short")
	}
}

// A full scan runs FullEvery after the last one that got through began, in
// place of a recalculation; one that failed is tried again, not at once.
func TestScheduleFull(t *testing.T) {
	svc := newTestService(t)
	ctx := context.Background()
	site := &fakeSite{pages: [][]events.ListingDiscovered{{thing("a", 9000, "red", 2020)}}}
	scanner := newScanner(svc, site, newStore(), &pacing{}, 10)
	scanner.RerateEvery, scanner.FullEvery = time.Hour, 24*time.Hour
	now := time.Now()
	scanner.Now = func() time.Time { return now }
	// next schedules, and runs what that queued.
	next := func() Mode {
		t.Helper()
		scanner.schedule(ctx, []string{"site"})
		r, err := svc.q.ClaimScan(ctx, []string{"site"})
		if err != nil {
			return ""
		}
		scanner.run(ctx, scanOf(r))
		return Mode(r.Mode)
	}

	if m := next(); m != "" {
		t.Fatalf("never scanned: queued %q", m)
	}
	runScan(t, svc, scanner)
	// Scans are recorded at the database's time, so age them instead.
	age := func(d time.Duration) {
		t.Helper()
		if _, err := svc.pool.Exec(ctx, `UPDATE gem_scans SET started_at = started_at - $1::interval, finished_at = finished_at - $1::interval`, d.String()); err != nil {
			t.Fatal(err)
		}
	}
	if m := next(); m != "" {
		t.Errorf("right after: queued %q", m)
	}
	age(2 * time.Hour)
	if m := next(); m != Rate {
		t.Errorf("2 hours later: %q, want a recalculation", m)
	}
	age(22*time.Hour + time.Minute)
	site.feedErrs = []error{statusErr(403), statusErr(403), statusErr(403)}
	if m := next(); m != Full {
		t.Fatalf("a day later: %q, want a full scan", m)
	}
	if last, _, _ := svc.LatestScan(ctx, "site", "things"); last.Status != "failed" {
		t.Fatalf("scan = %+v, want failed", last)
	}
	age(2 * time.Hour)
	if m := next(); m != Rate {
		t.Errorf("2 hours after it failed: %q, want a recalculation meanwhile", m)
	}
	age(2 * time.Hour)
	if m := next(); m != Full {
		t.Errorf("4 hours after it failed: %q, want it tried again", m)
	}
	if m := next(); m != "" {
		t.Errorf("after it got through: queued %q", m)
	}
	// Either alone.
	age(25 * time.Hour)
	scanner.RerateEvery, scanner.FullEvery = time.Hour, 0
	if m := next(); m != Rate {
		t.Errorf("full scans off: %q, want a recalculation", m)
	}
	scanner.RerateEvery, scanner.FullEvery = 0, 24*time.Hour
	if m := next(); m != Full {
		t.Errorf("recalculations off: %q, want a full scan", m)
	}
}
