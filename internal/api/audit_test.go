package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"taskmaster/internal/store"
)

type auditResponse struct {
	Entries []store.AuditEntry `json:"entries"`
	Total   int                `json:"total"`
	Limit   int                `json:"limit"`
	Offset  int                `json:"offset"`
}

func (e *env) auditEntries(t *testing.T, filter store.AuditFilter) []store.AuditEntry {
	t.Helper()
	entries, _, err := e.st.ListAudit(t.Context(), filter)
	if err != nil {
		t.Fatalf("list audit: %v", err)
	}
	return entries
}

func (e *env) getAudit(t *testing.T, query string) (int, auditResponse, []byte) {
	t.Helper()
	status, data := e.requestAs("GET", "/api/admin/audit?"+query, nil, e.auth)
	var out auditResponse
	if status == http.StatusOK {
		if err := json.Unmarshal(data, &out); err != nil {
			t.Fatalf("decode audit response: %v (%s)", err, data)
		}
	}
	return status, out, data
}

func TestAuditBusinessMutationActorIPEntityMetadata(t *testing.T) {
	e := newEnv(t)
	e.login()

	status, data, _ := e.request("POST", "/api/admin/people", map[string]string{"name": "Alice", "email": "alice@example.com"})
	if status != http.StatusCreated {
		t.Fatalf("create person status = %d body %s", status, data)
	}
	person := decodeBody[store.Person](t, data)

	entries := e.auditEntries(t, store.AuditFilter{Action: "person.create"})
	if len(entries) != 1 {
		t.Fatalf("person.create entries = %d, want 1", len(entries))
	}
	got := entries[0]
	if got.ActorType != "admin" || got.ActorID != "admin" || got.ActorUsername != "admin" || got.ActorRole != "admin" {
		t.Errorf("actor = %s/%s/%s/%s", got.ActorType, got.ActorID, got.ActorUsername, got.ActorRole)
	}
	if got.AuthMethod != "loopback" && got.AuthMethod != "password" {
		t.Errorf("auth method = %q", got.AuthMethod)
	}
	if got.IP != "127.0.0.1" {
		t.Errorf("ip = %q, want 127.0.0.1", got.IP)
	}
	if got.UserAgent == "" {
		t.Error("user agent is empty")
	}
	if got.EntityType != "person" || got.EntityID != fmt.Sprint(person.ID) {
		t.Errorf("entity = %s #%s, want person #%d", got.EntityType, got.EntityID, person.ID)
	}
	if got.Outcome != "success" || got.Status != "success" || got.HTTPStatus != http.StatusCreated {
		t.Errorf("status = %s/%s http=%d", got.Outcome, got.Status, got.HTTPStatus)
	}
	if !strings.Contains(got.Summary, "admin created person") || !strings.Contains(got.Summary, "Alice") {
		t.Errorf("summary = %q", got.Summary)
	}
	var meta map[string]any
	if err := json.Unmarshal(got.Metadata, &meta); err != nil {
		t.Fatalf("metadata: %v (%s)", err, got.Metadata)
	}
	if meta["name"] != "Alice" || meta["email"] != "alice@example.com" {
		t.Errorf("metadata = %v", meta)
	}

	// Conflict failure is audited with outcome failure and no double generic row.
	status, _, _ = e.request("POST", "/api/admin/people", map[string]string{"name": "Alice"})
	if status != http.StatusConflict {
		t.Fatalf("duplicate person status = %d", status)
	}
	all := e.auditEntries(t, store.AuditFilter{Action: "person.create"})
	if len(all) != 2 {
		t.Fatalf("person.create entries after failure = %d, want 2", len(all))
	}
	if all[0].Outcome != "failure" || all[0].HTTPStatus != http.StatusConflict {
		t.Errorf("failed entry = outcome %s http %d", all[0].Outcome, all[0].HTTPStatus)
	}
	if !strings.Contains(all[0].Summary, "failed") {
		t.Errorf("failed summary = %q", all[0].Summary)
	}

	// No generic fallback duplicate for the successful mutation.
	generic := e.auditEntries(t, store.AuditFilter{Action: "http.post./api/admin/people"})
	if len(generic) != 0 {
		t.Errorf("unexpected generic fallback entries: %+v", generic)
	}
}

