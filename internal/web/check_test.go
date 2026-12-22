package web

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/A1nar-S/advertisiment-monitoring/internal/gems"
	"github.com/A1nar-S/advertisiment-monitoring/internal/sources"
)

type fakeCheck struct {
	calls  int
	live   bool
	err    error
	number string
}

func (*fakeCheck) Address(raw string) (url, source, category string, err error) {
	if !strings.HasPrefix(raw, "https://ss.com/") {
		return "", "", "", gems.ErrNotAd
	}
	return strings.Replace(raw, "//ss", "//www.ss", 1), "ss.com", "cars", nil
}

func (f *fakeCheck) Check(_ context.Context, url, source, category string) (gems.Checked, error) {
	f.calls++
	if f.err != nil {
		return gems.Checked{}, f.err
	}
	return gems.Checked{Source: source, Category: category, URL: url, Status: gems.CheckActive, Live: f.live, Gem: &gems.Gem{Buy: "good"}, Rated: true}, nil
}

func (f *fakeCheck) Identify(_ context.Context, c gems.Checked, number string) (gems.Checked, error) {
	f.number = number
	c.Identity = &gems.Identity{Kind: "vin", Conflicts: []string{"year"}}
	return c, nil
}

func TestCheckEndpoint(t *testing.T) {
	f := &fakeCheck{live: true}
	g := &fakeGems{}
	newServer := func() http.Handler {
		return New(Config{Searches: &fakeSearches{}, Gems: g, RequestGemScan: g.request, GemCheck: f, Sources: sources.NewRegistry(&fakeSite{}),
			GemSources: []GemSource{{ID: "ss.com", Name: "ss.com", Categories: []string{"cars"}}}})
	}
	h := newServer()
	get := func(url, session, lang string) (int, string) {
		w := do(h, "GET", "/api/gems/check?lang="+lang+"&url="+url, session, "", false)
		return w.Code, w.Body.String()
	}

	// A guest may; again within a while it comes from memory, in any language.
	code, body := get("https://ss.com/a", "", "lv")
	if code != http.StatusOK || !strings.Contains(body, `"status":"active"`) || !strings.Contains(body, `"url":"https://www.ss.com/a"`) {
		t.Errorf("guest: %d %s", code, body)
	}
	for _, lang := range []string{"lv", "en", "Latvian"} {
		if code, _ := get("https://ss.com/a", "", lang); code != http.StatusOK || f.calls != 1 {
			t.Errorf("again in %s: %d after %d checks, want the one kept", lang, code, f.calls)
		}
	}
	// Guests share one slot, and the site is not asked twice at once.
	for _, who := range []string{"", "s-alice"} {
		if code, _ := get("https://ss.com/b", who, "lv"); code != http.StatusTooManyRequests {
			t.Errorf("at once, by %q: %d, want 429", who, code)
		}
	}
	for _, bad := range []string{"", "https://elsewhere/a", "https://ss.com/" + strings.Repeat("a", maxCheckURL)} {
		if code, _ := get(bad, "s-alice", "lv"); code != http.StatusBadRequest && code != http.StatusUnprocessableEntity {
			t.Errorf("%.40q: %d, want refused", bad, code)
		}
	}
	if f.calls != 1 {
		t.Errorf("%d checks, want 1", f.calls)
	}

	// The site not answering: said so, or the stored ad, not kept.
	h, f.err = newServer(), gems.ErrUnreachable
	if code, body := get("https://ss.com/a", "s-alice", "Latvian"); code != http.StatusBadGateway || !strings.Contains(body, "ss.com") {
		t.Errorf("unreachable: %d %s", code, body)
	}
	h, f.err, f.live, f.calls = newServer(), nil, false, 0
	if code, body := get("https://ss.com/a", "s-alice", "lv"); code != http.StatusOK || !strings.Contains(body, `"live":false`) {
		t.Errorf("stored: %d %s", code, body)
	}
	if code, _ := get("https://ss.com/a", "s-alice", "lv"); code != http.StatusTooManyRequests {
		t.Errorf("a stored ad was kept: %d", code)
	}
}

func TestCheckLimiter(t *testing.T) {
	var l checkLimiter
	now := time.Now()
	for i, tc := range []struct {
		user  int64
		after time.Duration
		ok    bool
	}{
		{0, 0, true}, {1, time.Second, false}, {1, 2 * time.Second, true}, {0, 5 * time.Second, false},
		{1, 4 * time.Second, false}, {2, 4 * time.Second, true}, {1, 6 * time.Second, true}, {0, 10 * time.Second, true},
	} {
		if got := l.allow(tc.user, "ss.com", now.Add(tc.after)); got != tc.ok {
			t.Errorf("%d: user %d after %v: %v, want %v", i, tc.user, tc.after, got, tc.ok)
		}
	}
}

func TestCheckCache(t *testing.T) {
	var c checkCache
	now := time.Now()
	for i := range 3 * checkKept {
		c.put(fmt.Sprint(i), gems.Checked{URL: fmt.Sprint(i)}, now)
		if len(c.kept) > checkKept {
			t.Fatalf("%d kept, want at most %d", len(c.kept), checkKept)
		}
	}
	last := fmt.Sprint(3*checkKept - 1)
	if v, ok := c.get(last, now.Add(checkKeep-time.Second)); !ok || v.URL != last {
		t.Errorf("kept: %+v %v", v, ok)
	}
	if _, ok := c.get(last, now.Add(checkKeep)); ok {
		t.Error("kept for too long")
	}
}
