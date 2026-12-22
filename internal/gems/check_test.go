package gems

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/A1nar-S/advertisiment-monitoring/internal/events"
	"github.com/A1nar-S/advertisiment-monitoring/internal/sources"
)

// checkSite is a site whose ads can be read by their address.
type checkSite struct {
	fakeSite
	page sources.AdPage
	err  error
}

func (*checkSite) AdURL(raw string) (string, string, bool) {
	id, ok := strings.CutPrefix(raw, "https://x/")
	return "https://x/" + id, "things", ok
}
func (s *checkSite) ReadAd(context.Context, string) (sources.AdPage, error) { return s.page, s.err }

// checkStore holds the stored ads in memory.
type checkStore struct{ ads []Item }

func (s *checkStore) ByURL(_ context.Context, _, url string) ([]Item, error) {
	var out []Item
	for _, a := range s.ads {
		if a.Listing.URL == url {
			out = append(out, a)
		}
	}
	return out, nil
}
func (s *checkStore) Like(context.Context, string, events.ListingDiscovered) ([]Item, error) {
	return s.ads, nil
}

func TestCheck(t *testing.T) {
	sale := func(id string, price float64, active bool) Item {
		l := thing(id, price, "red", 2020)
		l.Feed, l.URL = "things/sell", "https://x/a"
		return Item{Listing: l, Active: active, Detailed: true}
	}
	page := func(id string, price float64, archived bool) sources.AdPage {
		return sources.AdPage{Listing: sale(id, price, true).Listing, Archived: archived}
	}
	wanted := page("1", 7000, false)
	wanted.Listing.Feed = "things/buy"
	old := sale("0", 6000, true)
	old.Listing.Title, old.Listing.Price = "An older thing", "6 000"

	for _, tc := range []struct {
		name     string
		page     sources.AdPage
		err      error
		stored   []Item
		want     Checked // Gem and addresses aside
		gem      bool
		gone     []string
		replaced string
		fail     error
	}{
		{"for sale, not stored", page("1", 7000, false), nil, nil, Checked{Status: CheckActive, Live: true, Rated: true, ForSale: true}, true, nil, "", nil},
		{"for sale, stored", page("1", 7000, false), nil, []Item{sale("1", 7500, true)}, Checked{Status: CheckActive, Live: true, Rated: true, ForSale: true}, true, nil, "", nil},
		{"ended", page("1", 7000, true), nil, []Item{sale("1", 7000, true)}, Checked{Status: CheckArchived, Live: true, Rated: true, ForSale: true}, true, []string{"1"}, "", nil},
		{"another ad's now", page("1", 7000, false), nil, []Item{old}, Checked{Status: CheckActive, Live: true, Rated: true, ForSale: true}, true, []string{"0"}, "An older thing", nil},
		{"an older ad, from the archive", page("9", 7000, true), nil, []Item{sale("1", 7000, true), sale("0", 1, false)}, Checked{Status: CheckArchived, Live: true, Rated: true, ForSale: true}, true, []string{"1"}, "A thing", nil},
		{"a page without a number", page("", 7000, false), nil, []Item{sale("1", 7000, true)}, Checked{Status: CheckActive, Live: true, Rated: true, ForSale: true}, true, nil, "", nil},
		{"wanted, not for sale", wanted, nil, nil, Checked{Status: CheckActive, Live: true}, true, nil, "", nil},
		{"removed, stored", sources.AdPage{}, sources.ErrGone, []Item{sale("1", 7000, true)}, Checked{Status: CheckGone, Live: true, Rated: true, ForSale: true}, true, []string{"1"}, "", nil},
		{"removed, not stored", sources.AdPage{}, sources.ErrGone, nil, Checked{Status: CheckGone, Live: true}, false, nil, "", nil},
		{"no answer, stored", sources.AdPage{}, errors.New("timeout"), []Item{sale("1", 7000, true)}, Checked{Status: CheckActive, Rated: true, ForSale: true}, true, nil, "", nil},
		{"no answer, stored as gone", sources.AdPage{}, errors.New("timeout"), []Item{sale("1", 7000, false)}, Checked{Status: CheckGone, Rated: true, ForSale: true}, true, nil, "", nil},
		{"no answer, not stored", sources.AdPage{}, errors.New("timeout"), nil, Checked{}, false, nil, "", ErrUnreachable},
	} {
		site := &checkSite{page: tc.page, err: tc.err}
		var gone []string
		c := &Checker{Service: NewService(nil, things{}), Store: &checkStore{tc.stored}, Sources: sources.NewRegistry(site),
			KeepAdPage: func(_ context.Context, p events.AdPageRead) error {
				if p.Gone && p.Listing.Source == "site" {
					gone = append(gone, p.Listing.ExternalID)
				}
				return nil
			}}
		url, source, category, err := c.Address("https://x/a")
		if err != nil || source != "site" || category != "things" {
			t.Fatalf("address: %q %q %q %v", url, source, category, err)
		}
		english, err := c.Check(context.Background(), url, source, category)
		if !errors.Is(err, tc.fail) {
			t.Errorf("%s: err = %v, want %v", tc.name, err, tc.fail)
			continue
		}
		if err != nil {
			continue
		}
		got := english.In("lv")
		if g := english.Gem; g != nil && got.Rated && (g.Overall != "fine" || g.Components[0].Why != "priced") {
			t.Errorf("%s: translating changed the original: %+v", tc.name, g)
		}
		if got.Status != tc.want.Status || got.Live != tc.want.Live || got.Rated != tc.want.Rated || got.ForSale != tc.want.ForSale ||
			(got.Gem != nil) != tc.gem || got.URL != url || !slices.Equal(gone, tc.gone) {
			t.Errorf("%s: %+v, gem %v, reported gone %v; want %+v, gem %v, gone %v", tc.name, got, got.Gem, gone, tc.want, tc.gem, tc.gone)
		}
		if title := ""; got.Replaced != nil {
			if title = got.Replaced.Title; title != tc.replaced {
				t.Errorf("%s: replaced %q, want %q", tc.name, title, tc.replaced)
			}
		} else if tc.replaced != "" {
			t.Errorf("%s: replaced none, want %q", tc.name, tc.replaced)
		}
		if g := got.Gem; g != nil && got.Rated && (g.Heading == "" || g.Overall != "labi" || g.Components[0].Why != "cena" || g.Score == 0) {
			t.Errorf("%s: gem %+v, want it rated, in Latvian", tc.name, g)
		}
		if g := got.Gem; g != nil && !got.Rated && (g.Heading != "Thing 1" || g.Attrs["colour"] != "red" || g.Lines == nil || g.Components == nil) {
			t.Errorf("%s: gem %+v, want what it is", tc.name, g)
		}
	}

	c := &Checker{Service: NewService(nil, things{}), Sources: sources.NewRegistry(&checkSite{})}
	if _, _, _, err := c.Address("https://elsewhere/a"); !errors.Is(err, ErrNotAd) {
		t.Errorf("another site's address: %v, want ErrNotAd", err)
	}
}

