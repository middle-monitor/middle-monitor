package api

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"time"
)

// Generated from sdks/mcp/src/tools.ts by its test suite (npx vitest run -u).
//
//go:embed mcp_tools.json
var mcpToolsJSON []byte

type mcpProperty struct {
	Type    string   `json:"type"`
	Minimum *float64 `json:"minimum"`
	Maximum *float64 `json:"maximum"`
}

// mcpTool keeps the published definition verbatim and parses what calls need.
type mcpTool struct {
	raw        json.RawMessage
	Name       string
	Properties map[string]mcpProperty
	Required   []string
}

func (t mcpTool) MarshalJSON() ([]byte, error) { return t.raw, nil }

var mcpTools = loadMCPTools(mcpToolsJSON)

func loadMCPTools(data []byte) []mcpTool {
	var raws []json.RawMessage
	if err := json.Unmarshal(data, &raws); err != nil {
		panic(err)
	}
	tools := make([]mcpTool, 0, len(raws))
	for _, raw := range raws {
		var def struct {
			Name        string `json:"name"`
			InputSchema struct {
				Properties map[string]mcpProperty `json:"properties"`
				Required   []string               `json:"required"`
			} `json:"inputSchema"`
		}
		if err := json.Unmarshal(raw, &def); err != nil {
			panic(err)
		}
		tools = append(tools, mcpTool{raw: raw, Name: def.Name, Properties: def.InputSchema.Properties, Required: def.InputSchema.Required})
	}
	return tools
}

func findMCPTool(name string) (mcpTool, bool) {
	i := slices.IndexFunc(mcpTools, func(t mcpTool) bool { return t.Name == name })
	if i < 0 {
		return mcpTool{}, false
	}
	return mcpTools[i], true
}

// Tools that are a single GET, with their arguments as the query string.
var mcpListPaths = map[string]string{
	"get_health":        "/dashboard/health",
	"list_incidents":    "/incidents",
	"list_errors":       "/errors",
	"search_logs":       "/logs",
	"search_traces":     "/traces",
	"list_metric_names": "/metrics/series/names",
	"query_metrics":     "/metrics/series/query",
}

func callMCPTool(tool mcpTool, args map[string]interface{}, caller mcpCaller) ([]byte, error) {
	query, err := tool.query(args, time.Now())
	if err != nil {
		return nil, err
	}

	switch tool.Name {
	case "get_error":
		path := "/errors/" + query.Get("id")
		found, err := caller.call(http.MethodGet, path, nil)
		if err != nil {
			return nil, err
		}
		correlation, err := caller.call(http.MethodGet, path+"/correlation", nil)
		if err != nil {
			return nil, err
		}
		return json.Marshal(map[string]json.RawMessage{"error": found, "correlation": correlation})
	case "explain_error":
		id := query.Get("id")
		query.Del("id")
		if query.Get("force") != "true" {
			query.Del("force")
		}
		return caller.call(http.MethodPost, "/errors/"+id+"/explain", query)
	case "list_errors":
		if query.Get("grouped") == "false" {
			query.Del("grouped")
		} else {
			query.Set("grouped", "1")
		}
	}

	path, ok := mcpListPaths[tool.Name]
	if !ok {
		return nil, ErrMCPToolUnknown
	}
	return caller.call(http.MethodGet, path, query)
}

// query checks the arguments against the published schema. An id ends up in a
// path, so nothing but a number may pass for one.
func (t mcpTool) query(args map[string]interface{}, now time.Time) (url.Values, error) {
	for _, name := range t.Required {
		if args[name] == nil {
			return nil, &MCPArgumentError{Name: name, Want: "set"}
		}
	}
	query := url.Values{}
	for name, value := range args {
		if value == nil {
			continue
		}
		prop, ok := t.Properties[name]
		if !ok {
			return nil, &MCPArgumentError{Name: name, Want: "left out: this tool has no such argument"}
		}
		text, err := prop.format(name, value)
		if err != nil {
			return nil, err
		}
		if slices.Contains([]string{"since", "until", "start", "end"}, name) {
			if text, err = resolveMCPInstant(name, text, now); err != nil {
				return nil, err
			}
		}
		query.Set(name, text)
	}
	return query, nil
}

