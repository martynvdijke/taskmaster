package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"taskmaster/internal/store"
)

const (
	mcpTestToken   = "mcp-test-token-7f3a9c"
	mcpAdminSecret = "s3cret-admin-pw"
)

type mcpFixture struct {
	t       *testing.T
	srv     *httptest.Server
	st      *store.Store
	alice   int64
	bob     int64
	charlie int64
	teamID  int64
	ep1     int64
	ep2     int64
	task1   int64
	task2   int64
	task3   int64
}

func newMCPFixture(t *testing.T) *mcpFixture {
	t.Helper()
	t.Setenv("TASKMASTER_MCP_TOKEN", mcpTestToken)

	st, err := store.Open(filepath.Join(t.TempDir(), "mcp-test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { st.Close() })

	ctx := context.Background()
	alice, err := st.CreatePerson(ctx, "Alice", "alice@example.com")
	if err != nil {
		t.Fatalf("create alice: %v", err)
	}
	bob, err := st.CreatePerson(ctx, "Bob")
	if err != nil {
		t.Fatalf("create bob: %v", err)
	}
	charlie, err := st.CreatePerson(ctx, "Charlie")
	if err != nil {
		t.Fatalf("create charlie: %v", err)
	}
	team, err := st.CreateTeam(ctx, "The Reds", []int64{alice.ID, bob.ID})
	if err != nil {
		t.Fatalf("create team: %v", err)
	}
	ep1, err := st.CreateEpisode(ctx, int64Ptr(1), "Pilot", strPtr("2026-01-05"))
	if err != nil {
		t.Fatalf("create episode 1: %v", err)
	}
	ep2, err := st.CreateEpisode(ctx, int64Ptr(2), "Sequel", nil)
	if err != nil {
		t.Fatalf("create episode 2: %v", err)
	}
	task1, err := st.CreateTask(ctx, ep1.ID, "Eat the most watermelon")
	if err != nil {
		t.Fatalf("create task 1: %v", err)
	}
	task2, err := st.CreateTask(ctx, ep1.ID, "Draw a horse")
	if err != nil {
		t.Fatalf("create task 2: %v", err)
	}
	task3, err := st.CreateTask(ctx, ep2.ID, "Prize task")
	if err != nil {
		t.Fatalf("create task 3: %v", err)
	}
	if _, err := st.CreateScores(ctx, []store.ScoreInput{
		{EpisodeID: ep1.ID, TaskID: &task1.ID, PersonID: &alice.ID, Points: 5},
		{EpisodeID: ep1.ID, TaskID: &task1.ID, TeamID: &team.ID, Points: 3},
		{EpisodeID: ep2.ID, TaskID: &task3.ID, PersonID: &bob.ID, Points: 4},
		{EpisodeID: ep1.ID, PersonID: &charlie.ID, Points: 2},
	}); err != nil {
		t.Fatalf("create scores: %v", err)
	}

	srv := httptest.NewServer(New(st, mcpAdminSecret, nil).Handler())
	t.Cleanup(srv.Close)

	return &mcpFixture{
		t:       t,
		srv:     srv,
		st:      st,
		alice:   alice.ID,
		bob:     bob.ID,
		charlie: charlie.ID,
		teamID:  team.ID,
		ep1:     ep1.ID,
		ep2:     ep2.ID,
		task1:   task1.ID,
		task2:   task2.ID,
		task3:   task3.ID,
	}
}

func int64Ptr(v int64) *int64 { return &v }
func strPtr(v string) *string { return &v }

type mcpHTTPResult struct {
	status int
	header http.Header
	body   []byte
}

func (f *mcpFixture) doRaw(method, auth, cookie, body string) mcpHTTPResult {
	f.t.Helper()
	var rdr io.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, f.srv.URL+"/api/mcp", rdr)
	if err != nil {
		f.t.Fatalf("new request: %v", err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		f.t.Fatalf("%s /api/mcp: %v", method, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		f.t.Fatalf("read body: %v", err)
	}
	return mcpHTTPResult{status: resp.StatusCode, header: resp.Header, body: data}
}

func (f *mcpFixture) postJSON(payload any) mcpHTTPResult {
	f.t.Helper()
	b, err := json.Marshal(payload)
	if err != nil {
		f.t.Fatalf("marshal request: %v", err)
	}
	return f.doRaw(http.MethodPost, "Bearer "+mcpTestToken, "", string(b))
}

type mcpTestEnvelope struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func decodeMCPEnvelope(t *testing.T, res mcpHTTPResult) mcpTestEnvelope {
	t.Helper()
	var env mcpTestEnvelope
	if err := json.Unmarshal(res.body, &env); err != nil {
		t.Fatalf("invalid JSON-RPC envelope (%q): %v", string(res.body), err)
	}
	return env
}

func callMCPTool(t *testing.T, f *mcpFixture, name string, args any) (map[string]any, bool, string) {
	t.Helper()
	res := f.postJSON(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/call",
		"params":  map[string]any{"name": name, "arguments": args},
	})
	if res.status != http.StatusOK {
		t.Fatalf("tool %s: expected HTTP 200, got %d: %s", name, res.status, string(res.body))
	}
	env := decodeMCPEnvelope(t, res)
	if env.Error != nil {
		t.Fatalf("tool %s: unexpected RPC error %+v", name, env.Error)
	}
	var result struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		StructuredContent map[string]any `json:"structuredContent"`
		IsError           bool           `json:"isError"`
	}
	if err := json.Unmarshal(env.Result, &result); err != nil {
		t.Fatalf("tool %s: invalid result: %v", name, err)
	}
	text := ""
	if len(result.Content) > 0 {
		text = result.Content[0].Text
	}
	return result.StructuredContent, result.IsError, text
}

func mcpSlice(t *testing.T, v any) []map[string]any {
	t.Helper()
	arr, ok := v.([]any)
	if !ok {
		t.Fatalf("expected array, got %T", v)
	}
	out := make([]map[string]any, 0, len(arr))
	for _, item := range arr {
		m, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("expected object item, got %T", item)
		}
		out = append(out, m)
	}
	return out
}

