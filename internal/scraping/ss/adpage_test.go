package ss

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/A1nar-S/advertisiment-monitoring/internal/events"
	"github.com/A1nar-S/advertisiment-monitoring/internal/sources"
)

// pageServer serves a saved ad page at every address.
func pageServer(t *testing.T, file string) *Client {
	t.Helper()
	b, err := os.ReadFile("testdata/" + file)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(b) }))
	t.Cleanup(srv.Close)
	return NewClient(time.Second).WithBaseURL(srv.URL)
}

// An ad that ended, or whose address shows another ad, is gone: its page's
// facts are not read as its own.
func TestEnrichChecksWhichAdThePageShows(t *testing.T) {
	ad := func(id string) events.ListingDiscovered {
		return events.ListingDiscovered{ExternalID: id, Location: "transport/cars/audi/a4", URL: baseURL + "/msg/lv/transport/cars/audi/a4/x.html"}
	}
	for _, tc := range []struct {
		name, file, id string
		gone           bool
	}{
		{"its own page", "ad_car.html", "58220110", false},
		{"another ad's page", "ad_car.html", "58220111", true},
		{"its own page, from the archive", "ad_archived.html", "58167038", true},
		{"an older ad's archived page", "ad_other.html", "58314125", true},
	} {
		got, err := pageServer(t, tc.file).Enrich(context.Background(), ad(tc.id))
		if errors.Is(err, sources.ErrGone) != tc.gone || !tc.gone && err != nil {
			t.Errorf("%s: err = %v, want gone %v", tc.name, err, tc.gone)
		}
		if _, read := got.Attrs["gearbox"]; read == tc.gone {
			t.Errorf("%s: gearbox read: %v", tc.name, read)
		}
	}
	// A page that does not give its number (flats) is taken as the ad's.
	flat := events.ListingDiscovered{ExternalID: "1", Location: "real-estate/flats/riga/centre", URL: baseURL + "/msg/lv/real-estate/flats/riga/centre/x.html"}
	if _, err := pageServer(t, "ad_flat.html").Enrich(context.Background(), flat); err != nil {
		t.Errorf("flat: %v", err)
	}
}

// Reading a page again drops what an earlier read added and the page no
// longer says; what the list said stays.
func TestEnrichForgetsAnEarlierRead(t *testing.T) {
	l := events.ListingDiscovered{ExternalID: "58220110", Location: "transport/cars/peugeot/508", URL: baseURL + "/msg/lv/transport/cars/peugeot/508/x.html",
		Attrs: map[string]any{"mileage_km": 197000.0, "year": 2017.0, "fuel": "Benzīns", "gearbox": "Manuāla",
			"region": "Liepāja", "seats": 7.0, registeredAttr: "2016-01", gearsAttr: 5.0, "house_type": "kept: not a car's"}}
	page, err := os.ReadFile("testdata/ad_car.html")
	if err != nil {
		t.Fatal(err)
	}
	l.Attrs[PhotosAttr] = []any{"https://i.ss.com/old.jpg"}
	bare := strings.NewReplacer("Vieta:", "Cits:", `id="tdo_1716"`, "", "2017 septembris", "2017", "Automāts 6 ātrumi", "Automāts", "pic_dv_thumbnail", "").Replace(string(page))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(bare)) }))
	defer srv.Close()
	got, err := NewClient(time.Second).WithBaseURL(srv.URL).Enrich(context.Background(), l)
	if err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]any{"mileage_km": 197000.0, "year": 2017.0, "fuel": "Dīzelis", "gearbox": "Automāts", "region": nil, "seats": nil, PhotosAttr: nil, registeredAttr: nil, gearsAttr: nil,
		"house_type": "kept: not a car's"} {
		if got.Attrs[k] != want {
			t.Errorf("%s = %v, want %v", k, got.Attrs[k], want)
		}
	}
}

