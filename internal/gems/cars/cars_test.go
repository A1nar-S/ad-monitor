package cars

import (
	"cmp"
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/A1nar-S/advertisiment-monitoring/internal/deals"
	"github.com/A1nar-S/advertisiment-monitoring/internal/events"
	"github.com/A1nar-S/advertisiment-monitoring/internal/gems"
)

// site is a car source already writing internal/deals' words.
type site struct{}

func (site) Name() string { return "ss.com" }
func (site) FetchFeed(context.Context, string, int) ([]events.ListingDiscovered, error) {
	return nil, nil
}
func (site) PlanFeeds(w []string, _ int) []string            { return w }
func (site) InScope([]string, events.ListingDiscovered) bool { return true }
func (site) CarTerm(key, v string) string                    { return map[bool]string{true: v}[deals.Knows(key, v)] }
func (site) RateableCar(l events.ListingDiscovered) bool {
	return strings.HasSuffix(l.Feed, "/sell") && strings.HasPrefix(l.Location, "cars/")
}

// parts is a source that lists no whole cars.
type parts struct{}

func (parts) Name() string { return "rrr.lt" }
func (parts) FetchFeed(context.Context, string, int) ([]events.ListingDiscovered, error) {
	return nil, nil
}
func (parts) PlanFeeds(w []string, _ int) []string            { return w }
func (parts) InScope([]string, events.ListingDiscovered) bool { return true }

func bmw(id string, price float64) gems.Item {
	return gems.Item{Active: true, Listing: events.ListingDiscovered{
		Source: "ss.com", ExternalID: id, Title: "BMW 520d", Feed: "cars/sell", Location: "cars/bmw/520",
		Price: "€", PriceValue: &price,
		Attrs: map[string]any{"make": "BMW", "model": "520", "year": 2016.0, "engine_l": 2.0, "fuel": "diesel", "mileage_km": 180000.0},
	}}
}

// detailed is what its ad page adds to a car.
func detailed(it gems.Item) gems.Item {
	l := it.Listing
	l.Attrs = map[string]any{"body": "wagon", "region": "Rīga", "gearbox": "automatic", "inspection": "valid",
		"inspection_until": "2030-05", "equipment": []any{"climate control", "adaptive cruise control", "reversing camera",
			"xenon lights", "keyless entry", "front parking sensors", "360° cameras", "sunroof", "lane assist", "sport package"}}
	for k, v := range it.Listing.Attrs {
		l.Attrs[k] = v
	}
	it.Listing, it.Detailed = l, true
	return it
}

// rateAll rates every item r can, best first.
func rateAll(r gems.Rater, items []gems.Item) []gems.Rated {
	var out []gems.Rated
	for i := range items {
		if x, ok := r.Rate(i); ok {
			out = append(out, x)
		}
	}
	slices.SortStableFunc(out, func(a, b gems.Rated) int {
		return cmp.Or(cmp.Compare(b.Score, a.Score), cmp.Compare(items[a.Item].Listing.ExternalID, items[b.Item].Listing.ExternalID))
	})
	return out
}

func ids(items []gems.Item, rs []gems.Rated) []string {
	var out []string
	for _, x := range rs {
		out = append(out, items[x.Item].Listing.ExternalID)
	}
	return out
}

