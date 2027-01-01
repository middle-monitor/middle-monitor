package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"middle-monitor/backend/middleware"
)

type mcpBackend struct {
	requests []*http.Request
	status   int
	total    string
}

func (b *mcpBackend) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b.requests = append(b.requests, r)
	if b.total != "" {
		w.Header().Set("X-Total-Count", b.total)
	}
	if b.status != 0 {
		w.WriteHeader(b.status)
	}
	_, _ = w.Write([]byte(`{"ok":true}`))
}

// mcpSend posts one message as a member of the org "test-org".
func mcpSend(t *testing.T, backend http.Handler, message string) (int, rpcReply) {
	t.Helper()
	req := orgRequest("POST", "/api/v1/mcp", message, nil)
	req.Header.Set("Authorization", "Bearer mm_key")
	middleware.GetClaimsFromContext(req.Context()).OrganizationSlug = "test-org"
	rec := httptest.NewRecorder()
	handleMCP(backend)(rec, req)
	var reply rpcReply
	if rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil {
			t.Fatalf("not json: %s", rec.Body.String())
		}
	}
	return rec.Code, reply
}

type rpcReply struct {
	ID     json.RawMessage `json:"id"`
	Error  *rpcError       `json:"error"`
	Result struct {
		ProtocolVersion string `json:"protocolVersion"`
		IsError         bool   `json:"isError"`
		Content         []struct {
			Text string `json:"text"`
		} `json:"content"`
		Tools []struct {
			Name        string          `json:"name"`
			Title       string          `json:"title"`
			Annotations map[string]bool `json:"annotations"`
		} `json:"tools"`
	} `json:"result"`
}

func callTool(name, args string) string {
	return `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"` + name + `","arguments":` + args + `}}`
}