func TestAdURL(t *testing.T) {
	const want = "https://www.ss.com/msg/lv/transport/cars/audi/q5/cdnklb.html"
	c := NewClient(time.Second)
	for _, raw := range []string{
		want, "http://ss.com/msg/lv/transport/cars/audi/q5/cdnklb.html", " www.ss.com/msg/lv/transport/cars/audi/q5/cdnklb.html ",
		"https://m.ss.com/msg/ru/transport/cars/audi/q5/cdnklb.html", "https://www.ss.lv/msg/en/transport/cars/audi/q5/cdnklb.html?x=1#photo-2",
	} {
		if got, cat, ok := c.AdURL(raw); !ok || got != want || cat != CategoryCars {
			t.Errorf("AdURL(%q) = %q, %q, %v", raw, got, cat, ok)
		}
	}
	for _, raw := range []string{
		"", "cdnklb", "https://www.ss.com/lv/transport/cars/audi/q5/", "https://www.ss.com/msg/lv/real-estate/flats/riga/centre/x.html",
		"https://evil.example/msg/lv/transport/cars/audi/q5/cdnklb.html", "https://www.ss.com.evil.example/msg/lv/transport/cars/audi/q5/x.html",
		"https://www.ss.com@evil.example/msg/lv/transport/cars/audi/q5/x.html", "https://www.ss.com:8080/msg/lv/transport/cars/audi/q5/x.html",
		"file:///msg/lv/transport/cars/audi/q5/x.html", "https://www.ss.com/msg/lv/transport/cars/../../../x.html",
		"https://www.ss.com/msg/lv/transport/cars/audi/%2e%2e/x.html", "https://www.ss.com/msg/lv/transport/cars/cdnklb.html",
	} {
		if got, _, ok := c.AdURL(raw); ok {
			t.Errorf("AdURL(%q) = %q, want none", raw, got)
		}
	}
}

func TestReadAd(t *testing.T) {
	const u = baseURL + "/msg/lv/transport/cars/audi/a4/cexdp.html"
	p, err := pageServer(t, "ad_archived.html").ReadAd(context.Background(), u)
	if err != nil {
		t.Fatal(err)
	}
	l := p.Listing
	if !p.Archived || l.Source != Source || l.ExternalID != "58167038" || l.URL != u || l.Feed != "transport/cars/sell" ||
		l.Location != "transport/cars/audi/a4" || l.PriceValue == nil || *l.PriceValue != 5300 || !strings.HasPrefix(l.Title, "Pārdod koptu audi a4") ||
		l.ImageURL != "https://i.ss.com/gallery/8/1555/388651/audi-a4-77730076.t.jpg" || l.Fingerprint != "car|sell|audi|a4|2013|2|dīzelis|271000" {
		t.Errorf("archived: %v %+v", p.Archived, l)
	}
	for k, want := range map[string]any{"make": "Audi", "model": "A4", "year": 2013.0, "engine_l": 2.0, "fuel": "Dīzelis",
		registeredAttr: "2013-07", gearsAttr: 6.0, "mileage_km": 271000.0, "gearbox": "Manuāla", "region": "Rīgas rajons", "inspection": "Jā"} {
		if l.Attrs[k] != want {
			t.Errorf("%s = %v, want %v", k, l.Attrs[k], want)
		}
	}
	p, err = pageServer(t, "ad_car.html").ReadAd(context.Background(), baseURL+"/msg/lv/transport/cars/peugeot/508/cxohex.html")
	if err != nil || p.Archived || p.Listing.ExternalID != "58220110" || p.Listing.Price != "6 900 €" || !new(Client).RateableCar(p.Listing) {
		t.Errorf("live: %+v, err %v", p, err)
	}
	if p, err = pageServer(t, "ad_other.html").ReadAd(context.Background(), u); err != nil || !p.Archived || p.Listing.ExternalID != "57545073" {
		t.Errorf("other: %+v, err %v", p, err)
	}
}

// A request that broke off or met a broken server is made again; one the
// site refused is not.
func TestGetTriesAgain(t *testing.T) {
	for _, tc := range []struct {
		name  string
		codes []int // answers in order, the last one from then on; 0 = the connection breaks off
		calls int
		ok    bool
	}{
		{"broken off, then fine", []int{0, 200}, 2, true},
		{"gateway error twice, then fine", []int{502, 504, 200}, 3, true},
		{"broken for good", []int{500}, getTries, false},
		{"refused", []int{403, 200}, 1, false},
		{"too many", []int{429, 200}, 1, false},
		{"overloaded", []int{503, 200}, 1, false},
		{"gone", []int{404, 200}, 1, false},
	} {
		calls := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			code := tc.codes[min(calls, len(tc.codes)-1)]
			calls++
			if code == 0 {
				panic(http.ErrAbortHandler)
			}
			w.WriteHeader(code)
		}))
		c := NewClient(time.Second).WithBaseURL(srv.URL)
		c.retryWait = time.Millisecond
		_, err := c.get(context.Background(), srv.URL+"/x")
		if calls != tc.calls || (err == nil) != tc.ok {
			t.Errorf("%s: %d calls, err %v; want %d, ok %v", tc.name, calls, err, tc.calls, tc.ok)
		}
		srv.Close()
	}
	// Not past the caller's patience.
	c := NewClient(time.Second)
	c.retryWait = time.Hour
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := c.get(ctx, "http://127.0.0.1:1/"); err == nil {
		t.Error("no error from a closed port")
	}
}