func TestRater(t *testing.T) {
	lada := gems.Item{Active: true, Listing: events.ListingDiscovered{Source: "ss.com", ExternalID: "lada", Feed: "cars/sell",
		Location: "cars/lada/niva", PriceValue: new(float64), Attrs: map[string]any{"make": "Lada", "model": "Niva", "year": 2010.0}}}
	*lada.Listing.PriceValue = 2000
	sold := bmw("sold", 9900)
	sold.Active = false
	wanted := bmw("wanted", 9000)
	wanted.Listing.Feed = "cars/buy"
	items := []gems.Item{
		bmw("cheap", 7000), // 30% below its peers: a steal
		bmw("p1", 10000), bmw("p2", 10200), bmw("p3", 9800), bmw("p4", 10000), bmw("p5", 10100),
		bmw("dear", 12800), lada, sold, wanted,
	}
	r, ok := Category{}.Rater(site{}, items)
	if !ok {
		t.Fatal("a car source cannot be rated")
	}
	if _, ok := (Category{}).Rater(parts{}, items); ok {
		t.Error("a source without whole cars can be rated")
	}

	rs := rateAll(r, items)
	got := ids(items, rs)
	// Not the Niva (nothing to compare with), the sold one, nor a wanted ad;
	// the sold one still counts as a peer.
	if len(rs) != 7 || got[0] != "cheap" || slices.Contains(got, "lada") || slices.Contains(got, "sold") || slices.Contains(got, "wanted") {
		t.Fatalf("rated %v, want the 7 BMWs for sale, cheap first", got)
	}
	var candidates []string
	for _, x := range rs {
		if x.Candidate {
			candidates = append(candidates, items[x.Item].Listing.ExternalID)
		}
	}
	if len(candidates) != 6 || slices.Contains(candidates, "dear") {
		t.Errorf("candidates = %v, want the 6 fairly priced, not the overpriced one", candidates)
	}
	best := rs[0]
	if best.Heading != "BMW 520" || best.Buy != "good" || best.Display <= 50 || best.PriceDiff == nil || *best.PriceDiff > -0.25 {
		t.Errorf("best = %+v", best)
	}
	a := best.Attrs
	if a["make"] != "BMW" || a["model"] != "520" || a["year"] != 2016.0 || a["mileage_km"] != 180000.0 || a["fuel"] != "diesel" {
		t.Errorf("list-page attrs = %v", a)
	}
	if _, ok := a["body"]; ok {
		t.Errorf("a body before the ad page was read: %v", a)
	}

	// Its ad page read: the details are there and it is rated again.
	items[0] = detailed(items[0])
	r.Update(0, items[0])
	rs = rateAll(r, items)
	best = rs[0]
	a = best.Attrs
	if items[best.Item].Listing.ExternalID != "cheap" || a["body"] != "wagon" || a["region"] != "Rīga" ||
		a["gearbox"] != "automatic" || a["inspection"] != "valid" {
		t.Errorf("after its ad page: %v", a)
	}
	var keys []string
	for _, c := range best.Components {
		keys = append(keys, c.Key)
	}
	if !slices.Contains(keys, "inspection") || !slices.Contains(keys, "gearbox") || !slices.Contains(keys, "equipment") {
		t.Errorf("components %v lack what the ad page added", keys)
	}
	var names []string
	for _, f := range best.Fields {
		names = append(names, f.Name)
	}
	if !slices.Contains(names, "Equipment verdict") || !slices.Contains(names, "Inspection verdict") {
		t.Errorf("verdicts %v lack the ad page's", names)
	}

	// The verdicts in parts too, one per component.
	if len(best.Lines) != len(best.Components) || best.Lines[0].Key != "price" || best.Lines[0].Tone != "great" || best.Lines[0].Label != "Steal" {
		t.Errorf("lines = %+v", best.Lines)
	}

	// In Latvian too: every line, and every reason the English has.
	lv, ok := best.Translations["lv"]
	if !ok || !strings.HasPrefix(lv.Overall, "Potenciāli labs piedāvājums") || len(lv.Fields) != len(best.Fields) || len(lv.Lines) != len(best.Lines) {
		t.Errorf("Latvian = %+v", lv)
	}
	for _, c := range best.Components {
		if c.Why != "" && (lv.Why[c.Key] == "" || lv.Why[c.Key] == c.Why) {
			t.Errorf("%s reason %q has no Latvian (%q)", c.Key, c.Why, lv.Why[c.Key])
		}
	}

	// Removed: no longer rated.
	items[0].Active = false
	r.Update(0, items[0])
	if got := ids(items, rateAll(r, items)); slices.Contains(got, "cheap") {
		t.Errorf("a removed car is still rated: %v", got)
	}
}

