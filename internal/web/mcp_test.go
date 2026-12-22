package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/A1nar-S/advertisiment-monitoring/internal/gems"
	"github.com/A1nar-S/advertisiment-monitoring/internal/sources"
)

func mcpServer(g *fakeGems) http.Handler {
	return New(Config{Searches: &fakeSearches{}, Gems: g, RequestGemScan: g.request, GemCheck: &fakeCheck{}, PublicURL: "https://ads.test",
		Sources: sources.NewRegistry(catalogSite{&fakeSite{}}), GemSources: []GemSource{{ID: "ss.com", Name: "ss.com", Categories: []string{"cars"}}}})
}

type mcpAnswer struct {
	ID     any
	Result struct {
		ProtocolVersion   string
		SupportedVersions []string
		Instructions      string
		ResultType        string
		TTLMs             int
		IsError           bool
		Content           []struct{ Type, Text string }
		Tools             []struct {
			Name, Description string
			InputSchema       struct {
				Properties           map[string]map[string]any
				AdditionalProperties *bool
			}
			Annotations struct{ ReadOnlyHint bool }
		}
	}
	Error *struct {
		Code    int
		Message string
		Data    struct{ Supported []string }
	}
}

func mcpPost(t *testing.T, h http.Handler, body string, headers ...string) (int, mcpAnswer) {
	t.Helper()
	r := httptest.NewRequest("POST", "/mcp", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json; charset=utf-8")
	for i := 0; i < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var a mcpAnswer
	if w.Body.Len() > 0 {
		if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil {
			t.Fatalf("%s: %v in %s", body, err, w.Body)
		}
	}
	return w.Code, a
}

// callTool calls a tool as a client that began with initialize.
func mcpCall(t *testing.T, h http.Handler, name, args string) (text string, failed bool) {
	t.Helper()
	code, a := mcpPost(t, h, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"`+name+`","arguments":`+args+`}}`)
	if code != http.StatusOK || a.Error != nil || len(a.Result.Content) != 1 || a.Result.Content[0].Type != "text" {
		t.Fatalf("%s %s: %d %+v", name, args, code, a)
	}
	return a.Result.Content[0].Text, a.Result.IsError
}

func TestMCPHandshake(t *testing.T) {
	h := mcpServer(&fakeGems{})
	for asked, want := range map[string]string{"2025-06-18": "2025-06-18", "2025-03-26": "2025-03-26", "2024-11-05": "2025-11-25", "2099-01-01": "2025-11-25"} {
		code, a := mcpPost(t, h, `{"jsonrpc":"2.0","id":"a","method":"initialize","params":{"protocolVersion":"`+asked+`","capabilities":{},"clientInfo":{"name":"x","version":"1"}}}`)
		if code != http.StatusOK || a.ID != "a" || a.Result.ProtocolVersion != want || a.Result.Instructions == "" || a.Result.ResultType != "" {
			t.Errorf("%s: %d %+v, want version %s", asked, code, a, want)
		}
	}
	if code, a := mcpPost(t, h, `{"jsonrpc":"2.0","method":"notifications/initialized"}`, "MCP-Protocol-Version", "2025-06-18"); code != http.StatusAccepted || a.ID != nil {
		t.Errorf("notification: %d %+v", code, a)
	}
	if code, a := mcpPost(t, h, `{"jsonrpc":"2.0","id":2,"method":"ping"}`); code != http.StatusOK || a.Error != nil {
		t.Errorf("ping: %d %+v", code, a)
	}
	code, a := mcpPost(t, h, `{"jsonrpc":"2.0","id":3,"method":"tools/list"}`, "MCP-Protocol-Version", "2025-06-18")
	if code != http.StatusOK || len(a.Result.Tools) != 3 {
		t.Fatalf("tools: %d %+v", code, a)
	}
	for _, tool := range a.Result.Tools {
		if tool.Description == "" || !tool.Annotations.ReadOnlyHint || tool.InputSchema.AdditionalProperties == nil || *tool.InputSchema.AdditionalProperties {
			t.Errorf("tool %+v", tool)
		}
	}
	props := a.Result.Tools[0].InputSchema.Properties
	for _, p := range []string{"make", "year_min", "year_max", "maxPrice", "equipment", "equipment_not", "flags_not", "days_on_sale_min", "q", "sort", "page"} {
		if props[p] == nil {
			t.Errorf("find_cars has no %s", p)
		}
	}
	if props["flags"] != nil || props["pluses_not"] != nil {
		t.Error("find_cars offers filters there are not")
	}

	for name, tc := range map[string]struct {
		body    string
		headers []string
		status  int
		code    int
	}{
		"not JSON":        {`{`, nil, 400, rpcParse},
		"a batch":         {`[{"jsonrpc":"2.0","id":1,"method":"ping"}]`, nil, 400, rpcParse},
		"not 2.0":         {`{"id":1,"method":"ping"}`, nil, 400, rpcInvalid},
		"a null id":       {`{"jsonrpc":"2.0","id":null,"method":"ping"}`, nil, 400, rpcInvalid},
		"too long":        {`{"jsonrpc":"2.0","id":1,"method":"` + strings.Repeat("a", maxMCPBody) + `"}`, nil, 400, rpcParse},
		"odd parameters":  {`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":[1]}`, nil, 400, rpcBadParams},
		"unknown method":  {`{"jsonrpc":"2.0","id":1,"method":"prompts/list"}`, nil, 200, rpcNoMethod},
		"unknown tool":    {`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"buy_car"}}`, nil, 200, rpcBadParams},
		"unknown version": {`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, []string{"MCP-Protocol-Version", "2024-01-01"}, 400, rpcBadVersion},
	} {
		if code, a := mcpPost(t, h, tc.body, tc.headers...); code != tc.status || a.Error == nil || a.Error.Code != tc.code {
			t.Errorf("%s: %d %+v, want %d and error %d", name, code, a.Error, tc.status, tc.code)
		}
	}
}

// Clients of 2026-07-28 say their version in every request, in the headers too.
func TestMCPModern(t *testing.T) {
	h := mcpServer(&fakeGems{})
	body := func(method, version, more string) string {
		return `{"jsonrpc":"2.0","id":1,"method":"` + method + `","params":{` + more + `"_meta":{"io.modelcontextprotocol/protocolVersion":"` + version + `","io.modelcontextprotocol/clientCapabilities":{}}}}`
	}
	code, a := mcpPost(t, h, body("server/discover", mcpModern, ""), "MCP-Protocol-Version", mcpModern, "Mcp-Method", "server/discover")
	if code != http.StatusOK || !slices.Contains(a.Result.SupportedVersions, mcpModern) || a.Result.ResultType != "complete" || a.Result.TTLMs == 0 || a.Result.Instructions == "" {
		t.Errorf("discover: %d %+v", code, a)
	}
	if code, a := mcpPost(t, h, body("tools/list", mcpModern, ""), "MCP-Protocol-Version", mcpModern, "Mcp-Method", "tools/list"); code != http.StatusOK || len(a.Result.Tools) != 3 || a.Result.ResultType != "complete" {
		t.Errorf("tools: %d %+v", code, a)
	}
	find := `"name":"find_cars","arguments":{},`
	for _, name := range []string{"find_cars", "=?base64?ZmluZF9jYXJz?="} {
		if code, a := mcpPost(t, h, body("tools/call", mcpModern, find), "MCP-Protocol-Version", mcpModern, "Mcp-Method", "tools/call", "Mcp-Name", name); code != http.StatusOK || a.Result.IsError || a.Result.ResultType != "complete" {
			t.Errorf("call, named %s: %d %+v", name, code, a)
		}
	}

	for name, tc := range map[string]struct {
		body    string
		headers []string
		status  int
		code    int
	}{
		"no headers":      {body("tools/list", mcpModern, ""), nil, 400, rpcHeaderMismatch},
		"only the header": {`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, []string{"MCP-Protocol-Version", mcpModern}, 400, rpcHeaderMismatch},
		"another method":  {body("tools/list", mcpModern, ""), []string{"MCP-Protocol-Version", mcpModern, "Mcp-Method", "ping"}, 400, rpcHeaderMismatch},
		"another tool":    {body("tools/call", mcpModern, find), []string{"MCP-Protocol-Version", mcpModern, "Mcp-Method", "tools/call", "Mcp-Name", "car_ads"}, 400, rpcHeaderMismatch},
		"unknown version": {body("tools/list", "2099-01-01", ""), []string{"MCP-Protocol-Version", "2099-01-01", "Mcp-Method", "tools/list"}, 400, rpcBadVersion},
		"unknown method":  {body("prompts/list", mcpModern, ""), []string{"MCP-Protocol-Version", mcpModern, "Mcp-Method", "prompts/list"}, 404, rpcNoMethod},
	} {
		code, a := mcpPost(t, h, tc.body, tc.headers...)
		if code != tc.status || a.Error == nil || a.Error.Code != tc.code || tc.code == rpcBadVersion && !slices.Contains(a.Error.Data.Supported, mcpModern) {
			t.Errorf("%s: %d %+v, want %d and error %d", name, code, a.Error, tc.status, tc.code)
		}
	}
}