func mcpNum(v any) int {
	if f, ok := v.(float64); ok {
		return int(f)
	}
	return -1
}

func (f *mcpFixture) loginCookie() *http.Cookie {
	f.t.Helper()
	resp, err := http.Post(f.srv.URL+"/api/admin/login", "application/json",
		bytes.NewBufferString(`{"password":"`+mcpAdminSecret+`"}`))
	if err != nil {
		f.t.Fatalf("login: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		f.t.Fatalf("login status = %d", resp.StatusCode)
	}
	for _, c := range resp.Cookies() {
		if c.Name == cookieName {
			return c
		}
	}
	f.t.Fatal("login did not set session cookie")
	return nil
}

func TestMCPAuthAndMethod(t *testing.T) {
	f := newMCPFixture(t)
	ping := `{"jsonrpc":"2.0","id":1,"method":"ping"}`

	for _, tc := range []struct {
		name string
		auth string
	}{
		{"missing bearer", ""},
		{"wrong token", "Bearer wrong-token"},
		{"empty token", "Bearer "},
		{"missing bearer scheme", mcpTestToken},
		{"basic scheme", "Basic " + mcpTestToken},
		{"token prefix", "Bearer " + mcpTestToken + "x"},
	} {
		res := f.doRaw(http.MethodPost, tc.auth, "", ping)
		if res.status != http.StatusUnauthorized {
			t.Errorf("%s: expected 401, got %d: %s", tc.name, res.status, string(res.body))
		}
		if got := res.header.Get("WWW-Authenticate"); got != "Bearer" {
			t.Errorf("%s: WWW-Authenticate = %q, want Bearer", tc.name, got)
		}
		if len(res.header.Values("Set-Cookie")) != 0 {
			t.Errorf("%s: unexpected Set-Cookie %v", tc.name, res.header.Values("Set-Cookie"))
		}
		env := decodeMCPEnvelope(t, res)
		if env.JSONRPC != "2.0" || env.Error == nil || env.Error.Code != -32001 {
			t.Errorf("%s: unexpected error envelope %+v", tc.name, env.Error)
		}
	}

	// A valid admin session cookie is not accepted; /api/mcp is bearer-only.
	c := f.loginCookie()
	res := f.doRaw(http.MethodPost, "", cookieName+"="+c.Value, ping)
	if res.status != http.StatusUnauthorized {
		t.Errorf("cookie only: expected 401, got %d: %s", res.status, string(res.body))
	}
	if got := res.header.Get("WWW-Authenticate"); got != "Bearer" {
		t.Errorf("cookie only: WWW-Authenticate = %q, want Bearer", got)
	}

	// With a valid bearer token, non-POST methods return 405 with Allow: POST.
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete, http.MethodPatch} {
		res := f.doRaw(method, "Bearer "+mcpTestToken, "", "")
		if res.status != http.StatusMethodNotAllowed {
			t.Errorf("%s: expected 405, got %d: %s", method, res.status, string(res.body))
		}
		if got := res.header.Get("Allow"); got != "POST" {
			t.Errorf("%s: Allow = %q, want POST", method, got)
		}
		env := decodeMCPEnvelope(t, res)
		if env.Error == nil || env.Error.Code != -32600 {
			t.Errorf("%s: expected -32600, got %+v", method, env.Error)
		}
	}

	// Successful response sets MCP headers and never a session cookie.
	res = f.doRaw(http.MethodPost, "Bearer "+mcpTestToken, cookieName+"="+c.Value, ping)
	if res.status != http.StatusOK {
		t.Fatalf("ping: expected 200, got %d: %s", res.status, string(res.body))
	}
	if got := res.header.Get("MCP-Protocol-Version"); got != mcpLegacyProtocol {
		t.Errorf("MCP-Protocol-Version = %q, want %q", got, mcpLegacyProtocol)
	}
	if got := res.header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
	if len(res.header.Values("Set-Cookie")) != 0 {
		t.Errorf("unexpected Set-Cookie %v", res.header.Values("Set-Cookie"))
	}
	if env := decodeMCPEnvelope(t, res); env.Error != nil || strings.TrimSpace(string(env.Result)) != "{}" {
		t.Errorf("ping: unexpected envelope error=%+v result=%s", env.Error, env.Result)
	}
}

