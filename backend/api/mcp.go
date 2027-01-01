package api

import (
	"encoding/json"
	"net/http"
	"slices"

	"middle-monitor/backend/middleware"
)

// Revisions of the MCP specification this endpoint answers, newest first.
var mcpProtocolVersions = []string{"2025-11-25", "2025-06-18", "2025-03-26"}

// JSON-RPC 2.0 error codes.
const (
	rpcParseError     = -32700
	rpcInvalidRequest = -32600
	rpcMethodNotFound = -32601
	rpcInvalidParams  = -32602
)

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  interface{}     `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// handleMCP serves the read tools of sdks/mcp over the streamable HTTP transport.
// It keeps no session, so any api replica can answer any message.
func handleMCP(router http.Handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// Clients probe for a server-sent event stream with GET; the
		// specification wants 405 from a server that offers none.
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			respondError(w, http.StatusMethodNotAllowed, ErrMCPStreamUnsupported)
			return
		}

		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		var req rpcRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			respondRPCError(w, nil, rpcParseError, ErrMCPMessageInvalid)
			return
		}
		if req.JSONRPC != "2.0" || req.Method == "" {
			respondRPCError(w, req.ID, rpcInvalidRequest, ErrMCPMessageInvalid)
			return
		}
		// A message without an id is a notification: nothing to answer.
		if len(req.ID) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}

		switch req.Method {
		case "initialize":
			respondRPC(w, req.ID, mcpInitialize(req.Params))
		case "ping":
			respondRPC(w, req.ID, struct{}{})
		case "tools/list":
			respondRPC(w, req.ID, map[string]interface{}{"tools": mcpTools})
		case "tools/call":
			handleMCPToolCall(w, r, router, req)
		default:
			respondRPCError(w, req.ID, rpcMethodNotFound, ErrMCPMethodUnknown)
		}
	}
}

func mcpInitialize(params json.RawMessage) map[string]interface{} {
	var p struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	_ = json.Unmarshal(params, &p)
	version := mcpProtocolVersions[0]
	if slices.Contains(mcpProtocolVersions, p.ProtocolVersion) {
		version = p.ProtocolVersion
	}
	return map[string]interface{}{
		"protocolVersion": version,
		"capabilities":    map[string]interface{}{"tools": struct{}{}},
		"serverInfo":      map[string]string{"name": "middle-monitor", "title": "Middle Monitor", "version": "1.0.0"},
	}
}

func handleMCPToolCall(w http.ResponseWriter, r *http.Request, router http.Handler, req rpcRequest) {
	var p struct {
		Name      string                 `json:"name"`
		Arguments map[string]interface{} `json:"arguments"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		respondRPCError(w, req.ID, rpcInvalidParams, ErrMCPMessageInvalid)
		return
	}
	tool, ok := findMCPTool(p.Name)
	if !ok {
		respondRPCError(w, req.ID, rpcInvalidParams, ErrMCPToolUnknown)
		return
	}

	claims := middleware.GetClaimsFromContext(r.Context())
	if claims == nil {
		respondError(w, http.StatusUnauthorized, ErrTokenInvalid)
		return
	}

	// A refused argument or a failed read goes back as a tool result, which the
	// agent reads and can correct; a protocol error would end its attempt.
	payload, err := callMCPTool(tool, p.Arguments, mcpCaller{router: router, req: r, orgSlug: claims.OrganizationSlug})
	if err != nil {
		respondRPC(w, req.ID, mcpTextResult(err.Error(), true))
		return
	}
	respondRPC(w, req.ID, mcpTextResult(string(payload), false))
}

func mcpTextResult(text string, isError bool) map[string]interface{} {
	return map[string]interface{}{
		"content": []map[string]string{{"type": "text", "text": text}},
		"isError": isError,
	}
}

func respondRPC(w http.ResponseWriter, id json.RawMessage, result interface{}) {
	respondJSON(w, rpcResponse{JSONRPC: "2.0", ID: id, Result: result})
}

func respondRPCError(w http.ResponseWriter, id json.RawMessage, code int, err error) {
	status := http.StatusOK
	if code == rpcParseError || code == rpcInvalidRequest {
		status = http.StatusBadRequest
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: code, Message: err.Error()}})
}