func TestAuditScoresImportReplaceUndoAndAdminActions(t *testing.T) {
	e := newEnv(t)
	e.login()

	status, data, _ := e.request("POST", "/api/admin/people", map[string]string{"name": "Alice"})
	if status != http.StatusCreated {
		t.Fatalf("person: %d %s", status, data)
	}
	status, data, _ = e.request("POST", "/api/admin/episodes", map[string]any{"name": "One"})
	if status != http.StatusCreated {
		t.Fatalf("episode: %d %s", status, data)
	}
	ep := decodeBody[store.Episode](t, data)
	status, data, _ = e.request("POST", "/api/admin/tasks", map[string]any{"episodeId": ep.ID, "title": "Prize"})
	if status != http.StatusCreated {
		t.Fatalf("task: %d %s", status, data)
	}
	task := decodeBody[store.Task](t, data)
	_, peopleData, _ := e.request("GET", "/api/admin/people", nil)
	person := decodeBody[[]store.Person](t, peopleData)[0]

	status, data, _ = e.request("PUT", fmt.Sprintf("/api/admin/tasks/%d/scores", task.ID), map[string]any{
		"entries": []map[string]any{{"episodeId": ep.ID, "taskId": task.ID, "personId": person.ID, "points": 5}},
	})
	if status != http.StatusOK {
		t.Fatalf("replace task scores: %d %s", status, data)
	}
	entries := e.auditEntries(t, store.AuditFilter{Action: "score.replace_task"})
	if len(entries) != 1 || entries[0].EntityType != "task" || entries[0].EntityID != fmt.Sprint(task.ID) {
		t.Fatalf("replace task audit = %+v", entries)
	}
	var meta map[string]any
	if err := json.Unmarshal(entries[0].Metadata, &meta); err != nil || meta["count"] != float64(1) {
		t.Errorf("replace metadata = %s (%v)", entries[0].Metadata, err)
	}
	list, ok := meta["entries"].([]any)
	if !ok || len(list) != 1 || list[0].(map[string]any)["points"] != float64(5) {
		t.Errorf("replace entries metadata = %v", meta["entries"])
	}

	status, data, _ = e.request("POST", "/api/admin/scores/import", map[string]string{
		"csv": "person,episode,task,points\nAlice,1,Prize,3\n",
	})
	if status != http.StatusOK {
		t.Fatalf("import scores: %d %s", status, data)
	}
	entries = e.auditEntries(t, store.AuditFilter{Action: "score.import"})
	if len(entries) != 1 || !strings.Contains(entries[0].Summary, "imported 1 score") {
		t.Fatalf("score.import audit = %+v", entries)
	}
	meta = nil
	if err := json.Unmarshal(entries[0].Metadata, &meta); err != nil || meta["created"] != float64(1) || meta["skipped"] != float64(0) {
		t.Errorf("import metadata = %s (%v)", entries[0].Metadata, err)
	}

	status, data, _ = e.request("POST", "/api/admin/undo", nil)
	if status != http.StatusOK {
		t.Fatalf("undo: %d %s", status, data)
	}
	entries = e.auditEntries(t, store.AuditFilter{Action: "undo"})
	if len(entries) != 1 || entries[0].Outcome != "success" || entries[0].EntityType != "journal" {
		t.Fatalf("undo audit = %+v", entries)
	}

	status, data, _ = e.request("POST", "/api/admin/backups", nil)
	if status != http.StatusCreated {
		t.Fatalf("backup: %d %s", status, data)
	}
	entries = e.auditEntries(t, store.AuditFilter{Action: "backup.create"})
	if len(entries) != 1 || entries[0].EntityType != "backup" || entries[0].EntityID == "" {
		t.Fatalf("backup audit = %+v", entries)
	}

	status, data, _ = e.request("PUT", "/api/admin/ranking", map[string]string{"tieBreak": "name"})
	if status != http.StatusOK {
		t.Fatalf("ranking: %d %s", status, data)
	}
	entries = e.auditEntries(t, store.AuditFilter{Action: "ranking.tiebreak.update"})
	if len(entries) != 1 || !strings.Contains(string(entries[0].Metadata), `"tieBreak":"name"`) {
		t.Fatalf("ranking audit = %+v", entries)
	}
}