// What the description says is in the attrs, read again each time the car is
// rated.
func TestAttrsFromText(t *testing.T) {
	attrs := func(text string) map[string]any {
		it := detailed(bmw("a", 7000))
		it.Listing.Attrs[deals.TextAttr] = text
		_, a := Category{}.Brief(site{}, it.Listing)
		return a
	}
	a := attrs("Pārdodu savu auto, xDrive. Nobraukums 230 000 km. Rūsa uz arkām, bez TA. Ķēde mainīta, viens īpašnieks.")
	for k, want := range map[string]any{
		"seller": "private", "drive": "awd", "mileage_km": 180000.0, "mileage_in_text": 230000.0, "mileage_conflict": true, "mileage_from_text": nil,
		"flags": []string{"rust", "no_inspection"}, "pluses": []string{"chain_done", "one_owner"},
	} {
		if !reflect.DeepEqual(a[k], want) {
			t.Errorf("%s = %v, want %v", k, a[k], want)
		}
	}
	// Read, and none mentioned.
	if a = attrs("Labs auto."); !reflect.DeepEqual(a["flags"], []string{}) || !reflect.DeepEqual(a["pluses"], []string{}) {
		t.Errorf("flags %v, pluses %v, want none", a["flags"], a["pluses"])
	}
	// Nothing said is unknown, never "no".
	a = attrs("")
	if a["seller"] != "unknown" || a["drive"] != "unknown" {
		t.Errorf("seller %v, drive %v, want unknown", a["seller"], a["drive"])
	}
	for _, k := range []string{"flags", "pluses", "mileage_in_text", "mileage_from_text"} {
		if v, ok := a[k]; ok {
			t.Errorf("%s = %v without a text", k, v)
		}
	}
}

// facts are attrs that are shown with a car, but are no filter.
var facts = []string{"mileage_from_text", "mileage_in_text", "mileage_conflict", "inspection_until", "generation"}

// Every other attr a rated car carries is one of the Spec's fields, so it can
// be filtered on and shown.
func TestAttrsMatchSpec(t *testing.T) {
	spec := Category{}.Spec()
	items := []gems.Item{detailed(bmw("a", 7000))}
	for _, id := range []string{"b", "c", "d", "e", "f"} {
		items = append(items, bmw(id, 10000))
	}
	r, _ := Category{}.Rater(site{}, items)
	for _, x := range rateAll(r, items) {
		for k := range x.Attrs {
			if !slices.Contains(facts, k) && !slices.ContainsFunc(spec.Fields, func(f gems.Field) bool { return f.Key == k }) {
				t.Errorf("attr %q is not in the spec", k)
			}
		}
	}
	for _, s := range spec.Sorts {
		if !slices.ContainsFunc(spec.Fields, func(f gems.Field) bool { return f.Key == s.Key && f.Kind == gems.Range }) {
			t.Errorf("sort %q is not by a numeric field", s.ID)
		}
	}
}

func TestBelongs(t *testing.T) {
	c := Category{}
	if !c.Belongs(site{}, events.ListingDiscovered{Feed: "cars/sell", Location: "cars/bmw/520"}) {
		t.Error("a car for sale does not belong")
	}
	if c.Belongs(site{}, events.ListingDiscovered{Feed: "cars/buy", Location: "cars/bmw/520"}) {
		t.Error("a wanted ad belongs")
	}
	if c.Belongs(parts{}, events.ListingDiscovered{Feed: "cars/sell", Location: "cars/bmw/520"}) {
		t.Error("a part belongs")
	}
}