// A checked ad is rated with its stored past, one that ended without.
func TestCheckPast(t *testing.T) {
	since := time.Now().AddDate(0, 0, -70)
	stored := Item{Listing: thing("1", 7500, "red", 2020), Active: true, LastSeen: time.Now(), FirstSeen: since, OnSaleSince: since,
		PastPrices: []PastPrice{{Price: 8000, Seen: since}}}
	stored.Listing.URL = "https://x/a"
	for name, tc := range map[string]struct {
		price    float64
		archived bool
		err      error
		want     []float64
	}{
		"cheaper by now":  {price: 7000, want: []float64{8000, 7500}},
		"the same price":  {price: 7500, want: []float64{8000}},
		"no answer":       {err: errors.New("timeout"), want: []float64{8000}},
		"ended":           {price: 7500, archived: true},
		"ended, and gone": {err: sources.ErrGone},
	} {
		site := &checkSite{page: sources.AdPage{Listing: thing("1", tc.price, "red", 2020), Archived: tc.archived}, err: tc.err}
		c := &Checker{Service: NewService(nil, things{}), Store: &checkStore{[]Item{stored}}, Sources: sources.NewRegistry(site),
			KeepAdPage: func(context.Context, events.AdPageRead) error { return nil }}
		got, err := c.Check(context.Background(), "https://x/a", "site", "things")
		if err != nil {
			t.Fatal(err)
		}
		at, past := got.item.Past(nil)
		if at.IsZero() != (tc.want == nil) {
			t.Errorf("%s: for sale since %v", name, at)
		}
		var prices []float64
		for _, p := range past {
			prices = append(prices, p.Price)
		}
		if !slices.Equal(prices, tc.want) {
			t.Errorf("%s: past prices %v, want %v", name, prices, tc.want)
		}
	}
	if len(stored.PastPrices) != 1 {
		t.Errorf("the stored one changed: %v", stored.PastPrices)
	}
}

func TestCheckIdentify(t *testing.T) {
	red := thing("1", 7000, "red", 2020)
	red.Feed, red.URL = "things/sell", "https://x/a"
	site := &checkSite{page: sources.AdPage{Listing: red}}
	c := &Checker{Service: NewService(nil, things{}), Store: &checkStore{}, Sources: sources.NewRegistry(site)}
	ctx := context.Background()
	found, err := c.Check(ctx, "https://x/a", "site", "things")
	if err != nil {
		t.Fatal(err)
	}
	site.err = errors.New("asked again") // identifying asks no site

	got, err := c.Identify(ctx, found, "blue-42")
	if err != nil || got.Identity == nil || got.Identity.Generation != "blue" || got.Identity.Conflicts == nil || !got.Rated || got.Gem.Attrs["colour"] != "blue" {
		t.Errorf("identified: %+v, gem %+v, %v; want it rated as a blue one", got, got.Gem, err)
	}
	if g := got.In("lv").Gem; g.Overall != "labi" {
		t.Errorf("in Latvian: %+v", g)
	}
	if raw, _ := json.Marshal(got); strings.Contains(string(raw), "42") {
		t.Errorf("the answer holds the number: %s", raw)
	}
	if found.Identity != nil || found.Gem.Attrs["colour"] != "red" || red.Attrs["colour"] != "red" {
		t.Errorf("what was found changed: %+v", found)
	}
	if got, err := c.Identify(ctx, found, "junk"); err != nil || got.Identity.Problem != "length" || got.Gem != found.Gem {
		t.Errorf("a bad number: %+v, %v; want the verdict as it was", got, err)
	}

	site.err = sources.ErrGone
	gone, err := c.Check(ctx, "https://x/a", "site", "things")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := c.Identify(ctx, gone, "blue-42"); err != nil || got.Gem != nil || got.Identity.Generation != "blue" {
		t.Errorf("a removed ad: %+v, %v", got, err)
	}
}