func TestAuditAuthEventsAndRedaction(t *testing.T) {
	e := newEnv(t)

	const badPassword = "wrong-secret-password"
	status, data, _ := e.request("POST", "/api/admin/login", map[string]string{"password": badPassword})
	if status != http.StatusUnauthorized {
		t.Fatalf("failed login status = %d body %s", status, data)
	}
	entries := e.auditEntries(t, store.AuditFilter{Action: "auth.login.failure"})
	if len(entries) != 1 {
		t.Fatalf("login failure entries = %d", len(entries))
	}
	if entries[0].Outcome != "failure" || entries[0].HTTPStatus != http.StatusUnauthorized {
		t.Errorf("login failure outcome/http = %s/%d", entries[0].Outcome, entries[0].HTTPStatus)
	}
	if entries[0].ActorUsername != "admin" || entries[0].AuthMethod != "password" {
		t.Errorf("login failure actor = %q method = %q", entries[0].ActorUsername, entries[0].AuthMethod)
	}
	if !strings.Contains(string(entries[0].Metadata), "invalid_password") {
		t.Errorf("login failure metadata = %s", entries[0].Metadata)
	}

	e.login()
	entries = e.auditEntries(t, store.AuditFilter{Action: "auth.login.success"})
	if len(entries) != 1 || entries[0].ActorUsername != "admin" || entries[0].AuthMethod != "password" || entries[0].Outcome != "success" {
		t.Fatalf("login success audit = %+v", entries)
	}

	const newPassword = "brand-new-secret-pw"
	status, data, _ = e.request("POST", "/api/admin/password", map[string]string{
		"currentPassword": "correct-horse", "newPassword": newPassword,
	})
	if status != http.StatusOK {
		t.Fatalf("change password: %d %s", status, data)
	}
	entries = e.auditEntries(t, store.AuditFilter{Action: "auth.password.change"})
	if len(entries) != 1 || entries[0].Outcome != "success" {
		t.Fatalf("password change audit = %+v", entries)
	}

	// Session check and logout are recorded too.
	status, _, _ = e.request("GET", "/api/admin/session", nil)
	if status != http.StatusOK {
		t.Fatalf("session status = %d", status)
	}
	entries = e.auditEntries(t, store.AuditFilter{Action: "auth.session"})
	if len(entries) != 1 || !strings.Contains(string(entries[0].Metadata), `"authenticated":true`) {
		t.Fatalf("session audit = %+v", entries)
	}
	status, _, _ = e.request("POST", "/api/admin/logout", nil)
	if status != http.StatusNoContent {
		t.Fatalf("logout status = %d", status)
	}
	entries = e.auditEntries(t, store.AuditFilter{Action: "auth.logout"})
	if len(entries) != 1 || entries[0].Outcome != "success" {
		t.Fatalf("logout audit = %+v", entries)
	}

	// A malformed mutation body must not leak its secret content into the
	// generic fallback audit record.
	e.auth = nil
	if err := e.st.SetAdminPasswordOverride(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
	e.login()
	req, err := http.NewRequest("POST", e.srv.URL+"/api/admin/people", bytes.NewBufferString(`{"secret":"top-secret-body"`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(e.auth)
	resp, err := e.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("malformed body status = %d", resp.StatusCode)
	}

	all, _, err := e.st.ListAudit(t.Context(), store.AuditFilter{Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	blob, _ := json.Marshal(all)
	text := string(blob)
	for _, secret := range []string{badPassword, "correct-horse", newPassword, "top-secret-body", "tm_session"} {
		if strings.Contains(text, secret) {
			t.Errorf("audit log leaked secret %q", secret)
		}
	}

	// Unauthorized mutating attempts are recorded as denied.
	e.auth = nil
	status, _ = e.requestAs("DELETE", "/api/admin/people/1", nil, nil)
	if status != http.StatusUnauthorized {
		t.Fatalf("unauthorized delete status = %d", status)
	}
	denied := e.auditEntries(t, store.AuditFilter{Status: "denied"})
	if len(denied) == 0 {
		t.Fatal("unexpected 401 was not audited")
	}
	last := denied[0]
	if last.ActorType != "anonymous" || last.HTTPStatus != http.StatusUnauthorized || last.EntityType != "person" || last.EntityID != "1" {
		t.Errorf("denied audit = %+v", last)
	}
	if !strings.HasPrefix(last.Action, "http.delete./api/admin/people") {
		t.Errorf("denied action = %q", last.Action)
	}
}

func TestAuditAPIRequiresAuthAndFilters(t *testing.T) {
	e := newEnv(t)

	status, _, _ := e.getAudit(t, "")
	if status != http.StatusUnauthorized {
		t.Fatalf("unauthenticated audit status = %d, want 401", status)
	}

	e.login()
	for _, name := range []string{"Alice", "Bob", "Cara"} {
		status, data, _ := e.request("POST", "/api/admin/people", map[string]string{"name": name})
		if status != http.StatusCreated {
			t.Fatalf("create %s: %d %s", name, status, data)
		}
	}

	status, all, raw := e.getAudit(t, "limit=2")
	if status != http.StatusOK {
		t.Fatalf("audit status = %d body %s", status, raw)
	}
	if all.Total < 4 || len(all.Entries) != 2 || all.Limit != 2 || all.Offset != 0 {
		t.Fatalf("paged audit = total %d len %d limit %d offset %d", all.Total, len(all.Entries), all.Limit, all.Offset)
	}
	if all.Entries[0].ID <= all.Entries[1].ID {
		t.Errorf("entries not newest first: %d then %d", all.Entries[0].ID, all.Entries[1].ID)
	}

	status, page2, _ := e.getAudit(t, "limit=2&offset=2")
	if status != http.StatusOK || len(page2.Entries) == 0 || page2.Entries[0].ID >= all.Entries[1].ID {
		t.Errorf("page2 = %d %+v", status, page2.Entries)
	}

	status, filtered, _ := e.getAudit(t, "actor=admin&action=person.create&entity_type=person&ip=127.0.0.1&status=success")
	if status != http.StatusOK || filtered.Total != 3 {
		t.Fatalf("filtered total = %d body %s", filtered.Total, raw)
	}
	for _, entry := range filtered.Entries {
		if entry.Action != "person.create" || entry.EntityType != "person" || entry.IP != "127.0.0.1" || entry.Outcome != "success" {
			t.Errorf("unexpected filtered entry %+v", entry)
		}
	}

	today := time.Now().UTC().Format("2006-01-02")
	status, ranged, _ := e.getAudit(t, "from="+today+"&to="+today+"&action=person.create")
	if status != http.StatusOK || ranged.Total != 3 {
		t.Errorf("date range total = %d, want 3", ranged.Total)
	}
	status, future, _ := e.getAudit(t, "from=2099-01-01")
	if status != http.StatusOK || future.Total != 0 {
		t.Errorf("future total = %d, want 0", future.Total)
	}
	status, _, _ = e.getAudit(t, "entity_id=99999")
	if status != http.StatusOK {
		t.Errorf("entity_id filter status = %d", status)
	}
	status, none, _ := e.getAudit(t, "entity_type=person&entity_id=99999")
	if status != http.StatusOK || none.Total != 0 {
		t.Errorf("entity_id filter total = %d, want 0", none.Total)
	}

	status, _, _ = e.getAudit(t, "limit=bad")
	if status != http.StatusBadRequest {
		t.Errorf("invalid limit status = %d, want 400", status)
	}
	status, _, _ = e.getAudit(t, "offset=-1")
	if status != http.StatusBadRequest {
		t.Errorf("invalid offset status = %d, want 400", status)
	}
}

func TestClientIPTrustedProxyHandling(t *testing.T) {
	req := httptest.NewRequest("POST", "/api/admin/login", nil)
	req.RemoteAddr = "198.51.100.7:1234"
	req.Header.Set("X-Forwarded-For", "203.0.113.5")

	untrusted := &Server{}
	if got := untrusted.clientIP(req); got != "198.51.100.7" {
		t.Errorf("untrusted proxy ip = %q, want 198.51.100.7", got)
	}

	trusted := &Server{trustedProxies: parseTrustedProxies("127.0.0.1, 10.0.0.0/8")}
	req.RemoteAddr = "127.0.0.1:1234"
	req.Header.Set("X-Forwarded-For", "203.0.113.5, 10.0.0.2")
	if got := trusted.clientIP(req); got != "203.0.113.5" {
		t.Errorf("trusted proxy ip = %q, want 203.0.113.5", got)
	}

	req.RemoteAddr = "198.51.100.7:1234"
	if got := trusted.clientIP(req); got != "198.51.100.7" {
		t.Errorf("non-proxy peer ip = %q, want 198.51.100.7", got)
	}
}

func TestAuditMCPWriteTool(t *testing.T) {
	t.Setenv("TASKMASTER_MCP_TOKEN", "mcp-secret-token")
	e := newEnv(t)

	body := map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{
			"name":      "create_person",
			"arguments": map[string]any{"name": "MCP Alice", "email": "mcp@example.com"},
		},
	}
	raw, _ := json.Marshal(body)
	req, err := http.NewRequest("POST", e.srv.URL+"/api/mcp", bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer mcp-secret-token")
	resp, err := e.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("mcp status = %d", resp.StatusCode)
	}

	entries := e.auditEntries(t, store.AuditFilter{Action: "person.create"})
	if len(entries) != 1 {
		t.Fatalf("mcp audit entries = %+v", entries)
	}
	got := entries[0]
	if got.ActorType != "api_token" || got.ActorUsername != "mcp-token" || got.AuthMethod != "api_token" {
		t.Errorf("mcp actor = %s/%s/%s", got.ActorType, got.ActorUsername, got.AuthMethod)
	}
	if got.EntityType != "person" || got.Outcome != "success" || got.IP != "127.0.0.1" {
		t.Errorf("mcp entry = %+v", got)
	}
	if strings.Contains(string(got.Metadata), "mcp-secret-token") {
		t.Errorf("mcp audit leaked bearer token: %s", got.Metadata)
	}
}