func TestMCPDisabledWithoutToken(t *testing.T) {
	f := newMCPFixture(t)
	t.Setenv("TASKMASTER_MCP_TOKEN", "")
	disabled := httptest.NewServer(New(f.st, mcpAdminSecret, nil).Handler())
	t.Cleanup(disabled.Close)

	// Even an empty bearer header (which would match an empty stored token if
	// compared naively) must be rejected while the feature is disabled.
	for _, auth := range []string{"Bearer " + mcpTestToken, "Bearer ", ""} {
		req, err := http.NewRequest(http.MethodPost, disabled.URL+"/api/mcp",
			strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
		if err != nil {
			t.Fatalf("new request: %v", err)
		}
		req.Header.Set("Authorization", auth)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("post: %v", err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("auth %q: expected 401 when token unset, got %d: %s", auth, resp.StatusCode, string(body))
		}
	}
}

func TestMCPLifecycleAndToolsList(t *testing.T) {
	f := newMCPFixture(t)

	for _, version := range []string{"2024-11-05", "2025-03-26", "2025-06-18", "2025-11-25"} {
		res := f.postJSON(map[string]any{
			"jsonrpc": "2.0",
			"id":      1,
			"method":  "initialize",
			"params": map[string]any{
				"protocolVersion": version,
				"capabilities":    map[string]any{},
				"clientInfo":      map[string]any{"name": "test", "version": "1.0"},
			},
		})
		if res.status != http.StatusOK {
			t.Fatalf("initialize %s: expected 200, got %d: %s", version, res.status, string(res.body))
		}
		if got := res.header.Get("MCP-Protocol-Version"); got != version {
			t.Errorf("initialize %s: MCP-Protocol-Version = %q", version, got)
		}
		if got := res.header.Get("Cache-Control"); got != "no-store" {
			t.Errorf("initialize %s: Cache-Control = %q, want no-store", version, got)
		}
		env := decodeMCPEnvelope(t, res)
		if env.Error != nil {
			t.Fatalf("initialize %s: RPC error %+v", version, env.Error)
		}
		var init struct {
			ProtocolVersion string `json:"protocolVersion"`
			Capabilities    struct {
				Tools map[string]any `json:"tools"`
			} `json:"capabilities"`
			ServerInfo struct {
				Name    string `json:"name"`
				Version string `json:"version"`
			} `json:"serverInfo"`
			Instructions string `json:"instructions"`
		}
		if err := json.Unmarshal(env.Result, &init); err != nil {
			t.Fatalf("decode initialize result: %v", err)
		}
		if init.ProtocolVersion != version {
			t.Errorf("negotiated protocol = %q, want %q", init.ProtocolVersion, version)
		}
		if init.ServerInfo.Name != "taskmaster" || init.ServerInfo.Version != "1.0.0" {
			t.Errorf("serverInfo = %+v, want taskmaster 1.0.0", init.ServerInfo)
		}
		if init.Capabilities.Tools == nil || init.Capabilities.Tools["listChanged"] != false {
			t.Errorf("capabilities.tools = %+v, want listChanged:false", init.Capabilities.Tools)
		}
		if init.Instructions == "" {
			t.Error("expected non-empty instructions")
		}
	}

	// Unknown requested revision falls back to the legacy default.
	res := f.postJSON(map[string]any{
		"jsonrpc": "2.0",
		"id":      "init-fallback",
		"method":  "initialize",
		"params":  map[string]any{"protocolVersion": "2099-01-01"},
	})
	env := decodeMCPEnvelope(t, res)
	if string(env.ID) != `"init-fallback"` {
		t.Errorf("string id not echoed: %s", env.ID)
	}
	if got := res.header.Get("MCP-Protocol-Version"); got != mcpLegacyProtocol {
		t.Errorf("fallback protocol header = %q, want %q", got, mcpLegacyProtocol)
	}
	var fallback struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if err := json.Unmarshal(env.Result, &fallback); err != nil {
		t.Fatalf("decode fallback initialize: %v", err)
	}
	if fallback.ProtocolVersion != mcpLegacyProtocol {
		t.Errorf("fallback negotiated protocol = %q, want %q", fallback.ProtocolVersion, mcpLegacyProtocol)
	}

	// Notifications have no id and receive 202 with an empty body.
	for _, body := range []string{
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":1}}`,
	} {
		res := f.doRaw(http.MethodPost, "Bearer "+mcpTestToken, "", body)
		if res.status != http.StatusAccepted {
			t.Errorf("notification %s: expected 202, got %d", body, res.status)
		}
		if len(res.body) != 0 {
			t.Errorf("notification %s: expected empty body, got %q", body, string(res.body))
		}
	}

	// tools/list returns all read-only tools with valid object schemas.
	res = f.postJSON(map[string]any{"jsonrpc": "2.0", "id": 2, "method": "tools/list"})
	if res.status != http.StatusOK {
		t.Fatalf("tools/list: expected 200, got %d", res.status)
	}
	listEnv := decodeMCPEnvelope(t, res)
	if listEnv.Error != nil {
		t.Fatalf("tools/list RPC error: %+v", listEnv.Error)
	}
	var list struct {
		Tools []struct {
			Name        string         `json:"name"`
			Description string         `json:"description"`
			InputSchema map[string]any `json:"inputSchema"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(listEnv.Result, &list); err != nil {
		t.Fatalf("decode tools/list: %v", err)
	}
	names := map[string]bool{}
	for _, tool := range list.Tools {
		names[tool.Name] = true
		if tool.Description == "" {
			t.Errorf("tool %s has empty description", tool.Name)
		}
		if tool.InputSchema["type"] != "object" || tool.InputSchema["additionalProperties"] != false {
			t.Errorf("tool %s schema = %+v, want object with additionalProperties false", tool.Name, tool.InputSchema)
		}
	}
	if len(list.Tools) != 6 {
		t.Errorf("expected 6 tools, got %d", len(list.Tools))
	}
	for _, want := range []string{"get_state", "get_rankings", "list_episodes", "list_tasks", "list_people", "list_teams"} {
		if !names[want] {
			t.Errorf("tools/list missing %s", want)
		}
	}
}

func TestMCPTools(t *testing.T) {
	f := newMCPFixture(t)

	// get_state mirrors the public state, including computed rankings.
	out, isErr, text := callMCPTool(t, f, "get_state", map[string]any{})
	if isErr {
		t.Fatalf("get_state error: %s", text)
	}
	if got := len(mcpSlice(t, out["people"])); got != 3 {
		t.Errorf("get_state people = %d, want 3", got)
	}
	if got := len(mcpSlice(t, out["teams"])); got != 1 {
		t.Errorf("get_state teams = %d, want 1", got)
	}
	if got := len(mcpSlice(t, out["episodes"])); got != 2 {
		t.Errorf("get_state episodes = %d, want 2", got)
	}
	if got := len(mcpSlice(t, out["scores"])); got != 4 {
		t.Errorf("get_state scores = %d, want 4", got)
	}
	lb := out["leaderboard"].(map[string]any)
	individuals := mcpSlice(t, lb["individuals"])
	if len(individuals) != 3 {
		t.Fatalf("leaderboard individuals = %d, want 3", len(individuals))
	}
	for i, want := range []struct {
		name   string
		points int
	}{{"Alice", 8}, {"Bob", 7}, {"Charlie", 2}} {
		if individuals[i]["name"] != want.name || mcpNum(individuals[i]["points"]) != want.points {
			t.Errorf("individual[%d] = %v/%v, want %s/%d", i, individuals[i]["name"], individuals[i]["points"], want.name, want.points)
		}
	}
	teams := mcpSlice(t, lb["teams"])
	if len(teams) != 1 || teams[0]["name"] != "The Reds" {
		t.Fatalf("leaderboard teams = %+v", teams)
	}
	if mcpNum(teams[0]["points"]) != 3 || mcpNum(teams[0]["memberPoints"]) != 9 || mcpNum(teams[0]["totalPoints"]) != 12 {
		t.Errorf("team points = %v/%v/%v, want 3/9/12", teams[0]["points"], teams[0]["memberPoints"], teams[0]["totalPoints"])
	}

	// get_rankings returns leaderboard + cumulative series.
	out, isErr, text = callMCPTool(t, f, "get_rankings", map[string]any{})
	if isErr {
		t.Fatalf("get_rankings error: %s", text)
	}
	if _, ok := out["leaderboard"].(map[string]any); !ok {
		t.Errorf("get_rankings missing leaderboard: %+v", out)
	}
	series := mcpSlice(t, out["series"])
	if len(series) != 2 {
		t.Fatalf("get_rankings series rows = %d, want 2", len(series))
	}
	last := series[len(series)-1]["points"].(map[string]any)
	if mcpNum(last[jsonNumber(f.alice)]) != 8 || mcpNum(last[jsonNumber(f.bob)]) != 7 || mcpNum(last[jsonNumber(f.charlie)]) != 2 {
		t.Errorf("final cumulative series = %+v", last)
	}

	// list_episodes filters, limits and reports total_matched.
	out, isErr, text = callMCPTool(t, f, "list_episodes", map[string]any{})
	if isErr {
		t.Fatalf("list_episodes error: %s", text)
	}
	episodes := mcpSlice(t, out["episodes"])
	if len(episodes) != 2 || mcpNum(out["count"]) != 2 || mcpNum(out["total_matched"]) != 2 {
		t.Errorf("list_episodes = %+v", out)
	}
	if episodes[0]["name"] != "Pilot" || episodes[0]["playedOn"] != "2026-01-05" {
		t.Errorf("unexpected first episode: %+v", episodes[0])
	}
	if mcpNum(episodes[0]["number"]) != 1 || len(mcpSlice(t, episodes[0]["tasks"])) != 2 {
		t.Errorf("unexpected first episode tasks/number: %+v", episodes[0])
	}
	out, _, _ = callMCPTool(t, f, "list_episodes", map[string]any{"number": 2})
	episodes = mcpSlice(t, out["episodes"])
	if len(episodes) != 1 || episodes[0]["name"] != "Sequel" {
		t.Errorf("number filter = %+v", episodes)
	}
	out, _, _ = callMCPTool(t, f, "list_episodes", map[string]any{"limit": 1})
	if mcpNum(out["count"]) != 1 || mcpNum(out["total_matched"]) != 2 {
		t.Errorf("limit=1: count=%v total=%v, want 1/2", out["count"], out["total_matched"])
	}
	out, _, _ = callMCPTool(t, f, "list_episodes", map[string]any{"limit": 9999})
	if mcpNum(out["count"]) != 2 {
		t.Errorf("limit clamp: count=%v, want 2", out["count"])
	}
	if _, isErr, text := callMCPTool(t, f, "list_episodes", map[string]any{"number": 0}); !isErr || !strings.Contains(text, "at least 1") {
		t.Errorf("number 0: expected tool error, isErr=%v text=%q", isErr, text)
	}

	// list_tasks filters by episode id, episode number and title search.
	out, isErr, text = callMCPTool(t, f, "list_tasks", map[string]any{})
	if isErr {
		t.Fatalf("list_tasks error: %s", text)
	}
	tasks := mcpSlice(t, out["tasks"])
	if len(tasks) != 3 || mcpNum(out["total_matched"]) != 3 {
		t.Errorf("list_tasks = %+v", out)
	}
	if tasks[0]["title"] != "Eat the most watermelon" || mcpNum(tasks[0]["episodeNumber"]) != 1 || tasks[0]["episodeName"] != "Pilot" {
		t.Errorf("unexpected first task: %+v", tasks[0])
	}
	out, _, _ = callMCPTool(t, f, "list_tasks", map[string]any{"episode_id": f.ep1})
	if got := len(mcpSlice(t, out["tasks"])); got != 2 {
		t.Errorf("episode_id filter: got %d tasks, want 2", got)
	}
	out, _, _ = callMCPTool(t, f, "list_tasks", map[string]any{"episode_number": 2})
	tasks = mcpSlice(t, out["tasks"])
	if len(tasks) != 1 || tasks[0]["title"] != "Prize task" {
		t.Errorf("episode_number filter: %+v", tasks)
	}
	out, _, _ = callMCPTool(t, f, "list_tasks", map[string]any{"search": "HORSE"})
	tasks = mcpSlice(t, out["tasks"])
	if len(tasks) != 1 || tasks[0]["title"] != "Draw a horse" {
		t.Errorf("search filter: %+v", tasks)
	}
	out, _, _ = callMCPTool(t, f, "list_tasks", map[string]any{"limit": 1})
	if mcpNum(out["count"]) != 1 || mcpNum(out["total_matched"]) != 3 {
		t.Errorf("list_tasks limit: count=%v total=%v", out["count"], out["total_matched"])
	}
	if _, isErr, text := callMCPTool(t, f, "list_tasks", map[string]any{"episode_id": -1}); !isErr || !strings.Contains(text, "positive") {
		t.Errorf("negative episode_id: expected tool error, isErr=%v text=%q", isErr, text)
	}

	// list_people search and limit.
	out, isErr, text = callMCPTool(t, f, "list_people", map[string]any{})
	if isErr {
		t.Fatalf("list_people error: %s", text)
	}
	people := mcpSlice(t, out["people"])
	if len(people) != 3 || people[0]["name"] != "Alice" || people[0]["email"] != "alice@example.com" {
		t.Errorf("list_people = %+v", people)
	}
	out, _, _ = callMCPTool(t, f, "list_people", map[string]any{"search": "ali"})
	people = mcpSlice(t, out["people"])
	if len(people) != 1 || people[0]["name"] != "Alice" {
		t.Errorf("list_people search = %+v", people)
	}
	out, _, _ = callMCPTool(t, f, "list_people", map[string]any{"limit": 2})
	if mcpNum(out["count"]) != 2 || mcpNum(out["total_matched"]) != 3 {
		t.Errorf("list_people limit: count=%v total=%v", out["count"], out["total_matched"])
	}

	// list_teams returns members and supports search.
	out, isErr, text = callMCPTool(t, f, "list_teams", map[string]any{})
	if isErr {
		t.Fatalf("list_teams error: %s", text)
	}
	teamsList := mcpSlice(t, out["teams"])
	if len(teamsList) != 1 || teamsList[0]["name"] != "The Reds" {
		t.Errorf("list_teams = %+v", teamsList)
	}
	if ids, ok := teamsList[0]["memberIds"].([]any); !ok || len(ids) != 2 {
		t.Errorf("list_teams memberIds = %+v", teamsList[0]["memberIds"])
	}
	out, _, _ = callMCPTool(t, f, "list_teams", map[string]any{"search": "blue"})
	if got := len(mcpSlice(t, out["teams"])); got != 0 || mcpNum(out["total_matched"]) != 0 {
		t.Errorf("list_teams search miss = %+v", out)
	}
	if !strings.Contains(text, `"id"`) {
		t.Errorf("expected JSON text content, got %q", text)
	}
}

func jsonNumber(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestMCPMalformedInput(t *testing.T) {
	f := newMCPFixture(t)

	// Malformed JSON -> 400 and -32700.
	res := f.doRaw(http.MethodPost, "Bearer "+mcpTestToken, "", `{not-json`)
	if res.status != http.StatusBadRequest {
		t.Errorf("malformed JSON: expected 400, got %d", res.status)
	}
	if env := decodeMCPEnvelope(t, res); env.Error == nil || env.Error.Code != -32700 {
		t.Errorf("malformed JSON: expected -32700, got %+v", env.Error)
	}

	// Invalid JSON-RPC version / missing method / batch -> 400 and -32600.
	for _, body := range []string{
		`{"jsonrpc":"1.0","id":1,"method":"ping"}`,
		`{"jsonrpc":"2.0","id":1}`,
		`[]`,
		`[{"jsonrpc":"2.0","id":1,"method":"ping"}]`,
	} {
		res := f.doRaw(http.MethodPost, "Bearer "+mcpTestToken, "", body)
		if res.status != http.StatusBadRequest {
			t.Errorf("%s: expected 400, got %d", body, res.status)
		}
		if env := decodeMCPEnvelope(t, res); env.Error == nil || env.Error.Code != -32600 {
			t.Errorf("%s: expected -32600, got %+v", body, env.Error)
		}
	}

	// Unknown method -> 200 with -32601.
	res = f.postJSON(map[string]any{"jsonrpc": "2.0", "id": 4, "method": "does/not/exist"})
	if res.status != http.StatusOK {
		t.Errorf("unknown method: expected 200, got %d", res.status)
	}
	if env := decodeMCPEnvelope(t, res); env.Error == nil || env.Error.Code != -32601 {
		t.Errorf("unknown method: expected -32601, got %+v", env.Error)
	}

	// Unknown tool and missing tool name -> -32602.
	res = f.postJSON(map[string]any{"jsonrpc": "2.0", "id": 5, "method": "tools/call", "params": map[string]any{"name": "nope"}})
	if env := decodeMCPEnvelope(t, res); env.Error == nil || env.Error.Code != -32602 || !strings.Contains(env.Error.Message, "unknown tool") {
		t.Errorf("unknown tool: expected -32602, got %+v", env.Error)
	}
	res = f.postJSON(map[string]any{"jsonrpc": "2.0", "id": 6, "method": "tools/call", "params": map[string]any{}})
	if env := decodeMCPEnvelope(t, res); env.Error == nil || env.Error.Code != -32602 {
		t.Errorf("missing tool name: expected -32602, got %+v", env.Error)
	}

	// Malformed tool arguments are a successful RPC with an MCP tool error.
	res = f.doRaw(http.MethodPost, "Bearer "+mcpTestToken, "",
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"list_teams","arguments":"bad"}}`)
	if res.status != http.StatusOK {
		t.Errorf("bad arguments: expected 200, got %d", res.status)
	}
	env := decodeMCPEnvelope(t, res)
	if env.Error != nil {
		t.Fatalf("bad arguments should be a tool error, got RPC error %+v", env.Error)
	}
	var toolErr struct {
		IsError bool `json:"isError"`
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(env.Result, &toolErr); err != nil {
		t.Fatalf("decode tool error: %v", err)
	}
	if !toolErr.IsError || len(toolErr.Content) == 0 || !strings.Contains(toolErr.Content[0].Text, "invalid tool arguments") {
		t.Errorf("bad arguments tool error = %+v", toolErr)
	}

	// Bodies over 4 MiB are rejected with 413.
	big := `{"jsonrpc":"2.0","id":8,"method":"ping","pad":"` + strings.Repeat("a", mcpMaxRequestBody+1) + `"}`
	res = f.doRaw(http.MethodPost, "Bearer "+mcpTestToken, "", big)
	if res.status != http.StatusRequestEntityTooLarge {
		t.Errorf("oversized body: expected 413, got %d", res.status)
	}
	if env := decodeMCPEnvelope(t, res); env.Error == nil || env.Error.Code != -32600 {
		t.Errorf("oversized body: expected -32600, got %+v", env.Error)
	}
}

func TestMCPNeverExposesSecrets(t *testing.T) {
	f := newMCPFixture(t)
	c := f.loginCookie()

	for _, tool := range []string{"get_state", "get_rankings", "list_episodes", "list_tasks", "list_people", "list_teams"} {
		res := f.postJSON(map[string]any{
			"jsonrpc": "2.0",
			"id":      1,
			"method":  "tools/call",
			"params":  map[string]any{"name": tool, "arguments": map[string]any{}},
		})
		if res.status != http.StatusOK {
			t.Fatalf("%s: status %d: %s", tool, res.status, string(res.body))
		}
		if len(res.header.Values("Set-Cookie")) != 0 {
			t.Errorf("%s: response set a cookie: %v", tool, res.header.Values("Set-Cookie"))
		}
		body := string(res.body)
		for _, secret := range []string{mcpAdminSecret, mcpTestToken, c.Value, "password_override", "admin_settings"} {
			if strings.Contains(body, secret) {
				t.Errorf("%s: response leaks %q", tool, secret)
			}
		}
	}

	// Session state and other admin endpoints still require the cookie.
	res, err := http.Get(f.srv.URL + "/api/admin/people")
	if err != nil {
		t.Fatalf("admin people: %v", err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Errorf("admin people without cookie: expected 401, got %d", res.StatusCode)
	}
}