func TestMCPNegotiatesAVersionItSpeaks(t *testing.T) {
	for asked, want := range map[string]string{"2025-06-18": "2025-06-18", "1999-01-01": mcpProtocolVersions[0]} {
		_, reply := mcpSend(t, &mcpBackend{}, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"`+asked+`"}}`)
		if reply.Result.ProtocolVersion != want {
			t.Fatalf("asked %s, got %q, want %q", asked, reply.Result.ProtocolVersion, want)
		}
	}
}

// A notification has no id: answering it would desynchronize the client.
func TestMCPDoesNotAnswerNotifications(t *testing.T) {
	code, _ := mcpSend(t, &mcpBackend{}, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	if code != http.StatusAccepted {
		t.Fatalf("status %d, want 202", code)
	}
}

// Clients treat 405 as "no stream here" and any other status as a failure.
func TestMCPTellsClientsItHasNoStream(t *testing.T) {
	rec := httptest.NewRecorder()
	handleMCP(&mcpBackend{})(rec, orgRequest("GET", "/api/v1/mcp", "", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status %d, want 405", rec.Code)
	}
}

func TestMCPRejectsWhatIsNotACall(t *testing.T) {
	for message, want := range map[string]int{
		`{`:                                     rpcParseError,
		`[]`:                                    rpcParseError,
		`{"id":1,"method":"ping"}`:              rpcInvalidRequest,
		`{"jsonrpc":"2.0","id":1,"method":"x"}`: rpcMethodNotFound,
		callTool("delete_service", `{}`):        rpcInvalidParams,
	} {
		backend := &mcpBackend{}
		_, reply := mcpSend(t, backend, message)
		if reply.Error == nil || reply.Error.Code != want {
			t.Fatalf("%s: got %+v, want code %d", message, reply.Error, want)
		}
		if len(backend.requests) != 0 {
			t.Fatalf("%s reached the api", message)
		}
	}
}

// Every published tool must reach the api, in the caller's own organization,
// with the caller's own key: that is what keeps its permissions in force.
func TestMCPToolsCallTheAPIAsTheCaller(t *testing.T) {
	want := map[string]string{
		"get_health":        "GET /dashboard/health?",
		"list_incidents":    "GET /incidents?status=open",
		"list_errors":       "GET /errors?grouped=1",
		"get_error":         "GET /errors/7?",
		"search_logs":       "GET /logs?q=status%3Aerror",
		"search_traces":     "GET /traces?size=5",
		"list_metric_names": "GET /metrics/series/names?prefix=http",
		"query_metrics":     "GET /metrics/series/query?metric=cpu",
		"explain_error":     "POST /errors/7/explain?force=true",
	}
	args := map[string]string{
		"list_incidents": `{"status":"open"}`, "get_error": `{"id":7}`, "search_logs": `{"q":"status:error"}`,
		"search_traces": `{"size":5}`, "list_metric_names": `{"prefix":"http"}`, "query_metrics": `{"metric":"cpu"}`,
		"explain_error": `{"id":7,"force":true}`,
	}
	if len(mcpTools) != len(want) {
		t.Fatalf("%d published tools, %d covered here", len(mcpTools), len(want))
	}
	for _, tool := range mcpTools {
		arguments := args[tool.Name]
		if arguments == "" {
			arguments = `{}`
		}
		backend := &mcpBackend{}
		_, reply := mcpSend(t, backend, callTool(tool.Name, arguments))
		if reply.Result.IsError || len(backend.requests) == 0 {
			t.Fatalf("%s failed: %+v", tool.Name, reply)
		}
		r := backend.requests[0]
		got := r.Method + " " + strings.TrimPrefix(r.URL.Path, "/api/v1/organizations/test-org") + "?" + r.URL.RawQuery
		if got != want[tool.Name] {
			t.Errorf("%s called %q, want %q", tool.Name, got, want[tool.Name])
		}
		if r.Header.Get("Authorization") != "Bearer mm_key" {
			t.Errorf("%s dropped the caller's key", tool.Name)
		}
	}
}

// An id becomes part of a path: anything but a number could aim elsewhere.
func TestMCPRefusesArgumentsOutsideTheSchema(t *testing.T) {
	for name, message := range map[string]string{
		"path in id":     callTool("get_error", `{"id":"1/../../users"}`),
		"fractional id":  callTool("get_error", `{"id":1.5}`),
		"missing id":     callTool("get_error", `{}`),
		"unknown":        callTool("search_logs", `{"organization_id":"2"}`),
		"over the limit": callTool("search_logs", `{"size":100000}`),
		"bad time":       callTool("search_logs", `{"start":"yesterday"}`),
	} {
		backend := &mcpBackend{}
		_, reply := mcpSend(t, backend, message)
		if !reply.Result.IsError || len(backend.requests) != 0 {
			t.Errorf("%s: error=%v, %d api calls", name, reply.Result.IsError, len(backend.requests))
		}
	}
}

func TestMCPReportsAnAPIFailureAsAToolError(t *testing.T) {
	_, reply := mcpSend(t, &mcpBackend{status: http.StatusForbidden}, callTool("get_health", `{}`))
	if !reply.Result.IsError || !strings.Contains(reply.Result.Content[0].Text, "403") {
		t.Fatalf("the agent cannot tell what failed: %+v", reply.Result)
	}
}

func TestMCPKeepsTheTotalOfAPaginatedList(t *testing.T) {
	_, reply := mcpSend(t, &mcpBackend{total: "120"}, callTool("list_incidents", `{}`))
	if got := reply.Result.Content[0].Text; got != `{"items":{"ok":true},"total":120}` {
		t.Fatalf("got %s", got)
	}
}

func TestMCPResolvesRelativeInstants(t *testing.T) {
	now := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	for value, want := range map[string]string{
		"-2h": "2027-01-02T10:00:00Z", "-7d": "2026-12-26T12:00:00Z", "now": "2027-01-02T12:00:00Z",
		"2027-01-01T01:00:00+01:00": "2027-01-01T00:00:00Z",
	} {
		got, err := resolveMCPInstant("since", value, now)
		if err != nil || got != want {
			t.Errorf("%s: got %q, %v, want %q", value, got, err, want)
		}
	}
}

// Clients ask the user before running a tool that is not marked read-only.
func TestMCPToolsDeclareTheirEffect(t *testing.T) {
	_, reply := mcpSend(t, &mcpBackend{}, `{"jsonrpc":"2.0","id":"a","method":"tools/list"}`)
	for _, tool := range reply.Result.Tools {
		readOnly, declared := tool.Annotations["readOnlyHint"]
		if tool.Title == "" || !declared || readOnly == (tool.Name == "explain_error") {
			t.Errorf("%s: title %q, readOnlyHint %v", tool.Name, tool.Title, readOnly)
		}
	}
	if string(reply.ID) != `"a"` || len(reply.Result.Tools) == 0 {
		t.Fatalf("bad reply: %+v", reply)
	}
}
