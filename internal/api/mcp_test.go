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
	allTools := []string{
		"get_state", "get_rankings", "list_episodes", "list_tasks", "list_people", "list_teams",
		"create_person", "update_person", "delete_person",
		"create_team", "update_team", "delete_team",
		"create_episode", "update_episode", "delete_episode",
		"create_task", "delete_task",
		"create_scores", "replace_episode_scores", "replace_task_scores", "delete_score",
		"set_ranking_tiebreak",
	}
	if len(list.Tools) != len(allTools) {
		t.Errorf("expected %d tools, got %d", len(allTools), len(list.Tools))
	}
	for _, want := range allTools {
		if !names[want] {
			t.Errorf("tools/list missing %s", want)
		}
	}
	for _, excluded := range []string{
		"login", "change_password", "reset_password", "create_backup", "download_backup",
		"undo", "import_data", "export_data", "update_umami", "upload_photo", "delete_photo",
	} {
		if names[excluded] {
			t.Errorf("tools/list unexpectedly exposes %s", excluded)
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

	for _, tool := range []string{
		"get_state", "get_rankings", "list_episodes", "list_tasks", "list_people", "list_teams",
		"create_person", "update_person", "delete_person",
		"create_team", "update_team", "delete_team",
		"create_episode", "update_episode", "delete_episode",
		"create_task", "delete_task",
		"create_scores", "replace_episode_scores", "replace_task_scores", "delete_score",
		"set_ranking_tiebreak",
	} {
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

func callMCPToolOK(t *testing.T, f *mcpFixture, name string, args any) map[string]any {
	t.Helper()
	out, isErr, text := callMCPTool(t, f, name, args)
	if isErr {
		t.Fatalf("%s: unexpected tool error: %s", name, text)
	}
	return out
}

func callMCPToolErr(t *testing.T, f *mcpFixture, name string, args any, want string) string {
	t.Helper()
	_, isErr, text := callMCPTool(t, f, name, args)
	if !isErr {
		t.Fatalf("%s: expected tool error, got success", name)
	}
	if want != "" && !strings.Contains(text, want) {
		t.Fatalf("%s: error %q does not contain %q", name, text, want)
	}
	return text
}

func (f *mcpFixture) stateSnapshot() map[string]any {
	f.t.Helper()
	return callMCPToolOK(f.t, f, "get_state", map[string]any{})
}

func (f *mcpFixture) scores() []store.Score {
	f.t.Helper()
	scores, err := f.st.ListScores(context.Background())
	if err != nil {
		f.t.Fatalf("list scores: %v", err)
	}
	return scores
}

func mcpInt64s(t *testing.T, v any) []int64 {
	t.Helper()
	arr, ok := v.([]any)
	if !ok {
		t.Fatalf("expected array, got %T", v)
	}
	out := make([]int64, 0, len(arr))
	for _, item := range arr {
		out = append(out, int64(mcpNum(item)))
	}
	return out
}

func TestMCPWriteAuthorization(t *testing.T) {
	f := newMCPFixture(t)
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"create_person","arguments":{"name":"Mallory"}}}`

	for _, tc := range []struct {
		name   string
		auth   string
		cookie string
	}{
		{"missing bearer", "", ""},
		{"wrong token", "Bearer wrong", ""},
		{"empty bearer", "Bearer ", ""},
		{"basic scheme", "Basic " + mcpTestToken, ""},
		{"session cookie only", "", cookieName + "=" + f.loginCookie().Value},
	} {
		res := f.doRaw(http.MethodPost, tc.auth, tc.cookie, body)
		if res.status != http.StatusUnauthorized {
			t.Errorf("%s: expected 401, got %d: %s", tc.name, res.status, string(res.body))
		}
		if env := decodeMCPEnvelope(t, res); env.Error == nil || env.Error.Code != -32001 {
			t.Errorf("%s: expected -32001, got %+v", tc.name, env.Error)
		}
	}
	if got := len(mcpSlice(t, f.stateSnapshot()["people"])); got != 3 {
		t.Fatalf("unauthorized write mutated people: count=%d, want 3", got)
	}

	// Authorized writes succeed even when a cookie is also present, set no
	// cookie, and never echo credentials.
	c := f.loginCookie()
	res := f.doRaw(http.MethodPost, "Bearer "+mcpTestToken, cookieName+"="+c.Value, body)
	if res.status != http.StatusOK {
		t.Fatalf("authorized write: status %d: %s", res.status, string(res.body))
	}
	if len(res.header.Values("Set-Cookie")) != 0 {
		t.Errorf("write response set a cookie: %v", res.header.Values("Set-Cookie"))
	}
	for _, secret := range []string{mcpAdminSecret, mcpTestToken, c.Value} {
		if strings.Contains(string(res.body), secret) {
			t.Errorf("write response leaks %q", secret)
		}
	}
	if got := len(mcpSlice(t, f.stateSnapshot()["people"])); got != 4 {
		t.Fatalf("authorized write people count=%d, want 4", got)
	}

	// Admin REST routes still require the cookie and ignore the bearer token.
	req, err := http.NewRequest(http.MethodPost, f.srv.URL+"/api/admin/people",
		strings.NewReader(`{"name":"CookieOnly"}`))
	if err != nil {
		t.Fatalf("new admin request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+mcpTestToken)
	adminResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("admin post: %v", err)
	}
	adminResp.Body.Close()
	if adminResp.StatusCode != http.StatusUnauthorized {
		t.Errorf("admin POST with bearer only: expected 401, got %d", adminResp.StatusCode)
	}
}

func TestMCPWritePeople(t *testing.T) {
	f := newMCPFixture(t)

	// create_person success, trimming and optional email.
	out := callMCPToolOK(t, f, "create_person", map[string]any{"name": "  Dana  ", "email": "dana@example.com"})
	if mcpNum(out["id"]) <= 0 || out["name"] != "Dana" || out["email"] != "dana@example.com" {
		t.Fatalf("create_person = %+v", out)
	}
	danaID := int64(mcpNum(out["id"]))

	// create without email.
	out = callMCPToolOK(t, f, "create_person", map[string]any{"name": "NoMail"})
	if out["name"] != "NoMail" || out["email"] != "" {
		t.Errorf("create_person without email = %+v", out)
	}

	// Validation and conflicts.
	callMCPToolErr(t, f, "create_person", map[string]any{"name": ""}, "name is required")
	callMCPToolErr(t, f, "create_person", map[string]any{"name": strings.Repeat("x", 101)}, "at most 100")
	callMCPToolErr(t, f, "create_person", map[string]any{"name": "BadEmail", "email": "not-an-email"}, "email is invalid")
	callMCPToolErr(t, f, "create_person", map[string]any{"name": "Dana"}, "already exists")
	callMCPToolErr(t, f, "create_person", map[string]any{"name": "Extra", "unknown": true}, "unknown field")
	callMCPToolErr(t, f, "create_person", map[string]any{}, "name is required")

	// update_person replaces name and email (empty clears, matching REST).
	out = callMCPToolOK(t, f, "update_person", map[string]any{"id": danaID, "name": "Dana Updated", "email": "new@example.com"})
	if out["name"] != "Dana Updated" || out["email"] != "new@example.com" {
		t.Errorf("update_person = %+v", out)
	}
	out = callMCPToolOK(t, f, "update_person", map[string]any{"id": danaID, "name": "Dana Only"})
	if out["name"] != "Dana Only" || out["email"] != "" {
		t.Errorf("update_person email clear = %+v", out)
	}
	callMCPToolErr(t, f, "update_person", map[string]any{"id": danaID, "name": "Bob"}, "already exists")
	callMCPToolErr(t, f, "update_person", map[string]any{"id": 99999, "name": "Ghost"}, "not found")
	callMCPToolErr(t, f, "update_person", map[string]any{"id": 0, "name": "Zero"}, "at least 1")
	callMCPToolErr(t, f, "update_person", map[string]any{"id": danaID, "name": ""}, "name is required")
	callMCPToolErr(t, f, "update_person", map[string]any{"id": "bad", "name": "X"}, "invalid tool arguments")
	callMCPToolErr(t, f, "update_person", map[string]any{"id": danaID, "name": "X", "email": "bad"}, "email is invalid")

	// delete_person validation and not found.
	callMCPToolErr(t, f, "delete_person", map[string]any{"id": 0}, "at least 1")
	callMCPToolErr(t, f, "delete_person", map[string]any{"id": 99999}, "not found")
	callMCPToolErr(t, f, "delete_person", map[string]any{"id": danaID, "extra": 1}, "unknown field")

	// delete_person cascades team membership and scores.
	out = callMCPToolOK(t, f, "delete_person", map[string]any{"id": danaID})
	if out["deleted"] != true || int64(mcpNum(out["id"])) != danaID {
		t.Errorf("delete_person = %+v", out)
	}
	before := len(f.scores())
	if before != 4 {
		t.Fatalf("fixture score count = %d, want 4", before)
	}
	callMCPToolOK(t, f, "delete_person", map[string]any{"id": f.bob})
	if got := len(f.scores()); got != 3 {
		t.Errorf("after deleting Bob: scores=%d, want 3", got)
	}
	teams := mcpSlice(t, f.stateSnapshot()["teams"])
	if len(teams) != 1 {
		t.Fatalf("teams after deleting Bob = %+v", teams)
	}
	if ids := mcpInt64s(t, teams[0]["memberIds"]); len(ids) != 1 || ids[0] != f.alice {
		t.Errorf("team memberIds after deleting Bob = %v, want [%d]", ids, f.alice)
	}
	callMCPToolOK(t, f, "delete_person", map[string]any{"id": f.charlie})
	if got := len(f.scores()); got != 2 {
		t.Errorf("after deleting Charlie: scores=%d, want 2", got)
	}
}

func TestMCPWriteTeams(t *testing.T) {
	f := newMCPFixture(t)

	out := callMCPToolOK(t, f, "create_team", map[string]any{
		"name":      "  The Blues  ",
		"memberIds": []int64{f.bob, f.alice, f.bob},
	})
	if out["name"] != "The Blues" {
		t.Errorf("create_team name = %v", out["name"])
	}
	teamID := int64(mcpNum(out["id"]))
	if teamID <= 0 {
		t.Fatalf("create_team id = %v", out["id"])
	}
	ids := mcpInt64s(t, out["memberIds"])
	if len(ids) != 2 || ids[0] != f.alice || ids[1] != f.bob {
		t.Errorf("create_team members = %v, want sorted unique [%d %d]", ids, f.alice, f.bob)
	}

	// Empty member list is valid and omitted memberIds yields empty members.
	out = callMCPToolOK(t, f, "create_team", map[string]any{"name": "Solo"})
	if got := mcpInt64s(t, out["memberIds"]); len(got) != 0 {
		t.Errorf("create_team without members = %v, want empty", got)
	}

	callMCPToolErr(t, f, "create_team", map[string]any{"name": ""}, "name is required")
	callMCPToolErr(t, f, "create_team", map[string]any{"name": "The Blues"}, "already exists")
	callMCPToolErr(t, f, "create_team", map[string]any{"name": "Ghosts", "memberIds": []int64{99999}}, "person 99999 not found")
	callMCPToolErr(t, f, "create_team", map[string]any{"name": "Extra", "extra": 1}, "unknown field")

	// update_team: rename preserves members.
	out = callMCPToolOK(t, f, "update_team", map[string]any{"id": teamID, "name": "Blue Crew"})
	if out["name"] != "Blue Crew" {
		t.Errorf("update_team name = %v", out["name"])
	}
	if got := mcpInt64s(t, out["memberIds"]); len(got) != 2 {
		t.Errorf("update_team rename changed members: %v", got)
	}
	// Explicit null name leaves the name unchanged, memberIds [] clears members.
	out = callMCPToolOK(t, f, "update_team", map[string]any{"id": teamID, "name": nil, "memberIds": []int64{}})
	if out["name"] != "Blue Crew" {
		t.Errorf("update_team null name = %v, want Blue Crew", out["name"])
	}
	if got := mcpInt64s(t, out["memberIds"]); len(got) != 0 {
		t.Errorf("update_team clear members = %v, want empty", got)
	}
	// Replace members.
	out = callMCPToolOK(t, f, "update_team", map[string]any{"id": teamID, "memberIds": []int64{f.charlie}})
	if got := mcpInt64s(t, out["memberIds"]); len(got) != 1 || got[0] != f.charlie {
		t.Errorf("update_team replace members = %v, want [%d]", got, f.charlie)
	}
	callMCPToolErr(t, f, "update_team", map[string]any{"id": teamID, "name": "The Reds"}, "already exists")
	callMCPToolErr(t, f, "update_team", map[string]any{"id": teamID, "name": ""}, "name is required")
	callMCPToolErr(t, f, "update_team", map[string]any{"id": 99999, "name": "Nope"}, "not found")
	callMCPToolErr(t, f, "update_team", map[string]any{"id": 0, "name": "Zero"}, "at least 1")
	callMCPToolErr(t, f, "update_team", map[string]any{"id": teamID, "memberIds": []int64{99999}}, "person 99999 not found")

	// delete_team cascades team membership and team scores.
	if got := len(f.scores()); got != 4 {
		t.Fatalf("fixture scores = %d, want 4", got)
	}
	out = callMCPToolOK(t, f, "delete_team", map[string]any{"id": f.teamID})
	if out["deleted"] != true || int64(mcpNum(out["id"])) != f.teamID {
		t.Errorf("delete_team = %+v", out)
	}
	if got := len(f.scores()); got != 3 {
		t.Errorf("after deleting team: scores=%d, want 3", got)
	}
	for _, sc := range f.scores() {
		if sc.TeamID != nil && *sc.TeamID == f.teamID {
			t.Errorf("score for deleted team remains: %+v", sc)
		}
	}
	callMCPToolErr(t, f, "delete_team", map[string]any{"id": f.teamID}, "not found")
	callMCPToolErr(t, f, "delete_team", map[string]any{"id": 0}, "at least 1")
	callMCPToolErr(t, f, "delete_team", map[string]any{"id": teamID, "extra": 1}, "unknown field")
}

func TestMCPWriteEpisodes(t *testing.T) {
	f := newMCPFixture(t)

	// create_episode explicit values and trimming.
	out := callMCPToolOK(t, f, "create_episode", map[string]any{
		"number":   3,
		"name":     "  Special  ",
		"playedOn": "2026-02-01",
	})
	if mcpNum(out["id"]) <= 0 || mcpNum(out["number"]) != 3 || out["name"] != "Special" || out["playedOn"] != "2026-02-01" {
		t.Fatalf("create_episode = %+v", out)
	}
	if tasks, ok := out["tasks"].([]any); !ok || len(tasks) != 0 {
		t.Errorf("create_episode tasks = %v, want []", out["tasks"])
	}

	// Auto number and nullable playedOn variants.
	out = callMCPToolOK(t, f, "create_episode", map[string]any{"name": "Auto"})
	if mcpNum(out["number"]) != 4 {
		t.Errorf("auto episode number = %v, want 4", out["number"])
	}
	if v, ok := out["playedOn"]; !ok || v != nil {
		t.Errorf("auto episode playedOn = %v (present=%v), want null", v, ok)
	}
	for _, args := range []map[string]any{
		{"name": "NullDate", "playedOn": nil},
		{"name": "EmptyDate", "playedOn": ""},
	} {
		out = callMCPToolOK(t, f, "create_episode", args)
		if out["playedOn"] != nil {
			t.Errorf("create_episode %v playedOn = %v, want null", args, out["playedOn"])
		}
	}

	callMCPToolErr(t, f, "create_episode", map[string]any{"name": "BadDate", "playedOn": "02/01/2026"}, "YYYY-MM-DD")
	callMCPToolErr(t, f, "create_episode", map[string]any{"name": "BadDate", "playedOn": "2026-13-40"}, "YYYY-MM-DD")
	callMCPToolErr(t, f, "create_episode", map[string]any{"name": ""}, "name is required")
	callMCPToolErr(t, f, "create_episode", map[string]any{"name": strings.Repeat("e", 201)}, "at most 200")
	callMCPToolErr(t, f, "create_episode", map[string]any{"name": "Extra", "extra": 1}, "unknown field")

	// update_episode tri-state playedOn: omit keeps, null clears, string sets.
	out = callMCPToolOK(t, f, "update_episode", map[string]any{"id": f.ep1, "name": "Pilot Renamed"})
	if out["name"] != "Pilot Renamed" || out["playedOn"] != "2026-01-05" || mcpNum(out["number"]) != 1 {
		t.Errorf("update_episode partial = %+v", out)
	}
	if got := len(mcpSlice(t, out["tasks"])); got != 2 {
		t.Errorf("update_episode tasks = %d, want 2", got)
	}
	out = callMCPToolOK(t, f, "update_episode", map[string]any{"id": f.ep1, "playedOn": nil})
	if out["playedOn"] != nil {
		t.Errorf("update_episode null playedOn = %v, want null", out["playedOn"])
	}
	out = callMCPToolOK(t, f, "update_episode", map[string]any{"id": f.ep1, "playedOn": "2026-03-04"})
	if out["playedOn"] != "2026-03-04" {
		t.Errorf("update_episode set playedOn = %v", out["playedOn"])
	}
	out = callMCPToolOK(t, f, "update_episode", map[string]any{"id": f.ep1, "number": 7})
	if mcpNum(out["number"]) != 7 || out["playedOn"] != "2026-03-04" {
		t.Errorf("update_episode number-only = %+v", out)
	}
	out = callMCPToolOK(t, f, "update_episode", map[string]any{"id": f.ep1, "playedOn": ""})
	if out["playedOn"] != nil {
		t.Errorf("update_episode empty playedOn = %v, want null", out["playedOn"])
	}

	callMCPToolErr(t, f, "update_episode", map[string]any{"id": f.ep1, "playedOn": "not-a-date"}, "YYYY-MM-DD")
	callMCPToolErr(t, f, "update_episode", map[string]any{"id": f.ep1, "name": ""}, "name is required")
	callMCPToolErr(t, f, "update_episode", map[string]any{"id": 99999, "name": "Ghost"}, "not found")
	callMCPToolErr(t, f, "update_episode", map[string]any{"id": 0, "name": "Zero"}, "at least 1")
	callMCPToolErr(t, f, "update_episode", map[string]any{"id": f.ep1, "extra": true}, "unknown field")

	// Failed update rolls back earlier fields in the same call.
	callMCPToolErr(t, f, "update_episode", map[string]any{"id": f.ep1, "number": 99, "name": ""}, "name is required")
	for _, ep := range mcpSlice(t, f.stateSnapshot()["episodes"]) {
		if int64(mcpNum(ep["id"])) == f.ep1 && mcpNum(ep["number"]) != 7 {
			t.Errorf("failed update_episode partially changed number: %v", ep["number"])
		}
	}

	// delete_episode cascades tasks and scores.
	out = callMCPToolOK(t, f, "delete_episode", map[string]any{"id": f.ep1})
	if out["deleted"] != true || int64(mcpNum(out["id"])) != f.ep1 {
		t.Errorf("delete_episode = %+v", out)
	}
	st := f.stateSnapshot()
	if got := len(mcpSlice(t, st["episodes"])); got != 5 {
		t.Errorf("episodes after delete ep1 = %d, want 5", got)
	}
	if got := len(mcpSlice(t, st["scores"])); got != 1 {
		t.Errorf("scores after delete ep1 = %d, want 1", got)
	}
	scores := f.scores()
	if len(scores) != 1 || scores[0].EpisodeID != f.ep2 || mcpNum(*scores[0].PersonID) != mcpNum(f.bob) {
		t.Errorf("remaining scores after delete ep1 = %+v", scores)
	}
	remainingEpisodes := mcpSlice(t, st["episodes"])
	if got := len(mcpSlice(t, remainingEpisodes[0]["tasks"])); got != 1 {
		t.Errorf("first remaining episode tasks = %d, want 1", got)
	}
	callMCPToolErr(t, f, "delete_episode", map[string]any{"id": f.ep1}, "not found")
	callMCPToolErr(t, f, "delete_episode", map[string]any{"id": 0}, "at least 1")
	callMCPToolErr(t, f, "delete_episode", map[string]any{"id": f.ep2, "extra": 1}, "unknown field")
}

func TestMCPWriteTasks(t *testing.T) {
	f := newMCPFixture(t)

	out := callMCPToolOK(t, f, "create_task", map[string]any{"episodeId": f.ep2, "title": "  New Task  "})
	if mcpNum(out["id"]) <= 0 || int64(mcpNum(out["episodeId"])) != f.ep2 || out["title"] != "New Task" {
		t.Fatalf("create_task = %+v", out)
	}
	callMCPToolErr(t, f, "create_task", map[string]any{"episodeId": f.ep2, "title": ""}, "title is required")
	callMCPToolErr(t, f, "create_task", map[string]any{"episodeId": f.ep2, "title": strings.Repeat("t", 201)}, "at most 200")
	callMCPToolErr(t, f, "create_task", map[string]any{"episodeId": 99999, "title": "Ghost"}, "episode not found")
	callMCPToolErr(t, f, "create_task", map[string]any{"episodeId": 0, "title": "Zero"}, "at least 1")
	callMCPToolErr(t, f, "create_task", map[string]any{"episodeId": f.ep2, "title": "X", "extra": 1}, "unknown field")

	// delete_task cascades only that task's scores.
	if got := len(f.scores()); got != 4 {
		t.Fatalf("fixture scores = %d, want 4", got)
	}
	out = callMCPToolOK(t, f, "delete_task", map[string]any{"id": f.task1})
	if out["deleted"] != true || int64(mcpNum(out["id"])) != f.task1 {
		t.Errorf("delete_task = %+v", out)
	}
	scores := f.scores()
	if len(scores) != 2 {
		t.Errorf("scores after delete task1 = %d, want 2", len(scores))
	}
	for _, sc := range scores {
		if sc.TaskID != nil && *sc.TaskID == f.task1 {
			t.Errorf("score for deleted task remains: %+v", sc)
		}
	}
	callMCPToolErr(t, f, "delete_task", map[string]any{"id": f.task1}, "not found")
	callMCPToolErr(t, f, "delete_task", map[string]any{"id": 0}, "at least 1")
	callMCPToolErr(t, f, "delete_task", map[string]any{"id": f.task2, "extra": 1}, "unknown field")
}

func TestMCPWriteScoresCreate(t *testing.T) {
	f := newMCPFixture(t)

	out := callMCPToolOK(t, f, "create_scores", map[string]any{
		"entries": []map[string]any{
			{"episodeId": f.ep2, "taskId": f.task3, "personId": f.charlie, "points": 6},
			{"episodeId": f.ep2, "taskId": f.task3, "personId": f.charlie, "points": 1},
			{"episodeId": f.ep2, "personId": f.alice, "points": -2},
			{"episodeId": f.ep2, "teamId": f.teamID, "points": 2},
		},
	})
	if mcpNum(out["created"]) != 4 {
		t.Fatalf("create_scores = %+v, want created 4", out)
	}
	if got := len(f.scores()); got != 8 {
		t.Errorf("scores after create = %d, want 8", got)
	}

	// Validation errors leave scores unchanged.
	before := len(f.scores())
	for _, tc := range []struct {
		name  string
		entry map[string]any
		want  string
	}{
		{"both subject kinds", map[string]any{"episodeId": f.ep2, "personId": f.alice, "teamId": f.teamID, "points": 1}, "exactly one"},
		{"no subject kind", map[string]any{"episodeId": f.ep2, "points": 1}, "exactly one"},
		{"missing episode", map[string]any{"episodeId": 99999, "personId": f.alice, "points": 1}, "episode not found"},
		{"missing task", map[string]any{"episodeId": f.ep2, "taskId": 99999, "personId": f.alice, "points": 1}, "task not found"},
		{"wrong episode task", map[string]any{"episodeId": f.ep1, "taskId": f.task3, "personId": f.alice, "points": 1}, "task does not belong to episode"},
		{"missing person", map[string]any{"episodeId": f.ep2, "personId": 99999, "points": 1}, "person not found"},
		{"missing team", map[string]any{"episodeId": f.ep2, "teamId": 99999, "points": 1}, "team not found"},
	} {
		callMCPToolErr(t, f, "create_scores", map[string]any{"entries": []map[string]any{tc.entry}}, tc.want)
	}
	callMCPToolErr(t, f, "create_scores", map[string]any{
		"entries": []map[string]any{
			{"episodeId": f.ep2, "personId": f.alice, "points": 3},
			{"episodeId": f.ep2, "personId": f.alice, "points": 3},
		},
	}, "duplicate score entry")
	// Atomic: a valid entry before an invalid one must not be stored.
	callMCPToolErr(t, f, "create_scores", map[string]any{
		"entries": []map[string]any{
			{"episodeId": f.ep2, "personId": f.alice, "points": 9},
			{"episodeId": f.ep2, "personId": 99999, "points": 9},
		},
	}, "person not found")
	if got := len(f.scores()); got != before {
		t.Errorf("failed create_scores changed score count: got %d, want %d", got, before)
	}

	callMCPToolErr(t, f, "create_scores", map[string]any{}, "entries is required")
	callMCPToolErr(t, f, "create_scores", map[string]any{"entries": nil}, "entries is required")
	callMCPToolErr(t, f, "create_scores", map[string]any{"entries": []map[string]any{{"episodeId": f.ep2, "personId": f.alice, "points": 1, "extra": true}}}, "unknown field")
	callMCPToolErr(t, f, "create_scores", map[string]any{"entries": []map[string]any{{"episodeId": f.ep2, "personId": f.alice, "points": "five"}}}, "invalid tool arguments")

	// Successful create is journaled and can be undone.
	if _, err := f.st.Undo(context.Background()); err != nil {
		t.Fatalf("undo create_scores: %v", err)
	}
	if got := len(f.scores()); got != 4 {
		t.Errorf("scores after undo = %d, want 4", got)
	}
}

func TestMCPWriteScoresReplaceEpisode(t *testing.T) {
	f := newMCPFixture(t)

	// Add a task2 score that must survive a task1-scoped replacement.
	out := callMCPToolOK(t, f, "create_scores", map[string]any{
		"entries": []map[string]any{{"episodeId": f.ep1, "taskId": f.task2, "personId": f.alice, "points": 3}},
	})
	if mcpNum(out["created"]) != 1 {
		t.Fatalf("setup task2 score = %+v", out)
	}

	// Entries without episodeId are scoped to the outer episode. A taskId omitted
	// means an episode-level score, while task1 replaces only task1's scores.
	out = callMCPToolOK(t, f, "replace_episode_scores", map[string]any{
		"episodeId": f.ep1,
		"entries": []map[string]any{
			{"taskId": f.task1, "personId": f.alice, "points": 10},
			{"personId": f.bob, "points": 1},
		},
	})
	if mcpNum(out["created"]) != 2 {
		t.Fatalf("replace_episode_scores = %+v", out)
	}

	var ep1 []store.Score
	for _, sc := range f.scores() {
		if sc.EpisodeID == f.ep1 {
			ep1 = append(ep1, sc)
		}
	}
	// task2 alice 3 preserved; task1 alice 10; episode-level bob 1. Old
	// task1 team 3 and episode-level charlie 2 were replaced.
	if len(ep1) != 3 {
		t.Fatalf("ep1 scores after replace = %+v, want 3 rows", ep1)
	}
	sawTask2, sawTask1, sawNil := false, false, false
	for _, sc := range ep1 {
		switch {
		case sc.TaskID != nil && *sc.TaskID == f.task2:
			sawTask2 = sc.Points == 3 && sc.PersonID != nil && *sc.PersonID == f.alice
		case sc.TaskID != nil && *sc.TaskID == f.task1:
			sawTask1 = sc.Points == 10 && sc.PersonID != nil && *sc.PersonID == f.alice
		case sc.TaskID == nil:
			sawNil = sc.Points == 1 && sc.PersonID != nil && *sc.PersonID == f.bob
		}
	}
	if !sawTask2 || !sawTask1 || !sawNil {
		t.Errorf("replace_episode_scores scopes wrong: task2=%v task1=%v nil=%v rows=%+v", sawTask2, sawTask1, sawNil, ep1)
	}
	// Episode 2 score untouched.
	ep2Count := 0
	for _, sc := range f.scores() {
		if sc.EpisodeID == f.ep2 {
			ep2Count++
		}
	}
	if ep2Count != 1 {
		t.Errorf("ep2 scores after ep1 replace = %d, want 1", ep2Count)
	}

	// Entry episodeId that matches is accepted; mismatch is rejected.
	out = callMCPToolOK(t, f, "replace_episode_scores", map[string]any{
		"episodeId": f.ep1,
		"entries":   []map[string]any{{"episodeId": f.ep1, "taskId": f.task1, "personId": f.alice, "points": 11}},
	})
	if mcpNum(out["created"]) != 1 {
		t.Fatalf("replace matching episodeId = %+v", out)
	}
	callMCPToolErr(t, f, "replace_episode_scores", map[string]any{
		"episodeId": f.ep1,
		"entries":   []map[string]any{{"episodeId": f.ep2, "personId": f.alice, "points": 1}},
	}, "does not match episode")

	// Duplicate scopes are rejected atomically.
	before := len(f.scores())
	callMCPToolErr(t, f, "replace_episode_scores", map[string]any{
		"episodeId": f.ep1,
		"entries": []map[string]any{
			{"personId": f.alice, "points": 1},
			{"personId": f.alice, "points": 2},
		},
	}, "duplicate score")
	if got := len(f.scores()); got != before {
		t.Errorf("failed replace changed scores: %d, want %d", got, before)
	}
	callMCPToolErr(t, f, "replace_episode_scores", map[string]any{"episodeId": 99999, "entries": []map[string]any{}}, "episode not found")
	callMCPToolErr(t, f, "replace_episode_scores", map[string]any{"episodeId": 0, "entries": []map[string]any{}}, "at least 1")
	callMCPToolErr(t, f, "replace_episode_scores", map[string]any{"episodeId": f.ep1}, "entries is required")
	callMCPToolErr(t, f, "replace_episode_scores", map[string]any{"episodeId": f.ep1, "entries": []map[string]any{{"personId": f.alice, "points": 1, "extra": 1}}}, "unknown field")

	// Empty entries clear every score for the episode, leaving other episodes.
	out = callMCPToolOK(t, f, "replace_episode_scores", map[string]any{
		"episodeId": f.ep1,
		"entries":   []map[string]any{},
	})
	if mcpNum(out["created"]) != 0 {
		t.Errorf("replace episode empty entries = %+v, want created 0", out)
	}
	for _, sc := range f.scores() {
		if sc.EpisodeID == f.ep1 {
			t.Errorf("ep1 score survived empty replace: %+v", sc)
		}
	}
	if got := len(f.scores()); got != 1 {
		t.Errorf("scores after clearing ep1 = %d, want 1 (ep2 only)", got)
	}

	// Replacement is journaled and undo restores the previous ep1 snapshot.
	if _, err := f.st.Undo(context.Background()); err != nil {
		t.Fatalf("undo replace_episode_scores: %v", err)
	}
	restored := 0
	for _, sc := range f.scores() {
		if sc.EpisodeID == f.ep1 {
			restored++
		}
	}
	if restored == 0 {
		t.Error("undo did not restore ep1 scores")
	}
}

func TestMCPWriteScoresReplaceTask(t *testing.T) {
	f := newMCPFixture(t)

	// Entries referencing another episode/task are still scoped to task1 by the
	// store, matching REST semantics.
	out := callMCPToolOK(t, f, "replace_task_scores", map[string]any{
		"taskId": f.task1,
		"entries": []map[string]any{
			{"episodeId": f.ep2, "taskId": f.task3, "personId": f.alice, "points": 10},
			{"teamId": f.teamID, "points": 2},
		},
	})
	if mcpNum(out["created"]) != 2 {
		t.Fatalf("replace_task_scores = %+v", out)
	}
	task1Rows := 0
	sawAlice, sawTeam := false, false
	others := 0
	for _, sc := range f.scores() {
		if sc.TaskID != nil && *sc.TaskID == f.task1 {
			task1Rows++
			if sc.EpisodeID != f.ep1 {
				t.Errorf("task1 score has episode %d, want %d", sc.EpisodeID, f.ep1)
			}
			if sc.PersonID != nil && *sc.PersonID == f.alice && sc.Points == 10 {
				sawAlice = true
			}
			if sc.TeamID != nil && *sc.TeamID == f.teamID && sc.Points == 2 {
				sawTeam = true
			}
			continue
		}
		others++
	}
	if task1Rows != 2 || !sawAlice || !sawTeam {
		t.Errorf("task1 scores after replace: rows=%d alice=%v team=%v all=%+v", task1Rows, sawAlice, sawTeam, f.scores())
	}
	// Episode-level charlie 2 and ep2 bob 4 must remain (2 other rows).
	if others != 2 {
		t.Errorf("non-task1 score rows = %d, want 2", others)
	}
	for _, sc := range f.scores() {
		if sc.TaskID == nil && sc.PersonID != nil && *sc.PersonID == f.charlie && sc.Points == 2 {
			goto charlieOK
		}
	}
	t.Error("episode-level score was disturbed by replace_task_scores")
charlieOK:

	// Duplicate scopes rejected atomically.
	before := len(f.scores())
	callMCPToolErr(t, f, "replace_task_scores", map[string]any{
		"taskId": f.task1,
		"entries": []map[string]any{
			{"personId": f.alice, "points": 1},
			{"personId": f.alice, "points": 2},
		},
	}, "duplicate score")
	if got := len(f.scores()); got != before {
		t.Errorf("failed replace_task_scores changed scores: %d, want %d", got, before)
	}
	callMCPToolErr(t, f, "replace_task_scores", map[string]any{"taskId": 99999, "entries": []map[string]any{}}, "not found")
	callMCPToolErr(t, f, "replace_task_scores", map[string]any{"taskId": 0, "entries": []map[string]any{}}, "at least 1")
	callMCPToolErr(t, f, "replace_task_scores", map[string]any{"taskId": f.task1}, "entries is required")
	callMCPToolErr(t, f, "replace_task_scores", map[string]any{"taskId": f.task1, "entries": []map[string]any{{"personId": 99999, "points": 1}}}, "person not found")
	callMCPToolErr(t, f, "replace_task_scores", map[string]any{"taskId": f.task1, "entries": []map[string]any{{"personId": f.alice, "points": 1, "extra": 1}}}, "unknown field")

	// Empty entries clear every score for the task only.
	out = callMCPToolOK(t, f, "replace_task_scores", map[string]any{
		"taskId":  f.task1,
		"entries": []map[string]any{},
	})
	if mcpNum(out["created"]) != 0 {
		t.Errorf("replace task empty entries = %+v", out)
	}
	for _, sc := range f.scores() {
		if sc.TaskID != nil && *sc.TaskID == f.task1 {
			t.Errorf("task1 score survived empty replace: %+v", sc)
		}
	}
	if got := len(f.scores()); got != 2 {
		t.Errorf("scores after clearing task1 = %d, want 2", got)
	}
}

func TestMCPWriteDeleteScoreAndTiebreak(t *testing.T) {
	f := newMCPFixture(t)

	scores := f.scores()
	if len(scores) != 4 {
		t.Fatalf("fixture scores = %d, want 4", len(scores))
	}
	victim := scores[0]

	out := callMCPToolOK(t, f, "delete_score", map[string]any{"id": victim.ID})
	if out["deleted"] != true || int64(mcpNum(out["id"])) != victim.ID {
		t.Errorf("delete_score = %+v", out)
	}
	if got := len(f.scores()); got != 3 {
		t.Errorf("scores after delete = %d, want 3", got)
	}
	for _, sc := range f.scores() {
		if sc.ID == victim.ID {
			t.Errorf("deleted score still present: %+v", sc)
		}
	}
	// Journaled for undo: original row (including id) returns.
	if _, err := f.st.Undo(context.Background()); err != nil {
		t.Fatalf("undo delete_score: %v", err)
	}
	restored := false
	for _, sc := range f.scores() {
		if sc.ID == victim.ID && sc.EpisodeID == victim.EpisodeID && sc.Points == victim.Points {
			restored = true
		}
	}
	if !restored {
		t.Errorf("undo did not restore deleted score %+v", victim)
	}

	callMCPToolErr(t, f, "delete_score", map[string]any{"id": victim.ID + 1000}, "not found")
	callMCPToolErr(t, f, "delete_score", map[string]any{"id": 0}, "at least 1")
	callMCPToolErr(t, f, "delete_score", map[string]any{"id": victim.ID, "extra": 1}, "unknown field")
	callMCPToolErr(t, f, "delete_score", map[string]any{"id": "bad"}, "invalid tool arguments")

	// Ranking tie-break setting.
	out = callMCPToolOK(t, f, "set_ranking_tiebreak", map[string]any{"tieBreak": "name"})
	if out["tieBreak"] != "name" {
		t.Errorf("set_ranking_tiebreak = %+v", out)
	}
	ranking, err := f.st.GetRankingSettings(context.Background())
	if err != nil {
		t.Fatalf("get ranking: %v", err)
	}
	if ranking.TieBreak != "name" {
		t.Errorf("stored tieBreak = %q, want name", ranking.TieBreak)
	}
	out = callMCPToolOK(t, f, "set_ranking_tiebreak", map[string]any{"tieBreak": "wins"})
	if out["tieBreak"] != "wins" {
		t.Errorf("set_ranking_tiebreak wins = %+v", out)
	}
	callMCPToolErr(t, f, "set_ranking_tiebreak", map[string]any{"tieBreak": "random"}, `must be "wins" or "name"`)
	callMCPToolErr(t, f, "set_ranking_tiebreak", map[string]any{}, `must be "wins" or "name"`)
	callMCPToolErr(t, f, "set_ranking_tiebreak", map[string]any{"tieBreak": "name", "extra": true}, "unknown field")
}
