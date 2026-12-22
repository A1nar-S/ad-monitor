package web

import (
	"net/http"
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
	const filters = "make=BMW&maxPrice=9000&year_min=2015&body=wagon&body=sedan&region=R%C4%ABga&detailed=1&q=quattro&buy=good"
	do(h, "GET", "/api/gems?"+filters, "s-alice", "", false)
	w = do(h, "GET", "/api/gems/export?limit=500&cursor=123&text=1&"+filters, "s-alice", "", false)
	if w.Code != http.StatusOK || g.export.Limit != 500 || g.export.Cursor != "123" || !g.export.WithText {
		t.Errorf("%d %+v", w.Code, g.export)
	}
	if got, want := g.export.Query, g.query; got.Buy != "good" || got.MaxPrice != 9000 || !got.DetailedOnly || got.Text != "quattro" ||
		len(got.Choices) != 3 || len(got.Choices["body"]) != 2 || got.Ranges["year"] != want.Ranges["year"] || len(want.Choices) != 3 {
		t.Errorf("filters = %+v, the list's %+v", got, want)
	}

	for _, bad := range []string{"limit=0x", "limit=501", "limit=-1", "maxPrice=NaN", "sort=price", "page=2", "colour=red", "category=flats", "q=" + strings.Repeat("a", maxGemText+1)} {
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
