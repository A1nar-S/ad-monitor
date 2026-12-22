package web

// The connector: the gem finder's cars as tools for Claude and other
// assistants, over the Model Context Protocol (https://modelcontextprotocol.io,
// streamable HTTP). Someone adds <PUBLIC_URL>/mcp to theirs and asks away.
//
// It shows what guests see on the site, so nobody signs in, and it reads the
// database only, never a site. Nothing is kept between requests: each is a
// POST answered with one JSON object. That serves both kinds of client, those
// that begin with initialize (up to 2025-11-25) and those that say their
// version in every request (2026-07-28).

import (
	"encoding/base64"
	"encoding/json"
	"mime"
	"net/http"
	"slices"
	"strings"
)

const (
	mcpModern  = "2026-07-28"
	mcpMeta    = "io.modelcontextprotocol/"
	maxMCPBody = 64 << 10
	// mcpCacheMs is how long a client may keep the list of tools.
	mcpCacheMs = 5 * 60 * 1000
)

// mcpHandshake are the versions that begin with initialize, newest first.
var mcpHandshake = []string{"2025-11-25", "2025-06-18", "2025-03-26"}

// JSON-RPC's error codes, and MCP's own.
const (
	rpcParse          = -32700
	rpcInvalid        = -32600
	rpcNoMethod       = -32601
	rpcBadParams      = -32602
	rpcHeaderMismatch = -32020
	rpcBadVersion     = -32022
)

type rpcRequest struct {
	Version string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type rpcResponse struct {
	Version string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

// mcpParams are the parameters of every method served.
type mcpParams struct {
	Meta            map[string]json.RawMessage `json:"_meta"`
	ProtocolVersion string                     `json:"protocolVersion"` // initialize
	Name            string                     `json:"name"`            // tools/call
	Arguments       map[string]any             `json:"arguments"`
}

func (s *server) routeMCP(mux *http.ServeMux) {
	if !s.gemsOn() {
		return
	}
	mux.HandleFunc("POST /mcp", s.mcp)
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Allow", http.MethodPost)
		writeError(w, http.StatusMethodNotAllowed, "This address is for assistants: add it to Claude as a connector.")
	})
}

func (s *server) mcp(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	// Another site's page cannot send this type without asking first, which
	// is never granted. So the Origin need not be checked: no cookie is read,
	// and what is told is public.
	if t, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); t != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "send application/json")
		return
	}
	var req rpcRequest
	fail := func(status, code int, msg string, data any) {
		id := req.ID
		if len(id) == 0 {
			id = json.RawMessage("null")
		}
		writeJSON(w, status, rpcResponse{Version: "2.0", ID: id, Error: &rpcError{Code: code, Message: msg, Data: data}})
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxMCPBody)).Decode(&req); err != nil {
		req = rpcRequest{}
		fail(http.StatusBadRequest, rpcParse, "not a JSON-RPC request", nil)
		return
	}
	if req.Version != "2.0" || req.Method == "" || string(req.ID) == "null" {
		fail(http.StatusBadRequest, rpcInvalid, "not a JSON-RPC 2.0 request", nil)
		return
	}
	if len(req.ID) == 0 { // a notification: nothing here waits for one
		w.WriteHeader(http.StatusAccepted)
		return
	}
	var p mcpParams
	if len(req.Params) > 0 {
		if err := json.Unmarshal(req.Params, &p); err != nil {
			fail(http.StatusBadRequest, rpcBadParams, "the parameters are not as expected", nil)
			return
		}
	}

	header := r.Header.Get("MCP-Protocol-Version")
	var version string
	_ = json.Unmarshal(p.Meta[mcpMeta+"protocolVersion"], &version)
	modern := version != "" || header == mcpModern && req.Method != "initialize"
	asked := header
	if modern {
		asked = version
	}
	switch {
	case modern && header != version:
		fail(http.StatusBadRequest, rpcHeaderMismatch, "the MCP-Protocol-Version header and the request's _meta differ", nil)
		return
	case modern && version != mcpModern,
		!modern && header != "" && req.Method != "initialize" && !slices.Contains(mcpHandshake, header):
		fail(http.StatusBadRequest, rpcBadVersion, "Unsupported protocol version",
			map[string]any{"supported": append([]string{mcpModern}, mcpHandshake...), "requested": asked})
		return
	case modern && (r.Header.Get("Mcp-Method") != req.Method || req.Method == "tools/call" && mcpHeader(r.Header.Get("Mcp-Name")) != p.Name):
		fail(http.StatusBadRequest, rpcHeaderMismatch, "the Mcp-Method or Mcp-Name header and the request differ", nil)
		return
	}

	about := map[string]any{"name": "ad-monitor", "title": "Ad Monitor", "version": "1.0.0"}
	can := map[string]any{"tools": map[string]any{}}
	var result map[string]any
	switch {
	case req.Method == "initialize" && !modern:
		v := mcpHandshake[0]
		if slices.Contains(mcpHandshake, p.ProtocolVersion) {
			v = p.ProtocolVersion
		}
		result = map[string]any{"protocolVersion": v, "capabilities": can, "serverInfo": about, "instructions": mcpInstructions}
	case req.Method == "ping" && !modern:
		result = map[string]any{}
	case req.Method == "server/discover" && modern:
		result = map[string]any{
			"supportedVersions": append([]string{mcpModern}, mcpHandshake...), "capabilities": can, "instructions": mcpInstructions,
			"_meta": map[string]any{mcpMeta + "serverInfo": about}, "ttlMs": mcpCacheMs, "cacheScope": "public",
		}
	case req.Method == "tools/list":
		result = map[string]any{"tools": s.mcpTools()}
		if modern {
			result["ttlMs"], result["cacheScope"] = mcpCacheMs, "public"
		}
	case req.Method == "tools/call":
		text, known, failed := s.callTool(r.Context(), p.Name, p.Arguments)
		if !known {
			fail(http.StatusOK, rpcBadParams, "Unknown tool: "+p.Name, nil)
			return
		}
		result = map[string]any{"content": []map[string]any{{"type": "text", "text": text}}, "isError": failed}
	default:
		status := http.StatusOK
		if modern {
			status = http.StatusNotFound
		}
		fail(status, rpcNoMethod, "Method not found: "+req.Method, nil)
		return
	}
	if modern {
		result["resultType"] = "complete"
	}
	writeJSON(w, http.StatusOK, rpcResponse{Version: "2.0", ID: req.ID, Result: result})
}

// mcpHeader is a header's value, which a client encodes when it is not plain
// ASCII.
func mcpHeader(v string) string {
	if enc, ok := strings.CutPrefix(v, "=?base64?"); ok {
		if raw, err := base64.StdEncoding.DecodeString(strings.TrimSuffix(enc, "?=")); err == nil {
			return string(raw)
		}
	}
	return v
}