// An ad this went wrong for: a 2011 A6 2.7 TDI quattro is a C6, but was
// priced against C7s, had their equipment expected of it, and might have had
// any of three gearboxes. Its field and its text give two mileages.
func TestAudiA6(t *testing.T) {
	audi := func(id string, year, litres, km, price float64) gems.Item {
		return gems.Item{Active: true, Listing: events.ListingDiscovered{
			Source: "ss.com", ExternalID: id, Title: "Audi A6", Feed: "cars/sell", Location: "cars/audi/a6", Price: "€", PriceValue: &price,
			Attrs: map[string]any{"make": "Audi", "model": "A6", "year": year, "engine_l": litres, "fuel": "diesel", "mileage_km": km},
		}}
	}
	it := audi("it", 2011, 2.7, 337000, 5500)
	for k, v := range map[string]any{
		"registered": "2011-07", "gearbox": "automatic", "gears": 6.0, "body": "wagon", "equipment": []any{"4x4", "climate control", "xenon lights"},
		deals.TextAttr: "Audi A6 Avant 2.7 TDI quattro, automāts. Nobraukums 370 000 km.",
	} {
		it.Listing.Attrs[k] = v
	}
	it.Detailed = true
	items := []gems.Item{it}
	for i := range 6 {
		id := string(rune('a' + i))
		items = append(items, audi("c6"+id, 2010, 2.7, 300000, 5600), audi("c7"+id, 2012, 3.0, 300000, 12000), audi("c7late"+id, 2013, 2.0, 300000, 11000))
	}
	r, _ := Category{}.Rater(site{}, items)
	x, ok := r.Rate(0)
	if !ok {
		t.Fatal("not rated")
	}
	if a := x.Attrs; a["generation"] != "C6" || a["drive"] != "awd" || a["mileage_km"] != 337000.0 || a["mileage_conflict"] != true || a["mileage_in_text"] != 370000.0 {
		t.Errorf("attrs = %v", a)
	}
	lines := map[string]gems.Line{}
	for _, l := range x.Lines {
		lines[l.Key] = l
	}
	if l := lines["gearbox"]; l.Subject != "Tiptronic" || l.Tone != "good" && l.Tone != "great" || len(l.Versions) != 0 {
		t.Errorf("gearbox = %+v, want the Tiptronic", l)
	}
	if l := lines["mileage"]; l.Label != "Mileage unclear" || !strings.Contains(l.Text, "337") || !strings.Contains(l.Text, "370") {
		t.Errorf("mileage = %+v, want both", l)
	}
	// Against the C6s only: 5 600 €, not the C7s' 11 500 €.
	if x.PriceDiff == nil || *x.PriceDiff < -0.05 || *x.PriceDiff > 0 {
		t.Errorf("price diff = %v, want 5 500 against 5 600", x.PriceDiff)
	}
	for _, l := range slices.Concat(x.Lines, x.Translations["lv"].Lines) {
		if strings.Contains(l.Subject+l.Text+l.Label, "C7") || l.Key == "price" && strings.Contains(l.Text, "2012") {
			t.Errorf("%s speaks of C7s: %+v", l.Key, l)
		}
	}
	if l := lines["equipment"]; !strings.Contains(l.Subject+l.Text, "Audi A6 C6") {
		t.Errorf("equipment = %+v, want the C6's", l)
	}
}

