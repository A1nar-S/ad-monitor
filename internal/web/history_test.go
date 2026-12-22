package web

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/A1nar-S/advertisiment-monitoring/internal/deals/vin"
	"github.com/A1nar-S/advertisiment-monitoring/internal/history"
	"github.com/A1nar-S/advertisiment-monitoring/internal/sources"
)

const madeUpVIN = "WAUZZZ4FZBN000001"

type fakeHistory struct {
	user int64
	err  error
}

func (*fakeHistory) Sources(n vin.Number) []string {
	if n.Kind == vin.VIN {
		return []string{"synsbasen"}
	}
	return []string{}
}
func (f *fakeHistory) Lookup(_ context.Context, user int64, _ vin.Number) ([]history.Report, error) {
	f.user = user
	return []history.Report{{Source: "synsbasen", Status: history.Found, Readings: []history.Reading{{Date: "2021-07-07", Km: 371000}, {Date: "2017-06-30", Km: 255000}}}}, f.err
}

func historyServer(h History) (http.Handler, *fakeCheck) {
	f, g := &fakeCheck{live: true}, &fakeGems{}
	return New(Config{Searches: &fakeSearches{}, Gems: g, RequestGemScan: g.request, GemCheck: f, History: h, Sources: sources.NewRegistry(&fakeSite{}),
		GemSources: []GemSource{{ID: "ss.com", Name: "ss.com", Categories: []string{"cars"}}}}), f
}

func TestCheckNumber(t *testing.T) {
	h, f := historyServer(&fakeHistory{})
	post := func(body, session string, csrf bool) (int, string) {
		w := do(h, "POST", "/api/gems/check", session, body, csrf)
		return w.Code, w.Body.String()
	}
	ad := `"url":"https://ss.com/a","lang":"lv"`

	// A guest may: it is decoded here.
	code, body := post(`{`+ad+`,"number":"`+madeUpVIN+`"}`, "", true)
	if code != http.StatusOK || f.number != madeUpVIN || !strings.Contains(body, `"conflicts":["year"]`) ||
		!strings.Contains(body, `"registers":["synsbasen"]`) || !strings.Contains(body, `"status":"active"`) {
		t.Errorf("%d %s", code, body)
	}
	if strings.Contains(body, madeUpVIN) {
		t.Errorf("the answer holds the VIN: %s", body)
	}
	// Another number for the same ad does not read its page again, and the ad
	// without one is as it was.
	if code, body := post(`{`+ad+`,"number":"AB-1234"}`, "", true); code != http.StatusOK || !strings.Contains(body, `"registers":[]`) || f.calls != 1 {
		t.Errorf("a plate: %d %s after %d reads", code, body, f.calls)
	}
	if w := do(h, "GET", "/api/gems/check?url=https://ss.com/a", "", "", false); w.Code != http.StatusOK || strings.Contains(w.Body.String(), "identity") || f.calls != 1 {
		t.Errorf("without a number: %d %s after %d reads", w.Code, w.Body, f.calls)
	}
	for name, bad := range map[string]string{"no ad": `{"number":"` + madeUpVIN + `"}`, "long": `{` + ad + `,"number":"` + strings.Repeat("A", maxNumber+1) + `"}`, "not JSON": `x`} {
		if code, _ := post(bad, "", true); code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", name, code)
		}
	}
	if code, _ := post(`{`+ad+`,"number":"`+madeUpVIN+`"}`, "", false); code != http.StatusForbidden {
		t.Errorf("without the header: %d, want 403", code)
	}

	// No registers at all: still decoded.
	h, _ = historyServer(nil)
	if code, body := post(`{`+ad+`,"number":"`+madeUpVIN+`"}`, "", true); code != http.StatusOK || !strings.Contains(body, `"registers":[]`) {
		t.Errorf("without registers: %d %s", code, body)
	}
	if w := do(h, "POST", "/api/history", "s-alice", `{"number":"`+madeUpVIN+`"}`, true); w.Code != http.StatusNotFound {
		t.Errorf("lookup without registers: %d, want 404", w.Code)
	}
}

func TestLookUpHistory(t *testing.T) {
	f := &fakeHistory{}
	h, _ := historyServer(f)
	body := `{"number":"` + madeUpVIN + `","mileageKm":337000}`
	w := do(h, "POST", "/api/history", "s-alice", body, true)
	if w.Code != http.StatusOK || f.user != 1 || strings.Count(w.Body.String(), `"higher":true`) != 1 || strings.Contains(w.Body.String(), madeUpVIN) {
		t.Errorf("%d %s for user %d, want the one reading over 337 000 km marked", w.Code, w.Body, f.user)
	}
	if w := do(h, "POST", "/api/history", "", body, true); w.Code != http.StatusUnauthorized {
		t.Errorf("a guest: %d, want 401", w.Code)
	}
	if w := do(h, "POST", "/api/history", "s-alice", `{"number":"WAUZZZ4FZBNO00001"}`, true); w.Code != http.StatusBadRequest {
		t.Errorf("not a VIN: %d, want 400", w.Code)
	}
	for err, code := range map[error]int{history.ErrNoProvider: http.StatusUnprocessableEntity, history.ErrBusy: http.StatusConflict,
		history.ErrDailyLimit: http.StatusTooManyRequests, context.DeadlineExceeded: http.StatusInternalServerError} {
		f.err = err
		if w := do(h, "POST", "/api/history", "s-alice", body, true); w.Code != code {
			t.Errorf("%v: %d, want %d", err, w.Code, code)
		}
	}
}