func (p mcpProperty) format(name string, value interface{}) (string, error) {
	switch v := value.(type) {
	case string:
		if p.Type == "string" {
			return v, nil
		}
	case bool:
		if p.Type == "boolean" {
			return strconv.FormatBool(v), nil
		}
	case float64:
		inRange := (p.Minimum == nil || v >= *p.Minimum) && (p.Maximum == nil || v <= *p.Maximum)
		if p.Type == "integer" && v == math.Trunc(v) && inRange {
			return strconv.FormatInt(int64(v), 10), nil
		}
		if p.Type == "integer" {
			return "", &MCPArgumentError{Name: name, Want: "an integer within the published range"}
		}
	}
	return "", &MCPArgumentError{Name: name, Want: "of type " + p.Type}
}

var mcpRelativeInstant = regexp.MustCompile(`^-(\d{1,6})([smhd])$`)

// resolveMCPInstant turns "-2h" into the RFC 3339 instant the api expects.
func resolveMCPInstant(name, value string, now time.Time) (string, error) {
	if value == "now" {
		return now.UTC().Format(time.RFC3339), nil
	}
	if m := mcpRelativeInstant.FindStringSubmatch(value); m != nil {
		amount, _ := strconv.Atoi(m[1])
		unit := map[string]time.Duration{"s": time.Second, "m": time.Minute, "h": time.Hour, "d": 24 * time.Hour}[m[2]]
		return now.Add(-time.Duration(amount) * unit).UTC().Format(time.RFC3339), nil
	}
	for _, layout := range []string{time.RFC3339, time.DateOnly} {
		if t, err := time.Parse(layout, value); err == nil {
			return t.UTC().Format(time.RFC3339), nil
		}
	}
	return "", &MCPArgumentError{Name: name, Want: "an RFC 3339 instant or an offset like -2h"}
}

// mcpCaller replays a tool call through the router with the caller's own
// credential, so every permission check of the REST API applies to it.
type mcpCaller struct {
	router  http.Handler
	req     *http.Request
	orgSlug string
}

func (c mcpCaller) call(method, path string, query url.Values) (json.RawMessage, error) {
	target := "/api/v1/organizations/" + url.PathEscape(c.orgSlug) + path
	req, err := http.NewRequestWithContext(c.req.Context(), method, target+"?"+query.Encode(), http.NoBody)
	if err != nil {
		return nil, ErrMCPCallFailed
	}
	req.RemoteAddr = c.req.RemoteAddr
	for _, name := range []string{"Authorization", "X-Forwarded-For", "X-Real-Ip", "Cf-Connecting-Ip"} {
		if v := c.req.Header.Get(name); v != "" {
			req.Header.Set(name, v)
		}
	}

	rec := &mcpRecorder{header: http.Header{}, status: http.StatusOK}
	c.router.ServeHTTP(rec, req)
	if rec.status >= 300 {
		return nil, &MCPCallError{Path: path, StatusCode: rec.status, Body: rec.body.String()}
	}
	if !json.Valid(rec.body.Bytes()) {
		return nil, ErrMCPCallFailed
	}
	if total := rec.header.Get("X-Total-Count"); total != "" {
		if n, err := strconv.Atoi(total); err == nil {
			return json.Marshal(map[string]interface{}{"total": n, "items": json.RawMessage(rec.body.Bytes())})
		}
	}
	return rec.body.Bytes(), nil
}

type mcpRecorder struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (r *mcpRecorder) Header() http.Header { return r.header }

func (r *mcpRecorder) WriteHeader(status int) { r.status = status }

func (r *mcpRecorder) Write(b []byte) (int, error) { return r.body.Write(b) }