// A VIN settles which generation a car is, and so what it is compared with.
func TestIdentify(t *testing.T) {
	audi := func(id string, year, litres, price float64) gems.Item {
		return gems.Item{Active: true, Listing: events.ListingDiscovered{
			Source: "ss.com", ExternalID: id, Feed: "cars/sell", Location: "cars/audi/a6", PriceValue: &price,
			Attrs: map[string]any{"make": "Audi", "model": "A6", "year": year, "engine_l": litres, "fuel": "diesel", "mileage_km": 200000.0},
		}}
	}
	it := audi("it", 2011, 3.0, 9000) // a C6 or a C7
	var peers []gems.Item
	for i := range 6 {
		id := string(rune('a' + i))
		peers = append(peers, audi("c6"+id, 2010, 3.0, 6000), audi("c7"+id, 2012, 3.0, 12000))
	}
	diff := func(l events.ListingDiscovered) (string, float64) {
		x := it
		x.Listing = l
		r, _ := Category{}.Rater(site{}, append([]gems.Item{x}, peers...))
		got, ok := r.Rate(0)
		if !ok || got.PriceDiff == nil {
			t.Fatalf("not rated: %+v", got)
		}
		gen, _ := got.Attrs["generation"].(string)
		return gen, *got.PriceDiff
	}
	for _, tt := range []struct {
		number, kind, gen string // gen: what it is rated as
		dear              bool
		conflicts         []string
	}{
		{"WAUZZZ4FZBN000001", "vin", "C6", true, nil},
		{"WAUZZZ4GZBN000001", "vin", "C7", false, nil},
		{"WAUZZZ8KZBN000001", "vin", "", false, []string{"model"}}, // an A4's
		{"AB-1234", "plate", "", false, nil},
		{"WAUZZZ4F", "plate", "", false, nil},
		{"WAUZZZ4FZBN00001", "", "", false, nil},
	} {
		id, l := Category{}.Identify(site{}, it.Listing, tt.number)
		if id.Kind != tt.kind || (id.Problem == "") != (tt.kind != "") || !slices.Equal(id.Conflicts, tt.conflicts) {
			t.Errorf("%s: %+v, want a %q with conflicts %v", tt.number, id, tt.kind, tt.conflicts)
		}
		gen, d := diff(l)
		if gen != tt.gen || tt.gen != "" && (d > 0.2) != tt.dear {
			t.Errorf("%s: rated as %q, %+.2f from the market; want %q, dear %v", tt.number, gen, d, tt.gen, tt.dear)
		}
		if s := fmt.Sprint(id, l); len(tt.number) == 17 && strings.Contains(s, tt.number) {
			t.Errorf("%s is kept: %s", tt.number, s)
		}
	}
	if _, ok := it.Listing.Attrs[deals.VINGenerationAttr]; ok {
		t.Error("the listing itself changed")
	}
}

func TestTimeOnSale(t *testing.T) {
	now := time.Now()
	seen := func(it gems.Item, first, last float64) gems.Item {
		it.FirstSeen = now.Add(-time.Duration(first * 24 * float64(time.Hour)))
		it.OnSaleSince, it.LastSeen = it.FirstSeen, now.Add(-time.Duration(last*24*float64(time.Hour)))
		return it
	}
	old := seen(bmw("old", 12000), 80, 45)
	old.Active, old.Listing.Fingerprint = false, "x"
	again := seen(bmw("again", 11000), 40.26, 0)
	again.Listing.Fingerprint = "x"
	items := []gems.Item{again, seen(bmw("new", 11000), 0, 0), bmw("unknown", 11000), old}
	for i := range 8 {
		items = append(items, seen(bmw(string(rune('a'+i)), 11000+float64(i)*50), 20, 0))
	}
	r, ok := Category{}.Rater(site{}, items)
	if !ok {
		t.Fatal("no rater")
	}
	rate := func(i int) (gems.Rated, *gems.Line) {
		t.Helper()
		x, ok := r.Rate(i)
		if !ok {
			t.Fatalf("car %d not rated", i)
		}
		for _, l := range x.Lines {
			if l.Key == "on_sale" {
				return x, &l
			}
		}
		return x, nil
	}
	x, line := rate(0)
	if x.Attrs["days_on_sale"] != 80.0 || line == nil || line.Tone != "mixed" {
		t.Errorf("reposted: %v days, line %+v; want 80 and a line", x.Attrs["days_on_sale"], line)
	}
	if past, _ := x.Attrs["price_history"].([]gems.PastPrice); len(past) != 1 || past[0].Price != 12000 {
		t.Errorf("reposted: price history %v", x.Attrs["price_history"])
	}
	fresh, line := rate(1)
	if fresh.Attrs["days_on_sale"] != 0.1 || line != nil || fresh.Attrs["price_history"] != nil {
		t.Errorf("new: %v days, line %+v", fresh.Attrs["days_on_sale"], line)
	}
	if fresh.Score <= x.Score {
		t.Errorf("score %v unsold for long, %v new", x.Score, fresh.Score)
	}
	if y, line := rate(2); y.Attrs["days_on_sale"] != nil || line != nil {
		t.Errorf("not known since when: %v days, line %+v", y.Attrs["days_on_sale"], line)
	}
}