func TestMCPAddress(t *testing.T) {
	h := mcpServer(&fakeGems{})
	if w := do(h, "GET", "/mcp", "", "", false); w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != "POST" {
		t.Errorf("GET: %d %v", w.Code, w.Header())
	}
	// What a form on another site's page may send unasked.
	r := httptest.NewRequest("POST", "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	r.Header.Set("Content-Type", "text/plain")
	w := httptest.NewRecorder()
	if h.ServeHTTP(w, r); w.Code != http.StatusUnsupportedMediaType {
		t.Errorf("plain text: %d", w.Code)
	}
	if w := do(h, "GET", "/.well-known/oauth-protected-resource/mcp", "", "", false); w.Code != http.StatusNotFound {
		t.Errorf("how to sign in: %d, want 404", w.Code)
	}
	off := New(Config{Searches: &fakeSearches{}})
	if w := do(off, "POST", "/mcp", "", "{}", false); w.Code != http.StatusNotFound {
		t.Errorf("without the gem finder: %d", w.Code)
	}
}

func TestMCPTools(t *testing.T) {
	g := &fakeGems{}
	h := mcpServer(g)

	text, failed := mcpCall(t, h, "find_cars", `{"make":["BMW","Audi"],"drive":"awd","maxPrice":8000,"year_min":2012,"equipment":["tow hook"],"flags_not":["rust"],"q":"quattro","sort":"longest_on_sale","page":2,"body":null}`)
	if failed || !strings.Contains(text, `"total":1`) || !strings.Contains(text, `"deal":"good"`) {
		t.Errorf("find: %v %s", failed, text)
	}
	if q := g.query; len(q.Choices["make"]) != 2 || q.Choices["drive"][0] != "awd" || q.Choices["body"] != nil || q.MaxPrice != 8000 || q.Ranges["year"][0] != 2012 ||
		q.Having["equipment"][0] != "tow hook" || q.Without["flags"][0] != "rust" || q.Text != "quattro" || q.Sort != "longest" || q.Page != 2 {
		t.Errorf("asked for %+v", q)
	}
	if text, failed := mcpCall(t, h, "car_filters", `{"make":"BMW"}`); failed || !strings.Contains(text, `"values":{"buy":{}}`) {
		t.Errorf("filters: %v %s", failed, text)
	}
	for args, want := range map[string]string{
		`{"colour":"red"}`:         `unknown parameter "colour"`,
		`{"sort":"price"}`:         "sort must be one of best, cheapest",
		`{"maxPrice":"cheap"}`:     "maxPrice must be a positive number",
		`{"make":{"name":"BMW"}}`:  "make must be a text",
		`{"buy":"maybe"}`:          gems.ErrBadQuery.Error(),
		`{"links":["https://x/"]}`: `unknown parameter "links"`,
	} {
		if text, failed := mcpCall(t, h, "find_cars", args); !failed || !strings.Contains(text, want) {
			t.Errorf("%s: %v %q, want %q", args, failed, text, want)
		}
	}

	text, failed = mcpCall(t, h, "car_ads", `{"links":["https://ss.com/1","https://ss.com/2","https://elsewhere/3"]}`)
	var out struct {
		Ads []struct {
			Car, Deal, Link, Problem string
			SellerText               string `json:"seller_text"`
			Verdict                  []gems.Line
		}
	}
	if err := json.Unmarshal([]byte(text), &out); err != nil || failed || len(out.Ads) != 3 {
		t.Fatalf("ads: %v %v %s", err, failed, text)
	}
	if a := out.Ads[0]; a.Car != "BMW 520" || a.Deal != "suspiciously cheap" || a.SellerText != "Labs auto" || len(a.Verdict) != 1 {
		t.Errorf("a rated ad: %+v", a)
	}
	if a := out.Ads[1]; a.Link != "https://ss.com/2" || !strings.Contains(a.Problem, "https://ads.test/check") {
		t.Errorf("one not rated: %+v", a)
	}
	if a := out.Ads[2]; !strings.Contains(a.Problem, "not the address") || !slices.Equal(g.at, []string{"https://www.ss.com/1", "https://www.ss.com/2"}) {
		t.Errorf("another site's: %+v, looked for %v", a, g.at)
	}
	for _, args := range []string{`{}`, `{"links":[]}`, `{"links":["a","b","c","d","e","f","g"]}`, `{"links":["a"],"make":"BMW"}`} {
		if text, failed := mcpCall(t, h, "car_ads", args); !failed || !strings.Contains(text, "give 1 to 6 links") {
			t.Errorf("%s: %v %q", args, failed, text)
		}
	}
}

func TestMCPLimit(t *testing.T) {
	h := mcpServer(&fakeGems{})
	for i := range exportBurst {
		if text, failed := mcpCall(t, h, "find_cars", `{}`); failed {
			t.Fatalf("call %d: %s", i, text)
		}
	}
	if text, failed := mcpCall(t, h, "find_cars", `{}`); !failed || !strings.Contains(text, "try again in") {
		t.Errorf("one more: %v %q", failed, text)
	}
	// The site's own exports have their own limit.
	if w := do(h, "GET", "/api/gems/export", "", "", false); w.Code != http.StatusOK {
		t.Errorf("an export: %d", w.Code)
	}
}
