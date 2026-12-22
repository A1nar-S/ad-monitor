package web

import (
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/A1nar-S/advertisiment-monitoring/internal/gems"
	"github.com/A1nar-S/advertisiment-monitoring/internal/sources"
)

func TestExportEndpoint(t *testing.T) {
	g := &fakeGems{}
	h := New(Config{Searches: &fakeSearches{}, Gems: g, RequestGemScan: g.request, Sources: sources.NewRegistry(catalogSite{&fakeSite{}}),
		GemSources: []GemSource{{ID: "ss.com", Name: "ss.com", Categories: []string{"cars"}}}})

	w := do(h, "GET", "/api/gems/export", "", "", false)
	if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"items":[{"id":"1"}],"next_cursor":null,"total":1}` {
		t.Fatalf("for a guest: %d %s", w.Code, w.Body)
	}
	if q := g.export; q.Limit != gems.DefaultExportLimit || q.WithText || q.Cursor != "" {
		t.Errorf("defaults = %+v", q)
	}

	// The filters are the list's own.
	const filters = "make=BMW&maxPrice=9000&year_min=2015&body=wagon&body=sedan&region=R%C4%ABga&detailed=1&q=quattro&buy=good" +
		"&seller=private&drive=awd&flags_not=rust&mileage_km_known=1&equipment=tow+hook&equipment=rear+parking+sensors"
	do(h, "GET", "/api/gems?"+filters, "s-alice", "", false)
	w = do(h, "GET", "/api/gems/export?limit=500&cursor=123&text=1&"+filters, "s-alice", "", false)
	if w.Code != http.StatusOK || g.export.Limit != 500 || g.export.Cursor != "123" || !g.export.WithText {
		t.Errorf("%d %+v", w.Code, g.export)
	}
	if got := g.export.Query; got.Buy != "good" || got.MaxPrice != 9000 || !got.DetailedOnly || got.Text != "quattro" ||
		len(got.Choices) != 5 || len(got.Choices["body"]) != 2 || got.Ranges["year"][0] != 2015 || got.Choices["seller"][0] != "private" ||
		got.Choices["drive"][0] != "awd" || !slices.Equal(got.Without["flags"], []string{"rust"}) ||
		!slices.Equal(got.Having["equipment"], []string{"tow hook", "rear parking sensors"}) || !slices.Equal(got.Known, []string{"mileage_km"}) {
		t.Errorf("filters = %+v", got)
	}
	if !reflect.DeepEqual(g.export.Query, g.query) {
		t.Errorf("filters = %+v, the list's %+v", g.export.Query, g.query)
	}

	for _, bad := range []string{"limit=0x", "limit=501", "limit=-1", "maxPrice=NaN", "sort=price", "page=2", "colour=red", "flags=rust", "category=flats", "q=" + strings.Repeat("a", maxGemText+1)} {
		if w := do(h, "GET", "/api/gems/export?"+bad, "s-alice", "", false); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", bad, w.Code)
		}
	}
}

func TestExportGuestLimit(t *testing.T) {
	g := &fakeGems{}
	h := New(Config{Searches: &fakeSearches{}, Gems: g, RequestGemScan: g.request,
		GemSources: []GemSource{{ID: "ss.com", Name: "ss.com", Categories: []string{"cars"}}}})
	for i := range exportBurst {
		if w := do(h, "GET", "/api/gems/export", "", "", false); w.Code != http.StatusOK {
			t.Fatalf("guest's export %d: %d", i, w.Code)
		}
	}
	w := do(h, "GET", "/api/gems/export", "", "", false)
	if s, _ := strconv.Atoi(w.Header().Get("Retry-After")); w.Code != http.StatusTooManyRequests || s < 1 || g.exports != exportBurst {
		t.Errorf("one more: %d, Retry-After %q, %d exports", w.Code, w.Header().Get("Retry-After"), g.exports)
	}
	if w := do(h, "GET", "/api/gems/export", "s-alice", "", false); w.Code != http.StatusOK {
		t.Errorf("signed in: %d", w.Code)
	}
}

func TestExportLimiter(t *testing.T) {
	var l exportLimiter
	now := time.Now()
	for range exportBurst {
		if _, ok := l.allow(now); !ok {
			t.Fatal("the burst is not let through")
		}
	}
	wait, ok := l.allow(now)
	if ok || wait <= 0 || wait > exportEvery {
		t.Errorf("past the burst: %v %v", wait, ok)
	}
	if _, ok := l.allow(now.Add(exportEvery)); !ok {
		t.Error("none after a while")
	}
	if _, ok := l.allow(now.Add(exportEvery)); ok {
		t.Error("two after a while")
	}
	n := 0
	for ; n < 100; n++ {
		if _, ok := l.allow(now.Add(time.Hour)); !ok {
			break
		}
	}
	if n != exportBurst {
		t.Errorf("%d after an hour, want %d", n, exportBurst)
	}
}
