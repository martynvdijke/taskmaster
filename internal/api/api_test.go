package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"taskmaster/internal/store"
)

type env struct {
	t      *testing.T
	srv    *httptest.Server
	client *http.Client
	auth   *http.Cookie
	st     *store.Store
}

func newEnv(t *testing.T) *env {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { st.Close() })

	web := fstest.MapFS{
		"index.html":    &fstest.MapFile{Data: []byte("<html><head></head><body>index</body></html>")},
		"admin.html":    &fstest.MapFile{Data: []byte("<html><head></head><body>admin</body></html>")},
		"assets/app.js": &fstest.MapFile{Data: []byte("console.log('hi')")},
	}
	srv := httptest.NewServer(New(st, "correct-horse", web).Handler())
	t.Cleanup(srv.Close)
	return &env{t: t, srv: srv, client: srv.Client(), st: st}
}

func (e *env) request(method, path string, body any) (int, []byte, []*http.Cookie) {
	e.t.Helper()
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			e.t.Fatalf("marshal body: %v", err)
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, e.srv.URL+path, rdr)
	if err != nil {
		e.t.Fatalf("new request: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if e.auth != nil {
		req.AddCookie(e.auth)
	}
	resp, err := e.client.Do(req)
	if err != nil {
		e.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		e.t.Fatalf("read body: %v", err)
	}
	return resp.StatusCode, data, resp.Cookies()
}

// requestAs issues a request with an explicit cookie (nil means no cookie).
func (e *env) requestAs(method, path string, body any, cookie *http.Cookie) (int, []byte) {
	e.t.Helper()
	saved := e.auth
	e.auth = cookie
	defer func() { e.auth = saved }()
	status, data, _ := e.request(method, path, body)
	return status, data
}

func (e *env) login() *http.Cookie {
	e.t.Helper()
	status, data, cookies := e.request("POST", "/api/admin/login", map[string]string{"password": "correct-horse"})
	if status != http.StatusNoContent {
		e.t.Fatalf("login status = %d, body %s", status, data)
	}
	for _, c := range cookies {
		if c.Name == cookieName {
			e.auth = c
			return c
		}
	}
	e.t.Fatalf("login did not set %s cookie", cookieName)
	return nil
}

func (e *env) state() store.State {
	e.t.Helper()
	status, data := e.requestAs("GET", "/api/state", nil, nil)
	if status != http.StatusOK {
		e.t.Fatalf("state status = %d, body %s", status, data)
	}
	var st store.State
	if err := json.Unmarshal(data, &st); err != nil {
		e.t.Fatalf("decode state: %v (%s)", err, data)
	}
	return st
}

func decodeBody[T any](t *testing.T, data []byte) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatalf("decode %s: %v", data, err)
	}
	return v
}

func (e *env) createPerson(name string) int64 {
	e.t.Helper()
	status, data, _ := e.request("POST", "/api/admin/people", map[string]string{"name": name})
	if status != http.StatusCreated {
		e.t.Fatalf("create person %q: status %d body %s", name, status, data)
	}
	return decodeBody[store.Person](e.t, data).ID
}

func (e *env) createTeam(name string, members ...int64) int64 {
	e.t.Helper()
	if members == nil {
		members = []int64{}
	}
	status, data, _ := e.request("POST", "/api/admin/teams", map[string]any{"name": name, "memberIds": members})
	if status != http.StatusCreated {
		e.t.Fatalf("create team %q: status %d body %s", name, status, data)
	}
	return decodeBody[store.Team](e.t, data).ID
}

func (e *env) createEpisode(number int64, name string) int64 {
	e.t.Helper()
	status, data, _ := e.request("POST", "/api/admin/episodes", map[string]any{"number": number, "name": name})
	if status != http.StatusCreated {
		e.t.Fatalf("create episode %q: status %d body %s", name, status, data)
	}
	return decodeBody[store.Episode](e.t, data).ID
}

func (e *env) createTask(episodeID int64, title string) int64 {
	e.t.Helper()
	status, data, _ := e.request("POST", "/api/admin/tasks", map[string]any{"episodeId": episodeID, "title": title})
	if status != http.StatusCreated {
		e.t.Fatalf("create task %q: status %d body %s", title, status, data)
	}
	return decodeBody[store.Task](e.t, data).ID
}

func (e *env) addScores(entries ...map[string]any) {
	e.t.Helper()
	status, data, _ := e.request("POST", "/api/admin/scores", map[string]any{"entries": entries})
	if status != http.StatusCreated {
		e.t.Fatalf("add scores: status %d body %s", status, data)
	}
}

func personEntry(episodeID int64, personID int64, points int64) map[string]any {
	return map[string]any{"episodeId": episodeID, "taskId": nil, "personId": personID, "teamId": nil, "points": points}
}

func teamEntry(episodeID int64, teamID int64, points int64) map[string]any {
	return map[string]any{"episodeId": episodeID, "taskId": nil, "personId": nil, "teamId": teamID, "points": points}
}

func findPerson(t *testing.T, st store.State, id int64) store.LeaderboardPerson {
	t.Helper()
	for _, p := range st.Leaderboard.Individuals {
		if p.PersonID == id {
			return p
		}
	}
	t.Fatalf("person %d missing from leaderboard", id)
	return store.LeaderboardPerson{}
}

func TestLeaderboardTeamDuplication(t *testing.T) {
	e := newEnv(t)
	e.login()

	alice := e.createPerson("Alice")
	bob := e.createPerson("Bob")
	carol := e.createPerson("Carol")
	reds := e.createTeam("The Reds", alice, bob)
	ep := e.createEpisode(1, "Prequel")
	task := e.createTask(ep, "Eat the most watermelon")

	// Direct person score, team score (awards each member), person score, negative team score.
	e.addScores(
		map[string]any{"episodeId": ep, "taskId": task, "personId": alice, "teamId": nil, "points": 10},
		teamEntry(ep, reds, 5),
		personEntry(ep, bob, 3),
		teamEntry(ep, reds, -2),
	)

	st := e.state()
	if len(st.Leaderboard.Individuals) != 3 {
		t.Fatalf("want 3 individuals, got %d", len(st.Leaderboard.Individuals))
	}
	want := map[int64]int64{alice: 13, bob: 6, carol: 0}
	for id, points := range want {
		got := findPerson(t, st, id)
		if got.Points != points {
			t.Errorf("person %d (%s) points = %d, want %d", id, got.Name, got.Points, points)
		}
	}
	// Sorted by points desc then name asc: Alice 13, Bob 6, Carol 0.
	order := []string{"Alice", "Bob", "Carol"}
	for i, name := range order {
		if st.Leaderboard.Individuals[i].Name != name {
			t.Errorf("individual rank %d = %q, want %q", i, st.Leaderboard.Individuals[i].Name, name)
		}
	}
	if len(st.Leaderboard.Teams) != 1 {
		t.Fatalf("want 1 team, got %d", len(st.Leaderboard.Teams))
	}
	if got := st.Leaderboard.Teams[0]; got.TeamID != reds || got.Points != 3 {
		t.Errorf("team leaderboard = %+v, want id %d points 3", got, reds)
	}
	team := st.Leaderboard.Teams[0]
	if team.MemberPoints != 13 {
		t.Errorf("team memberPoints = %d, want 13 (Alice 10 + Bob 3)", team.MemberPoints)
	}
	if team.TotalPoints != 16 {
		t.Errorf("team totalPoints = %d, want 16 (3 direct + 13 member)", team.TotalPoints)
	}
	if team.Rank != 1 {
		t.Errorf("team rank = %d, want 1", team.Rank)
	}
	if len(team.MemberIDs) != 2 || team.MemberIDs[0] != alice || team.MemberIDs[1] != bob {
		t.Errorf("team memberIds = %v, want [%d %d]", team.MemberIDs, alice, bob)
	}
}

func TestLeaderboardTieSortsByName(t *testing.T) {
	e := newEnv(t)
	e.login()
	zed := e.createPerson("Zed")
	amy := e.createPerson("Amy")
	_ = zed
	st := e.state()
	if st.Leaderboard.Individuals[0].Name != "Amy" || st.Leaderboard.Individuals[1].Name != "Zed" {
		t.Errorf("tie order = %v %v, want Amy then Zed",
			st.Leaderboard.Individuals[0].Name, st.Leaderboard.Individuals[1].Name)
	}
	_ = amy
}

func TestSeriesCumulative(t *testing.T) {
	e := newEnv(t)
	e.login()

	alice := e.createPerson("Alice")
	bob := e.createPerson("Bob")
	carol := e.createPerson("Carol")
	reds := e.createTeam("The Reds", alice, bob)
	ep1 := e.createEpisode(1, "One")
	ep2 := e.createEpisode(2, "Two")

	e.addScores(
		personEntry(ep1, alice, 5),
		teamEntry(ep1, reds, 4),
		personEntry(ep2, alice, 2),
		personEntry(ep2, bob, 3),
	)

	st := e.state()
	if len(st.Series) != 2 {
		t.Fatalf("want 2 series rows, got %d", len(st.Series))
	}
	k := func(id int64) string { return fmt.Sprintf("%d", id) }

	row1, row2 := st.Series[0], st.Series[1]
	if row1.Number != 1 || row2.Number != 2 {
		t.Fatalf("series order = %d,%d", row1.Number, row2.Number)
	}
	want1 := map[string]int64{k(alice): 9, k(bob): 4, k(carol): 0}
	want2 := map[string]int64{k(alice): 11, k(bob): 7, k(carol): 0}
	for key, want := range want1 {
		if got := row1.Points[key]; got != want {
			t.Errorf("episode 1 person %s = %d, want %d", key, got, want)
		}
	}
	for key, want := range want2 {
		if got := row2.Points[key]; got != want {
			t.Errorf("episode 2 person %s = %d, want %d", key, got, want)
		}
	}
	if len(row1.Points) != 3 || len(row2.Points) != 3 {
		t.Errorf("series must include every person, got %d and %d keys", len(row1.Points), len(row2.Points))
	}
	// Final series values must agree with the leaderboard.
	if got := findPerson(t, st, alice); got.Points != 11 {
		t.Errorf("Alice leaderboard = %d, want 11", got.Points)
	}
	if got := findPerson(t, st, bob); got.Points != 7 {
		t.Errorf("Bob leaderboard = %d, want 7", got.Points)
	}
}

func TestAuth(t *testing.T) {
	e := newEnv(t)

	// No cookie: protected route is 401 and session says false.
	status, data := e.requestAs("POST", "/api/admin/people", map[string]string{"name": "Alice"}, nil)
	if status != http.StatusUnauthorized {
		t.Fatalf("unauthenticated create = %d, want 401 (%s)", status, data)
	}
	body := decodeBody[map[string]string](t, data)
	if body["error"] != "unauthorized" {
		t.Errorf("error = %q, want unauthorized", body["error"])
	}
	status, data = e.requestAs("GET", "/api/admin/session", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("session status = %d", status)
	}
	if got := decodeBody[map[string]bool](t, data); got["authenticated"] {
		t.Error("session without cookie reports authenticated")
	}

	// Logout requires a session too.
	status, _ = e.requestAs("POST", "/api/admin/logout", nil, nil)
	if status != http.StatusUnauthorized {
		t.Errorf("logout without cookie = %d, want 401", status)
	}

	// Wrong password.
	status, data, cookies := e.request("POST", "/api/admin/login", map[string]string{"password": "wrong"})
	if status != http.StatusUnauthorized {
		t.Fatalf("bad login = %d, want 401 (%s)", status, data)
	}
	if got := decodeBody[map[string]string](t, data); got["error"] != "invalid password" {
		t.Errorf("bad login error = %q", got["error"])
	}
	if len(cookies) != 0 {
		t.Errorf("failed login set %d cookies", len(cookies))
	}

	// Correct password.
	cookie := e.login()
	if !cookie.HttpOnly {
		t.Error("session cookie is not HttpOnly")
	}
	if cookie.Path != "/" {
		t.Errorf("cookie path = %q, want /", cookie.Path)
	}
	status, data = e.requestAs("GET", "/api/admin/session", nil, e.auth)
	if got := decodeBody[map[string]bool](t, data); status != http.StatusOK || !got["authenticated"] {
		t.Fatalf("session with cookie = %d %s", status, data)
	}
	status, data = e.requestAs("POST", "/api/admin/people", map[string]string{"name": "Alice"}, e.auth)
	if status != http.StatusCreated {
		t.Fatalf("authenticated create = %d (%s)", status, data)
	}

	// Tampered cookie: flip the final character of the signature.
	tampered := *cookie
	last := tampered.Value[len(tampered.Value)-1]
	repl := byte('0')
	if last == '0' {
		repl = '1'
	}
	tampered.Value = tampered.Value[:len(tampered.Value)-1] + string(repl)
	status, data = e.requestAs("GET", "/api/admin/session", nil, &tampered)
	if got := decodeBody[map[string]bool](t, data); status != http.StatusOK || got["authenticated"] {
		t.Errorf("tampered cookie session = %d %s, want authenticated false", status, data)
	}
	status, data = e.requestAs("POST", "/api/admin/people", map[string]string{"name": "Mallory"}, &tampered)
	if status != http.StatusUnauthorized {
		t.Errorf("tampered cookie create = %d, want 401 (%s)", status, data)
	}

	// Logout with a valid session clears the cookie.
	status, _, setCookies := e.request("POST", "/api/admin/logout", nil)
	if status != http.StatusNoContent {
		t.Errorf("logout = %d, want 204", status)
	}
	cleared := false
	for _, c := range setCookies {
		if c.Name == cookieName && c.MaxAge < 0 {
			cleared = true
		}
	}
	if !cleared {
		t.Error("logout did not clear the session cookie")
	}
}

func TestLoginRateLimit(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < maxLoginFailures; i++ {
		status, _, _ := e.request("POST", "/api/admin/login", map[string]string{"password": "nope"})
		if status != http.StatusUnauthorized {
			t.Fatalf("failure %d status = %d, want 401", i+1, status)
		}
	}
	status, data, _ := e.request("POST", "/api/admin/login", map[string]string{"password": "correct-horse"})
	if status != http.StatusTooManyRequests {
		t.Fatalf("after %d failures status = %d, want 429 (%s)", maxLoginFailures, status, data)
	}
}

func TestReplaceEpisodeAtomicity(t *testing.T) {
	e := newEnv(t)
	e.login()

	alice := e.createPerson("Alice")
	bob := e.createPerson("Bob")
	ep := e.createEpisode(1, "One")
	e.addScores(personEntry(ep, alice, 5))

	// One valid entry and one invalid entry: nothing may change.
	status, data, _ := e.request("POST", "/api/admin/scores/replace-episode", map[string]any{
		"episodeId": ep,
		"entries": []map[string]any{
			personEntry(ep, bob, 3),
			personEntry(ep, 999, 1),
		},
	})
	if status != http.StatusBadRequest {
		t.Fatalf("replace with invalid entry = %d, want 400 (%s)", status, data)
	}
	if got := decodeBody[map[string]string](t, data); got["error"] != "person not found" {
		t.Errorf("error = %q, want person not found", got["error"])
	}

	st := e.state()
	if len(st.Scores) != 1 {
		t.Fatalf("after failed replace, scores = %d, want 1", len(st.Scores))
	}
	if st.Scores[0].PersonID == nil || *st.Scores[0].PersonID != alice || st.Scores[0].Points != 5 {
		t.Errorf("prior score was modified: %+v", st.Scores[0])
	}

	// A valid replace removes the old score and inserts the new ones.
	status, data, _ = e.request("POST", "/api/admin/scores/replace-episode", map[string]any{
		"episodeId": ep,
		"entries":   []map[string]any{personEntry(ep, bob, 3), personEntry(ep, alice, 1)},
	})
	if status != http.StatusOK {
		t.Fatalf("valid replace = %d (%s)", status, data)
	}
	if got := decodeBody[map[string]int](t, data); got["created"] != 2 {
		t.Errorf("created = %d, want 2", got["created"])
	}
	st = e.state()
	if len(st.Scores) != 2 {
		t.Fatalf("after valid replace, scores = %d, want 2", len(st.Scores))
	}
	for _, sc := range st.Scores {
		if sc.PersonID != nil && *sc.PersonID == alice && sc.Points != 1 {
			t.Errorf("stale Alice score survived: %+v", sc)
		}
	}
}

func TestCSVImportSkips(t *testing.T) {
	e := newEnv(t)
	e.login()

	alice := e.createPerson("Alice")
	ep := e.createEpisode(1, "One")

	csvBody := "Person,Episode,Points\n" +
		"Alice,1,5\n" + // line 2: valid
		"Ghost,1,3\n" + // line 3: unknown person
		"Alice,99,1\n" + // line 4: unknown episode
		"Alice,1,abc\n" + // line 5: invalid points
		"Alice,1" // line 6: wrong number of fields

	status, data, _ := e.request("POST", "/api/admin/scores/import", map[string]string{"csv": csvBody})
	if status != http.StatusOK {
		t.Fatalf("import status = %d (%s)", status, data)
	}
	var result struct {
		Created int `json:"created"`
		Skipped []struct {
			Line   int    `json:"line"`
			Reason string `json:"reason"`
		} `json:"skipped"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatalf("decode import result: %v (%s)", err, data)
	}
	if result.Created != 1 {
		t.Errorf("created = %d, want 1", result.Created)
	}
	wantSkipped := []struct {
		line   int
		reason string
	}{
		{3, "unknown person"},
		{4, "unknown episode"},
		{5, "invalid points"},
		{6, "wrong number of fields"},
	}
	if len(result.Skipped) != len(wantSkipped) {
		t.Fatalf("skipped = %d rows %+v, want %d", len(result.Skipped), result.Skipped, len(wantSkipped))
	}
	for i, want := range wantSkipped {
		got := result.Skipped[i]
		if got.Line != want.line || got.Reason != want.reason {
			t.Errorf("skipped[%d] = {%d,%q}, want {%d,%q}", i, got.Line, got.Reason, want.line, want.reason)
		}
	}

	st := e.state()
	if len(st.Scores) != 1 {
		t.Fatalf("scores after import = %d, want 1", len(st.Scores))
	}
	if st.Scores[0].PersonID == nil || *st.Scores[0].PersonID != alice || st.Scores[0].Points != 5 {
		t.Errorf("imported score = %+v", st.Scores[0])
	}
	if st.Scores[0].EpisodeID != ep {
		t.Errorf("imported score episode = %d, want %d", st.Scores[0].EpisodeID, ep)
	}

	// A CSV without a header is rejected.
	status, _, _ = e.request("POST", "/api/admin/scores/import", map[string]string{"csv": ""})
	if status != http.StatusBadRequest {
		t.Errorf("empty csv = %d, want 400", status)
	}

	// A malformed row is reported, not a panic.
	status, data, _ = e.request("POST", "/api/admin/scores/import",
		map[string]string{"csv": "person,episode,points\n\"unterminated,1,5"})
	if status != http.StatusOK {
		t.Fatalf("malformed csv status = %d (%s)", status, data)
	}
	if got := decodeBody[struct {
		Created int `json:"created"`
		Skipped []struct {
			Line   int    `json:"line"`
			Reason string `json:"reason"`
		} `json:"skipped"`
	}](t, data); got.Created != 0 || len(got.Skipped) != 1 {
		t.Errorf("malformed csv result = %+v, want created 0 and 1 skip", got)
	}

	// Team and task columns: aliases are case-insensitive.
	task := e.createTask(ep, "Task A")
	_ = task
	reds := e.createTeam("Reds", alice)
	teamCSV := "Team,Episode Number,Task Title,Score\n" +
		"Reds,1,Task A,2\n" + // valid team score -> also credits Alice
		"Reds,1,Missing task,2\n" // line 3: unknown task
	status, data, _ = e.request("POST", "/api/admin/scores/import", map[string]string{"csv": teamCSV})
	if status != http.StatusOK {
		t.Fatalf("team csv status = %d (%s)", status, data)
	}
	var teamResult struct {
		Created int `json:"created"`
		Skipped []struct {
			Line   int    `json:"line"`
			Reason string `json:"reason"`
		} `json:"skipped"`
	}
	if err := json.Unmarshal(data, &teamResult); err != nil {
		t.Fatalf("decode team csv result: %v", err)
	}
	if teamResult.Created != 1 {
		t.Errorf("team csv created = %d, want 1", teamResult.Created)
	}
	if len(teamResult.Skipped) != 1 || teamResult.Skipped[0].Line != 3 || teamResult.Skipped[0].Reason != "unknown task" {
		t.Errorf("team csv skipped = %+v, want line 3 unknown task", teamResult.Skipped)
	}
	st = e.state()
	if got := findPerson(t, st, alice); got.Points != 7 {
		t.Errorf("Alice after team import = %d, want 7 (5 direct + 2 team)", got.Points)
	}
	if len(st.Leaderboard.Teams) != 1 || st.Leaderboard.Teams[0].TeamID != reds || st.Leaderboard.Teams[0].Points != 2 {
		t.Errorf("team leaderboard after import = %+v", st.Leaderboard.Teams)
	}
}

func TestNameValidation(t *testing.T) {
	e := newEnv(t)
	e.login()

	status, data, _ := e.request("POST", "/api/admin/people", map[string]string{"name": "   "})
	if status != http.StatusBadRequest {
		t.Errorf("blank name = %d, want 400 (%s)", status, data)
	}
	if got := decodeBody[map[string]string](t, data); got["error"] == "" {
		t.Error("blank name error message is empty")
	}

	long := strings.Repeat("x", 101)
	status, data, _ = e.request("POST", "/api/admin/people", map[string]string{"name": long})
	if status != http.StatusBadRequest {
		t.Errorf("101-char name = %d, want 400 (%s)", status, data)
	}

	status, data, _ = e.request("POST", "/api/admin/teams", map[string]string{"name": strings.Repeat("y", 101)})
	if status != http.StatusBadRequest {
		t.Errorf("101-char team name = %d, want 400 (%s)", status, data)
	}

	// Exactly 100 chars is accepted, and names are trimmed.
	status, data, _ = e.request("POST", "/api/admin/people", map[string]string{"name": strings.Repeat("z", 100)})
	if status != http.StatusCreated {
		t.Fatalf("100-char name = %d, want 201 (%s)", status, data)
	}
	status, data, _ = e.request("POST", "/api/admin/people", map[string]string{"name": "  Bob  "})
	if status != http.StatusCreated {
		t.Fatalf("trimmed name create = %d (%s)", status, data)
	}
	if got := decodeBody[store.Person](t, data); got.Name != "Bob" {
		t.Errorf("stored name = %q, want Bob", got.Name)
	}

	// PATCH validates too.
	status, data, _ = e.request("PATCH", fmt.Sprintf("/api/admin/people/%d", 1), map[string]string{"name": ""})
	if status != http.StatusBadRequest {
		t.Errorf("patch blank name = %d, want 400 (%s)", status, data)
	}
}

func TestScoreValidationRules(t *testing.T) {
	e := newEnv(t)
	e.login()

	alice := e.createPerson("Alice")
	reds := e.createTeam("Reds", alice)
	ep1 := e.createEpisode(1, "One")
	ep2 := e.createEpisode(2, "Two")
	task2 := e.createTask(ep2, "Two task")

	cases := []struct {
		name  string
		entry map[string]any
		want  string
	}{
		{
			name:  "no subject",
			entry: map[string]any{"episodeId": ep1, "taskId": nil, "personId": nil, "teamId": nil, "points": 1},
			want:  "exactly one of personId or teamId is required",
		},
		{
			name:  "both subjects",
			entry: map[string]any{"episodeId": ep1, "taskId": nil, "personId": alice, "teamId": reds, "points": 1},
			want:  "exactly one of personId or teamId is required",
		},
		{
			name:  "unknown episode",
			entry: map[string]any{"episodeId": 999, "taskId": nil, "personId": alice, "teamId": nil, "points": 1},
			want:  "episode not found",
		},
		{
			name:  "task from another episode",
			entry: map[string]any{"episodeId": ep1, "taskId": task2, "personId": alice, "teamId": nil, "points": 1},
			want:  "task does not belong to episode",
		},
		{
			name:  "unknown team",
			entry: map[string]any{"episodeId": ep1, "taskId": nil, "personId": nil, "teamId": 999, "points": 1},
			want:  "team not found",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status, data, _ := e.request("POST", "/api/admin/scores", map[string]any{"entries": []map[string]any{tc.entry}})
			if status != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400 (%s)", status, data)
			}
			if got := decodeBody[map[string]string](t, data); got["error"] != tc.want {
				t.Errorf("error = %q, want %q", got["error"], tc.want)
			}
		})
	}
	if st := e.state(); len(st.Scores) != 0 {
		t.Errorf("invalid entries wrote %d scores", len(st.Scores))
	}
}

func TestUpdateEpisodePatch(t *testing.T) {
	e := newEnv(t)
	e.login()
	ep := e.createEpisode(1, "Before")

	status, data, _ := e.request("PATCH", fmt.Sprintf("/api/admin/episodes/%d", ep), map[string]any{
		"number":   2,
		"name":     "  After  ",
		"playedOn": "2026-03-04",
	})
	if status != http.StatusOK {
		t.Fatalf("patch episode = %d, want 200 (%s)", status, data)
	}
	got := decodeBody[store.Episode](t, data)
	if got.Number != 2 || got.Name != "After" || got.PlayedOn == nil || *got.PlayedOn != "2026-03-04" {
		t.Fatalf("patched episode = %+v, want number 2, name After, playedOn 2026-03-04", got)
	}

	// Explicit null clears the date while leaving other fields alone.
	status, data, _ = e.request("PATCH", fmt.Sprintf("/api/admin/episodes/%d", ep), map[string]any{"playedOn": nil})
	if status != http.StatusOK {
		t.Fatalf("clear episode date = %d, want 200 (%s)", status, data)
	}
	got = decodeBody[store.Episode](t, data)
	if got.PlayedOn != nil || got.Number != 2 || got.Name != "After" {
		t.Fatalf("episode after date clear = %+v, want nil date and unchanged fields", got)
	}

	status, data, _ = e.request("PATCH", fmt.Sprintf("/api/admin/episodes/%d", ep), map[string]any{"name": " "})
	if status != http.StatusBadRequest {
		t.Errorf("blank episode name = %d, want 400 (%s)", status, data)
	}
	status, _, _ = e.request("PATCH", "/api/admin/episodes/999", map[string]any{"name": "Missing"})
	if status != http.StatusNotFound {
		t.Errorf("missing episode patch = %d, want 404", status)
	}
}

func TestDuplicateScoreValidation(t *testing.T) {
	e := newEnv(t)
	e.login()
	alice := e.createPerson("Alice")
	ep := e.createEpisode(1, "One")
	task := e.createTask(ep, "Task")

	// Identical entries in one append batch are rejected atomically.
	status, data, _ := e.request("POST", "/api/admin/scores", map[string]any{
		"entries": []map[string]any{personEntry(ep, alice, 5), personEntry(ep, alice, 5)},
	})
	if status != http.StatusBadRequest {
		t.Fatalf("duplicate append = %d, want 400 (%s)", status, data)
	}
	if got := decodeBody[map[string]string](t, data); got["error"] != "duplicate score entry" {
		t.Errorf("duplicate append error = %q, want duplicate score entry", got["error"])
	}
	if st := e.state(); len(st.Scores) != 0 {
		t.Fatalf("rejected duplicate append wrote %d scores", len(st.Scores))
	}

	// Replace payloads cannot name the same task+subject twice, even with
	// different points.
	duplicate := []map[string]any{
		{"episodeId": ep, "taskId": task, "personId": alice, "teamId": nil, "points": 5},
		{"episodeId": ep, "taskId": task, "personId": alice, "teamId": nil, "points": 3},
	}
	status, data, _ = e.request("POST", "/api/admin/scores/replace-episode", map[string]any{
		"episodeId": ep,
		"entries":   duplicate,
	})
	if status != http.StatusBadRequest {
		t.Fatalf("duplicate replace episode = %d, want 400 (%s)", status, data)
	}
	if got := decodeBody[map[string]string](t, data); got["error"] != "duplicate score for the same task and subject" {
		t.Errorf("duplicate replace error = %q", got["error"])
	}

	status, data, _ = e.request("PUT", fmt.Sprintf("/api/admin/tasks/%d/scores", task), map[string]any{
		"entries": []map[string]any{
			{"personId": alice, "points": 5},
			{"personId": alice, "points": 3},
		},
	})
	if status != http.StatusBadRequest {
		t.Fatalf("duplicate replace task = %d, want 400 (%s)", status, data)
	}
	if st := e.state(); len(st.Scores) != 0 {
		t.Fatalf("rejected duplicate replaces wrote %d scores", len(st.Scores))
	}
}

func TestCSVImportSkipsDuplicateRows(t *testing.T) {
	e := newEnv(t)
	e.login()
	alice := e.createPerson("Alice")
	e.createEpisode(1, "One")

	csvBody := "person,episode,points\n" +
		"Alice,1,5\n" +
		"Alice,1,5\n" +
		"Alice,1,7\n"
	status, data, _ := e.request("POST", "/api/admin/scores/import", map[string]string{"csv": csvBody})
	if status != http.StatusOK {
		t.Fatalf("import status = %d (%s)", status, data)
	}
	var result struct {
		Created int `json:"created"`
		Skipped []struct {
			Line   int    `json:"line"`
			Reason string `json:"reason"`
		} `json:"skipped"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatalf("decode import result: %v (%s)", err, data)
	}
	if result.Created != 1 {
		t.Errorf("created = %d, want 1", result.Created)
	}
	if len(result.Skipped) != 2 || result.Skipped[0].Line != 3 || result.Skipped[1].Line != 4 {
		t.Errorf("skipped = %+v, want lines 3 and 4", result.Skipped)
	}
	st := e.state()
	if len(st.Scores) != 1 || st.Scores[0].PersonID == nil || *st.Scores[0].PersonID != alice || st.Scores[0].Points != 5 {
		t.Errorf("scores after duplicate import = %+v, want one Alice score of 5", st.Scores)
	}
}

func TestPagesAndAssets(t *testing.T) {
	e := newEnv(t)

	cases := []struct {
		path        string
		wantStatus  int
		wantContent string
	}{
		{"/", http.StatusOK, "index"},
		{"/admin", http.StatusOK, "admin"},
		{"/assets/app.js", http.StatusOK, "console.log"},
		{"/assets/", http.StatusNotFound, ""},
		{"/nope", http.StatusNotFound, ""},
	}
	for _, tc := range cases {
		status, data := e.requestAs("GET", tc.path, nil, nil)
		if status != tc.wantStatus {
			t.Errorf("GET %s = %d, want %d", tc.path, status, tc.wantStatus)
			continue
		}
		if tc.wantContent != "" && !strings.Contains(string(data), tc.wantContent) {
			t.Errorf("GET %s body %q does not contain %q", tc.path, data, tc.wantContent)
		}
	}

	status, data := e.requestAs("GET", "/healthz", nil, nil)
	if status != http.StatusOK || !strings.Contains(string(data), `"ok":true`) {
		t.Errorf("healthz = %d %s", status, data)
	}
}

func TestErrorsAreJSON(t *testing.T) {
	e := newEnv(t)
	e.login()
	status, data, _ := e.request("PATCH", "/api/admin/people/999", map[string]string{"name": "X"})
	if status != http.StatusNotFound {
		t.Fatalf("missing person = %d, want 404 (%s)", status, data)
	}
	var body map[string]string
	if err := json.Unmarshal(data, &body); err != nil {
		t.Fatalf("404 body is not JSON: %s", data)
	}
	if body["error"] == "" {
		t.Error("404 error message is empty")
	}
	// Duplicate person name -> 409.
	e.request("POST", "/api/admin/people", map[string]string{"name": "Dup"})
	status, data, _ = e.request("POST", "/api/admin/people", map[string]string{"name": "Dup"})
	if status != http.StatusConflict {
		t.Errorf("duplicate name = %d, want 409 (%s)", status, data)
	}
}

func pngFixture(size int) []byte {
	data := make([]byte, size)
	copy(data, []byte("\x89PNG\r\n\x1a\n"))
	return data
}

func (e *env) uploadWithField(path, field string, payload []byte) (int, []byte, http.Header) {
	e.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	part, err := mw.CreateFormFile(field, "photo.png")
	if err != nil {
		e.t.Fatalf("create form file: %v", err)
	}
	if _, err := part.Write(payload); err != nil {
		e.t.Fatalf("write form file: %v", err)
	}
	if err := mw.Close(); err != nil {
		e.t.Fatalf("close multipart writer: %v", err)
	}
	req, err := http.NewRequest("POST", e.srv.URL+path, &buf)
	if err != nil {
		e.t.Fatalf("new upload request: %v", err)
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if e.auth != nil {
		req.AddCookie(e.auth)
	}
	resp, err := e.client.Do(req)
	if err != nil {
		e.t.Fatalf("upload %s: %v", path, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		e.t.Fatalf("read upload response: %v", err)
	}
	return resp.StatusCode, body, resp.Header
}

func (e *env) upload(path string, payload []byte) (int, []byte, http.Header) {
	e.t.Helper()
	return e.uploadWithField(path, "photo", payload)
}

func (e *env) uploadRaw(path, contentType string, payload []byte) (int, []byte) {
	e.t.Helper()
	req, err := http.NewRequest("POST", e.srv.URL+path, bytes.NewReader(payload))
	if err != nil {
		e.t.Fatalf("new raw request: %v", err)
	}
	req.Header.Set("Content-Type", contentType)
	if e.auth != nil {
		req.AddCookie(e.auth)
	}
	resp, err := e.client.Do(req)
	if err != nil {
		e.t.Fatalf("raw upload %s: %v", path, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		e.t.Fatalf("read raw response: %v", err)
	}
	return resp.StatusCode, body
}

func (e *env) getWithHeaders(path, ifNoneMatch string) (int, http.Header, []byte) {
	e.t.Helper()
	req, err := http.NewRequest("GET", e.srv.URL+path, nil)
	if err != nil {
		e.t.Fatalf("new get request: %v", err)
	}
	if ifNoneMatch != "" {
		req.Header.Set("If-None-Match", ifNoneMatch)
	}
	if e.auth != nil {
		req.AddCookie(e.auth)
	}
	resp, err := e.client.Do(req)
	if err != nil {
		e.t.Fatalf("get %s: %v", path, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		e.t.Fatalf("read get response: %v", err)
	}
	return resp.StatusCode, resp.Header, body
}

func personInState(t *testing.T, st store.State, id int64) store.Person {
	t.Helper()
	for _, p := range st.People {
		if p.ID == id {
			return p
		}
	}
	t.Fatalf("person %d missing from state", id)
	return store.Person{}
}

func teamInState(t *testing.T, st store.State, id int64) store.Team {
	t.Helper()
	for _, team := range st.Teams {
		if team.ID == id {
			return team
		}
	}
	t.Fatalf("team %d missing from state", id)
	return store.Team{}
}

func TestPhotoUploadStateAndServing(t *testing.T) {
	e := newEnv(t)
	e.login()

	alice := e.createPerson("Alice")
	bob := e.createPerson("Bob")
	reds := e.createTeam("Reds", alice)

	st := e.state()
	for _, id := range []int64{alice, bob} {
		if got := personInState(t, st, id).PhotoURL; got != "" {
			t.Errorf("person %d photoUrl before upload = %q, want empty", id, got)
		}
	}
	if got := teamInState(t, st, reds).PhotoURL; got != "" {
		t.Errorf("team photoUrl before upload = %q, want empty", got)
	}

	data := pngFixture(256)
	status, body, _ := e.upload(fmt.Sprintf("/api/admin/people/%d/photo", alice), data)
	if status != http.StatusOK {
		t.Fatalf("upload person photo = %d, want 200 (%s)", status, body)
	}
	var person store.Person
	if err := json.Unmarshal(body, &person); err != nil {
		t.Fatalf("decode upload response: %v (%s)", err, body)
	}
	wantPersonURL := fmt.Sprintf("/api/photos/person/%d", alice)
	if person.ID != alice || person.Name != "Alice" || person.PhotoURL != wantPersonURL {
		t.Errorf("upload response = %+v, want Alice with photoUrl %s", person, wantPersonURL)
	}

	st = e.state()
	if got := personInState(t, st, alice).PhotoURL; got != wantPersonURL {
		t.Errorf("state person photoUrl = %q, want %s", got, wantPersonURL)
	}
	if got := personInState(t, st, bob).PhotoURL; got != "" {
		t.Errorf("state bob photoUrl = %q, want empty", got)
	}
	if got := teamInState(t, st, reds).PhotoURL; got != "" {
		t.Errorf("state team photoUrl = %q, want empty", got)
	}

	status, hdr, got := e.getWithHeaders(wantPersonURL, "")
	if status != http.StatusOK {
		t.Fatalf("GET photo = %d, want 200", status)
	}
	if ct := hdr.Get("Content-Type"); ct != "image/png" {
		t.Errorf("Content-Type = %q, want image/png", ct)
	}
	if cc := hdr.Get("Cache-Control"); cc != "public, max-age=300" {
		t.Errorf("Cache-Control = %q, want public, max-age=300", cc)
	}
	etag := hdr.Get("ETag")
	if etag == "" {
		t.Fatal("ETag header is empty")
	}
	if !bytes.Equal(got, data) {
		t.Errorf("photo body differs: got %d bytes, want %d", len(got), len(data))
	}

	status, _, got = e.getWithHeaders(wantPersonURL, etag)
	if status != http.StatusNotModified {
		t.Errorf("conditional GET = %d, want 304", status)
	}
	if len(got) != 0 {
		t.Errorf("304 body = %d bytes, want empty", len(got))
	}
	status, _, _ = e.getWithHeaders(wantPersonURL, "W/"+etag)
	if status != http.StatusNotModified {
		t.Errorf("weak conditional GET = %d, want 304", status)
	}
	status, _, _ = e.getWithHeaders(wantPersonURL, `"stale"`)
	if status != http.StatusOK {
		t.Errorf("mismatched ETag GET = %d, want 200", status)
	}

	// Team has no photo yet: 404 JSON.
	status, _, body = e.getWithHeaders(fmt.Sprintf("/api/photos/team/%d", reds), "")
	if status != http.StatusNotFound {
		t.Fatalf("team photo without upload = %d, want 404", status)
	}
	if got := decodeBody[map[string]string](t, body); got["error"] != "not found" {
		t.Errorf("team 404 body = %q, want not found", got["error"])
	}

	// Unknown person and unknown kind are 404; bad id is 400.
	status, _, _ = e.getWithHeaders("/api/photos/person/9999", "")
	if status != http.StatusNotFound {
		t.Errorf("unknown person photo = %d, want 404", status)
	}
	status, _, _ = e.getWithHeaders("/api/photos/band/1", "")
	if status != http.StatusNotFound {
		t.Errorf("unknown kind = %d, want 404", status)
	}
	status, _, _ = e.getWithHeaders("/api/photos/person/nope", "")
	if status != http.StatusBadRequest {
		t.Errorf("bad photo id = %d, want 400", status)
	}
}

func TestTeamPhotoUploadAndPatch(t *testing.T) {
	e := newEnv(t)
	e.login()

	alice := e.createPerson("Alice")
	reds := e.createTeam("Reds", alice)
	data := pngFixture(64)
	wantURL := fmt.Sprintf("/api/photos/team/%d", reds)

	status, body, _ := e.upload(fmt.Sprintf("/api/admin/teams/%d/photo", reds), data)
	if status != http.StatusOK {
		t.Fatalf("upload team photo = %d, want 200 (%s)", status, body)
	}
	var team store.Team
	if err := json.Unmarshal(body, &team); err != nil {
		t.Fatalf("decode team response: %v", err)
	}
	if team.ID != reds || team.PhotoURL != wantURL || len(team.MemberIDs) != 1 {
		t.Errorf("team upload response = %+v, want photoUrl %s and 1 member", team, wantURL)
	}

	st := e.state()
	if got := teamInState(t, st, reds).PhotoURL; got != wantURL {
		t.Errorf("state team photoUrl = %q, want %s", got, wantURL)
	}

	// A PATCH response keeps the photo URL.
	status, body, _ = e.request("PATCH", fmt.Sprintf("/api/admin/teams/%d", reds), map[string]any{"name": "Blues"})
	if status != http.StatusOK {
		t.Fatalf("patch team = %d (%s)", status, body)
	}
	if got := decodeBody[store.Team](t, body); got.PhotoURL != wantURL || got.Name != "Blues" {
		t.Errorf("patched team = %+v, want Blues with photoUrl %s", got, wantURL)
	}

	status, hdr, got := e.getWithHeaders(wantURL, "")
	if status != http.StatusOK || hdr.Get("Content-Type") != "image/png" || !bytes.Equal(got, data) {
		t.Errorf("team photo GET = %d type %q bytes match %v", status, hdr.Get("Content-Type"), bytes.Equal(got, data))
	}
}

func TestPhotoUploadValidation(t *testing.T) {
	e := newEnv(t)
	e.login()

	alice := e.createPerson("Alice")
	photoPath := fmt.Sprintf("/api/admin/people/%d/photo", alice)
	servePath := fmt.Sprintf("/api/photos/person/%d", alice)

	// Non-image payload.
	status, body, _ := e.upload(photoPath, []byte("this is definitely not an image"))
	if status != http.StatusBadRequest {
		t.Fatalf("non-image upload = %d, want 400 (%s)", status, body)
	}
	if got := decodeBody[map[string]string](t, body); got["error"] != "unsupported image type" {
		t.Errorf("error = %q, want unsupported image type", got["error"])
	}

	// Missing file field.
	status, body, _ = e.uploadWithField(photoPath, "file", pngFixture(32))
	if status != http.StatusBadRequest {
		t.Errorf("missing photo field = %d, want 400 (%s)", status, body)
	}

	// Not multipart at all.
	status, body = e.uploadRaw(photoPath, "application/json", []byte(`{"photo":"x"}`))
	if status != http.StatusBadRequest {
		t.Errorf("non-multipart upload = %d, want 400 (%s)", status, body)
	}
	if got := decodeBody[map[string]string](t, body); got["error"] != "invalid multipart form" {
		t.Errorf("error = %q, want invalid multipart form", got["error"])
	}

	// Over 2 MiB.
	oversized := pngFixture(maxPhotoBytes + 1)
	status, body, _ = e.upload(photoPath, oversized)
	if status != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized upload = %d, want 413 (%s)", status, body)
	}
	if got := decodeBody[map[string]string](t, body); got["error"] != "photo too large" {
		t.Errorf("error = %q, want photo too large", got["error"])
	}

	// Exactly 2 MiB is accepted.
	status, body, _ = e.upload(photoPath, pngFixture(maxPhotoBytes))
	if status != http.StatusOK {
		t.Errorf("2 MiB upload = %d, want 200 (%s)", status, body)
	}

	// Unknown entity.
	status, body, _ = e.upload("/api/admin/people/9999/photo", pngFixture(32))
	if status != http.StatusNotFound {
		t.Errorf("upload for unknown person = %d, want 404 (%s)", status, body)
	}

	// Unauthenticated upload.
	saved := e.auth
	e.auth = nil
	status, body, _ = e.upload(photoPath, pngFixture(32))
	e.auth = saved
	if status != http.StatusUnauthorized {
		t.Errorf("unauthenticated upload = %d, want 401 (%s)", status, body)
	}

	// Rejected uploads never stored anything for Bob (untouched) and Alice kept
	// her valid 2 MiB photo.
	status, _, _ = e.getWithHeaders(servePath, "")
	if status != http.StatusOK {
		t.Errorf("stored photo after valid upload = %d, want 200", status)
	}
}

func TestPhotoDelete(t *testing.T) {
	e := newEnv(t)
	e.login()

	alice := e.createPerson("Alice")
	reds := e.createTeam("Reds", alice)
	personPhoto := fmt.Sprintf("/api/admin/people/%d/photo", alice)
	personServe := fmt.Sprintf("/api/photos/person/%d", alice)
	teamPhoto := fmt.Sprintf("/api/admin/teams/%d/photo", reds)

	if status, body, _ := e.upload(personPhoto, pngFixture(32)); status != http.StatusOK {
		t.Fatalf("upload person photo = %d (%s)", status, body)
	}
	if status, body, _ := e.upload(teamPhoto, pngFixture(32)); status != http.StatusOK {
		t.Fatalf("upload team photo = %d (%s)", status, body)
	}

	status, body, _ := e.request("DELETE", personPhoto, nil)
	if status != http.StatusNoContent {
		t.Fatalf("delete person photo = %d, want 204 (%s)", status, body)
	}
	status, _, _ = e.getWithHeaders(personServe, "")
	if status != http.StatusNotFound {
		t.Errorf("photo after delete = %d, want 404", status)
	}
	if got := personInState(t, e.state(), alice).PhotoURL; got != "" {
		t.Errorf("state photoUrl after delete = %q, want empty", got)
	}

	// Deleting again on an existing person is a no-op success.
	status, _, _ = e.request("DELETE", personPhoto, nil)
	if status != http.StatusNoContent {
		t.Errorf("second delete = %d, want 204", status)
	}
	// Unknown entity is 404.
	status, _, _ = e.request("DELETE", "/api/admin/people/9999/photo", nil)
	if status != http.StatusNotFound {
		t.Errorf("delete unknown person photo = %d, want 404", status)
	}
	status, _, _ = e.request("DELETE", "/api/admin/teams/9999/photo", nil)
	if status != http.StatusNotFound {
		t.Errorf("delete unknown team photo = %d, want 404", status)
	}

	// Team photo deletes cleanly too.
	status, _, _ = e.request("DELETE", teamPhoto, nil)
	if status != http.StatusNoContent {
		t.Errorf("delete team photo = %d, want 204", status)
	}
	if got := teamInState(t, e.state(), reds).PhotoURL; got != "" {
		t.Errorf("team state photoUrl after delete = %q, want empty", got)
	}

	// Unauthenticated delete is rejected.
	saved := e.auth
	e.auth = nil
	status, _, _ = e.request("DELETE", personPhoto, nil)
	e.auth = saved
	if status != http.StatusUnauthorized {
		t.Errorf("unauthenticated delete = %d, want 401", status)
	}
}

func TestAPIVersion(t *testing.T) {
	e := newEnv(t)

	saved := Version
	Version = "test-1.2.3"
	t.Cleanup(func() { Version = saved })

	status, hdr, body := e.getWithHeaders("/api/version", "")
	if status != http.StatusOK {
		t.Fatalf("GET /api/version = %d, want 200 (%s)", status, body)
	}
	if ct := hdr.Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Errorf("Content-Type = %q, want application/json; charset=utf-8", ct)
	}
	got := decodeBody[map[string]string](t, body)
	if got["version"] != Version {
		t.Errorf("version = %q, want %q", got["version"], Version)
	}
}

func (e *env) createPersonWithEmail(name, email string) store.Person {
	e.t.Helper()
	status, data, _ := e.request("POST", "/api/admin/people", map[string]string{"name": name, "email": email})
	if status != http.StatusCreated {
		e.t.Fatalf("create person %q <%s>: status %d body %s", name, email, status, data)
	}
	return decodeBody[store.Person](e.t, data)
}

func TestPersonEmailAPI(t *testing.T) {
	e := newEnv(t)
	e.login()

	alice := e.createPersonWithEmail("Alice", " alice@example.com ")
	if alice.Email != "alice@example.com" {
		t.Errorf("created email = %q, want trimmed", alice.Email)
	}
	if got := personInState(t, e.state(), alice.ID).Email; got != "alice@example.com" {
		t.Errorf("state email = %q", got)
	}
	status, data, _ := e.request("GET", "/api/admin/people", nil)
	if status != http.StatusOK {
		t.Fatalf("list people = %d (%s)", status, data)
	}
	var people []store.Person
	if err := json.Unmarshal(data, &people); err != nil {
		t.Fatalf("decode people list: %v (%s)", err, data)
	}
	found := false
	for _, p := range people {
		if p.ID == alice.ID {
			found = true
			if p.Email != "alice@example.com" {
				t.Errorf("list email = %q, want alice@example.com", p.Email)
			}
		}
	}
	if !found {
		t.Error("created person missing from GET /api/admin/people")
	}

	status, data, _ = e.request("PATCH", fmt.Sprintf("/api/admin/people/%d", alice.ID),
		map[string]string{"name": "Alicia", "email": "a@b.co"})
	if status != http.StatusOK {
		t.Fatalf("patch email = %d (%s)", status, data)
	}
	patched := decodeBody[store.Person](t, data)
	if patched.Name != "Alicia" || patched.Email != "a@b.co" {
		t.Errorf("patched = %+v", patched)
	}

	// Empty email is allowed and clears the address.
	status, data, _ = e.request("PATCH", fmt.Sprintf("/api/admin/people/%d", alice.ID),
		map[string]string{"name": "Alicia", "email": ""})
	if status != http.StatusOK || decodeBody[store.Person](t, data).Email != "" {
		t.Errorf("clear email = %d (%s)", status, data)
	}

	// Invalid email is rejected.
	status, data, _ = e.request("POST", "/api/admin/people",
		map[string]string{"name": "Bob", "email": "not-an-email"})
	if status != http.StatusBadRequest {
		t.Errorf("invalid email create = %d, want 400 (%s)", status, data)
	}
	if got := decodeBody[map[string]string](t, data); got["error"] == "" {
		t.Error("invalid email error message is empty")
	}

	// Over 254 runes is rejected.
	longEmail := strings.Repeat("x", 250) + "@example.com"
	status, data, _ = e.request("POST", "/api/admin/people",
		map[string]string{"name": "Long Email", "email": longEmail})
	if status != http.StatusBadRequest {
		t.Errorf("long email create = %d, want 400 (%s)", status, data)
	}

	// Unauthenticated listing is rejected.
	status, _ = e.requestAs("GET", "/api/admin/people", nil, nil)
	if status != http.StatusUnauthorized {
		t.Errorf("unauthenticated list people = %d, want 401", status)
	}
}

func TestAdminPutUpdatesAndTeamList(t *testing.T) {
	e := newEnv(t)
	e.login()

	alice := e.createPersonWithEmail("Alice", "alice@example.com")
	reds := e.createTeam("Reds", alice.ID)

	// PUT mirrors PATCH for people so the console's inline editor works.
	status, data, _ := e.request("PUT", fmt.Sprintf("/api/admin/people/%d", alice.ID),
		map[string]string{"name": "Alicia", "email": "a@b.co"})
	if status != http.StatusOK {
		t.Fatalf("put person = %d (%s)", status, data)
	}
	person := decodeBody[store.Person](t, data)
	if person.Name != "Alicia" || person.Email != "a@b.co" {
		t.Errorf("put person = %+v, want Alicia <a@b.co>", person)
	}

	status, data, _ = e.request("PUT", "/api/admin/people/9999", map[string]string{"name": "Ghost"})
	if status != http.StatusNotFound {
		t.Errorf("put missing person = %d, want 404 (%s)", status, data)
	}
	status, _ = e.requestAs("PUT", fmt.Sprintf("/api/admin/people/%d", alice.ID),
		map[string]string{"name": "Anon"}, nil)
	if status != http.StatusUnauthorized {
		t.Errorf("unauthenticated put person = %d, want 401", status)
	}

	// PUT mirrors PATCH for teams, including member replacement.
	status, data, _ = e.request("PUT", fmt.Sprintf("/api/admin/teams/%d", reds),
		map[string]any{"name": "Blues", "memberIds": []int64{alice.ID}})
	if status != http.StatusOK {
		t.Fatalf("put team = %d (%s)", status, data)
	}
	team := decodeBody[store.Team](t, data)
	if team.Name != "Blues" || len(team.MemberIDs) != 1 || team.MemberIDs[0] != alice.ID {
		t.Errorf("put team = %+v, want Blues with member %d", team, alice.ID)
	}

	status, data, _ = e.request("PUT", "/api/admin/teams/9999", map[string]any{"name": "Ghost"})
	if status != http.StatusNotFound {
		t.Errorf("put missing team = %d, want 404 (%s)", status, data)
	}

	// GET /api/admin/teams mirrors the people list shape.
	status, data, _ = e.request("GET", "/api/admin/teams", nil)
	if status != http.StatusOK {
		t.Fatalf("list teams = %d (%s)", status, data)
	}
	var teams []store.Team
	if err := json.Unmarshal(data, &teams); err != nil {
		t.Fatalf("decode teams list: %v (%s)", err, data)
	}
	var listed *store.Team
	for i := range teams {
		if teams[i].ID == reds {
			listed = &teams[i]
		}
	}
	if listed == nil {
		t.Fatalf("team %d missing from GET /api/admin/teams", reds)
	}
	if listed.Name != "Blues" || len(listed.MemberIDs) != 1 || listed.MemberIDs[0] != alice.ID {
		t.Errorf("listed team = %+v, want Blues with member %d", *listed, alice.ID)
	}

	status, _ = e.requestAs("GET", "/api/admin/teams", nil, nil)
	if status != http.StatusUnauthorized {
		t.Errorf("unauthenticated list teams = %d, want 401", status)
	}

	// An id path is not a collection path: GET is not implemented there.
	status, _, _ = e.request("GET", "/api/admin/teams/1", nil)
	if status != http.StatusMethodNotAllowed {
		t.Errorf("GET /api/admin/teams/1 = %d, want 405", status)
	}
}

func TestAdminPasswordChangeLoginReset(t *testing.T) {
	e := newEnv(t)
	e.login()

	// Wrong current password is rejected.
	status, data, _ := e.request("POST", "/api/admin/password",
		map[string]string{"currentPassword": "wrong", "newPassword": "brand-new"})
	if status != http.StatusUnauthorized {
		t.Fatalf("wrong current password = %d, want 401 (%s)", status, data)
	}

	// Too-short new password is rejected.
	status, data, _ = e.request("POST", "/api/admin/password",
		map[string]string{"currentPassword": "correct-horse", "newPassword": "abc"})
	if status != http.StatusBadRequest {
		t.Fatalf("short new password = %d, want 400 (%s)", status, data)
	}

	status, data, _ = e.request("POST", "/api/admin/password",
		map[string]string{"currentPassword": "correct-horse", "newPassword": "brand-new"})
	if status != http.StatusOK {
		t.Fatalf("change password = %d (%s)", status, data)
	}
	if got := decodeBody[map[string]bool](t, data); !got["ok"] || !got["hasOverride"] {
		t.Errorf("change response = %+v", got)
	}
	if pw, err := e.st.GetAdminPasswordOverride(context.Background()); err != nil || pw != "brand-new" {
		t.Errorf("stored override = %q, %v; want brand-new", pw, err)
	}

	// The session summary reports the override.
	status, data = e.requestAs("GET", "/api/admin/session", nil, e.auth)
	if got := decodeBody[map[string]bool](t, data); status != http.StatusOK || !got["hasPasswordOverride"] {
		t.Errorf("session after change = %d %+v", status, got)
	}

	// The environment password no longer logs in; the new one does.
	status, _, _ = e.request("POST", "/api/admin/login", map[string]string{"password": "correct-horse"})
	if status != http.StatusUnauthorized {
		t.Errorf("login with old password = %d, want 401", status)
	}
	status, data, cookies := e.request("POST", "/api/admin/login", map[string]string{"password": "brand-new"})
	if status != http.StatusNoContent {
		t.Fatalf("login with new password = %d (%s)", status, data)
	}
	found := false
	for _, c := range cookies {
		if c.Name == cookieName {
			e.auth = c
			found = true
		}
	}
	if !found {
		t.Fatal("login with new password did not set a session cookie")
	}

	// Reset via an authenticated session restores the environment password.
	status, data, _ = e.request("POST", "/api/admin/password/reset", map[string]any{})
	if status != http.StatusOK {
		t.Fatalf("reset via session = %d (%s)", status, data)
	}
	if got := decodeBody[map[string]bool](t, data); !got["ok"] || !got["resetToDefault"] {
		t.Errorf("reset response = %+v", got)
	}
	status, _, _ = e.request("POST", "/api/admin/login", map[string]string{"password": "correct-horse"})
	if status != http.StatusNoContent {
		t.Errorf("login after reset = %d, want 204", status)
	}
}

func TestAdminPasswordResetRecovery(t *testing.T) {
	e := newEnv(t)

	// Unauthenticated without a recovery password is rejected.
	status, data, _ := e.request("POST", "/api/admin/password/reset", map[string]any{})
	if status != http.StatusUnauthorized {
		t.Fatalf("reset without credentials = %d, want 401 (%s)", status, data)
	}
	if got := decodeBody[map[string]string](t, data); got["error"] != "invalid recovery password" {
		t.Errorf("error = %q, want invalid recovery password", got["error"])
	}

	// Wrong recovery password is rejected.
	status, _, _ = e.request("POST", "/api/admin/password/reset",
		map[string]string{"recoveryPassword": "nope", "newPassword": "recovered"})
	if status != http.StatusUnauthorized {
		t.Errorf("wrong recovery = %d, want 401", status)
	}

	// Correct recovery password sets a new password and logs the caller in.
	status, data, cookies := e.request("POST", "/api/admin/password/reset",
		map[string]string{"recoveryPassword": "correct-horse", "newPassword": "recovered"})
	if status != http.StatusOK {
		t.Fatalf("recovery reset = %d (%s)", status, data)
	}
	if got := decodeBody[map[string]bool](t, data); !got["ok"] || got["resetToDefault"] {
		t.Errorf("recovery response = %+v", got)
	}
	var session *http.Cookie
	for _, c := range cookies {
		if c.Name == cookieName {
			session = c
		}
	}
	if session == nil {
		t.Fatal("recovery reset did not issue a session cookie")
	}
	if status, _ := e.requestAs("GET", "/api/admin/session", nil, session); status != http.StatusOK {
		t.Errorf("session after recovery = %d", status)
	}
	status, _, _ = e.request("POST", "/api/admin/login", map[string]string{"password": "recovered"})
	if status != http.StatusNoContent {
		t.Errorf("login with recovered password = %d, want 204", status)
	}

	// Recovery reset with an empty new password clears the override.
	status, data, _ = e.request("POST", "/api/admin/password/reset",
		map[string]string{"recoveryPassword": "correct-horse"})
	if status != http.StatusOK {
		t.Fatalf("clear reset = %d (%s)", status, data)
	}
	if got := decodeBody[map[string]bool](t, data); !got["resetToDefault"] {
		t.Errorf("clear response = %+v", got)
	}
	status, _, _ = e.request("POST", "/api/admin/login", map[string]string{"password": "correct-horse"})
	if status != http.StatusNoContent {
		t.Errorf("login after clear = %d, want 204", status)
	}
}

func TestUmamiSettingsAndInjection(t *testing.T) {
	e := newEnv(t)

	// The tracker defaults are served even before configuring anything.
	status, data := e.requestAs("GET", "/api/admin/umami", nil, nil)
	if status != http.StatusUnauthorized {
		t.Fatalf("unauthenticated umami = %d, want 401", status)
	}

	e.login()
	status, data, _ = e.request("GET", "/api/admin/umami", nil)
	if status != http.StatusOK {
		t.Fatalf("get umami = %d (%s)", status, data)
	}
	defaults := decodeBody[store.UmamiSettings](t, data)
	if !defaults.Enabled || defaults.TrackerURL != "https://umami.vandijke.xyz" ||
		defaults.WebsiteID != "726a394e-0afb-4856-b6a1-af5ccb0532a9" || defaults.EnableAdminTracking {
		t.Errorf("defaults = %+v", defaults)
	}

	// Public page gets the tracker; admin page does not by default.
	status, _, body := e.getWithHeaders("/", "")
	if status != http.StatusOK {
		t.Fatalf("GET / = %d", status)
	}
	wantScript := `<script defer src="https://umami.vandijke.xyz/script.js" data-website-id="726a394e-0afb-4856-b6a1-af5ccb0532a9"></script>`
	if !strings.Contains(string(body), wantScript) {
		t.Errorf("index page missing default tracker script: %s", body)
	}
	if !strings.Contains(string(body), "</head>") || strings.Index(string(body), "data-website-id=") > strings.Index(string(body), "</head>") {
		t.Errorf("tracker not injected before </head>: %s", body)
	}
	_, _, adminBody := e.getWithHeaders("/admin", "")
	if strings.Contains(string(adminBody), "data-website-id=") {
		t.Errorf("admin page tracked without opt-in: %s", adminBody)
	}

	// Update trims the URL and enables admin tracking.
	status, data, _ = e.request("PUT", "/api/admin/umami", map[string]any{
		"enabled":             true,
		"trackerUrl":          "  https://analytics.example/  ",
		"websiteId":           " site-1 ",
		"enableAdminTracking": true,
	})
	if status != http.StatusOK {
		t.Fatalf("put umami = %d (%s)", status, data)
	}
	updated := decodeBody[store.UmamiSettings](t, data)
	if updated.TrackerURL != "https://analytics.example" || updated.WebsiteID != "site-1" || !updated.EnableAdminTracking {
		t.Errorf("updated = %+v", updated)
	}
	// The update is persisted and readable again.
	status, data, _ = e.request("GET", "/api/admin/umami", nil)
	if status != http.StatusOK {
		t.Fatalf("re-get umami = %d (%s)", status, data)
	}
	if got := decodeBody[store.UmamiSettings](t, data); got != updated {
		t.Errorf("persisted settings = %+v, want %+v", got, updated)
	}

	_, _, body = e.getWithHeaders("/", "")
	if !strings.Contains(string(body), `src="https://analytics.example/script.js"`) ||
		!strings.Contains(string(body), `data-website-id="site-1"`) {
		t.Errorf("index tracker not updated: %s", body)
	}
	_, _, adminBody = e.getWithHeaders("/admin", "")
	if !strings.Contains(string(adminBody), `data-website-id="site-1"`) {
		t.Errorf("admin tracker missing after opt-in: %s", adminBody)
	}

	// Disabling removes the tracker everywhere.
	status, data, _ = e.request("PUT", "/api/admin/umami", map[string]any{
		"enabled":             false,
		"trackerUrl":          "https://analytics.example",
		"websiteId":           "site-1",
		"enableAdminTracking": true,
	})
	if status != http.StatusOK {
		t.Fatalf("disable umami = %d (%s)", status, data)
	}
	_, _, body = e.getWithHeaders("/", "")
	if strings.Contains(string(body), "data-website-id=") {
		t.Errorf("disabled tracker still injected: %s", body)
	}
}

func TestReplaceScoresScopedToTask(t *testing.T) {
	e := newEnv(t)
	e.login()

	alice := e.createPerson("Alice")
	bob := e.createPerson("Bob")
	ep := e.createEpisode(1, "One")
	taskA := e.createTask(ep, "Task A")
	taskB := e.createTask(ep, "Task B")

	e.addScores(
		map[string]any{"episodeId": ep, "taskId": taskA, "personId": alice, "teamId": nil, "points": 5},
		map[string]any{"episodeId": ep, "taskId": taskB, "personId": bob, "teamId": nil, "points": 3},
		personEntry(ep, alice, 1),
	)

	// Replace only task A via the episode-scoped endpoint.
	status, data, _ := e.request("PUT", fmt.Sprintf("/api/admin/episodes/%d/scores", ep), map[string]any{
		"entries": []map[string]any{
			{"taskId": taskA, "personId": bob, "points": 7},
		},
	})
	if status != http.StatusOK {
		t.Fatalf("replace episode task A = %d (%s)", status, data)
	}
	if got := decodeBody[map[string]int](t, data); got["created"] != 1 {
		t.Errorf("created = %d, want 1", got["created"])
	}

	scores := e.state().Scores
	if len(scores) != 3 {
		t.Fatalf("scores after task A replace = %d, want 3: %+v", len(scores), scores)
	}
	find := func(taskID *int64, personID int64) (int64, bool) {
		for _, sc := range scores {
			if sc.PersonID != nil && *sc.PersonID == personID {
				if taskID == nil && sc.TaskID == nil {
					return sc.Points, true
				}
				if taskID != nil && sc.TaskID != nil && *sc.TaskID == *taskID {
					return sc.Points, true
				}
			}
		}
		return 0, false
	}
	if pts, ok := find(&taskA, bob); !ok || pts != 7 {
		t.Errorf("task A Bob = %d/%v, want 7", pts, ok)
	}
	if pts, ok := find(&taskB, bob); !ok || pts != 3 {
		t.Errorf("task B Bob = %d/%v, want 3 (must be preserved)", pts, ok)
	}
	if pts, ok := find(nil, alice); !ok || pts != 1 {
		t.Errorf("episode-level Alice = %d/%v, want 1", pts, ok)
	}

	// Replace only task B via the task-scoped endpoint.
	status, data, _ = e.request("PUT", fmt.Sprintf("/api/admin/tasks/%d/scores", taskB), map[string]any{
		"entries": []map[string]any{
			{"personId": alice, "points": 4},
		},
	})
	if status != http.StatusOK {
		t.Fatalf("replace task B = %d (%s)", status, data)
	}
	scores = e.state().Scores
	if len(scores) != 3 {
		t.Fatalf("scores after task B replace = %d, want 3", len(scores))
	}
	if pts, ok := find(&taskA, bob); !ok || pts != 7 {
		t.Errorf("task A Bob after B replace = %d/%v, want 7", pts, ok)
	}
	if pts, ok := find(&taskB, alice); !ok || pts != 4 {
		t.Errorf("task B Alice = %d/%v, want 4", pts, ok)
	}
	if _, ok := find(&taskB, bob); ok {
		t.Error("stale task B Bob score survived")
	}
	if pts, ok := find(nil, alice); !ok || pts != 1 {
		t.Errorf("episode-level Alice after B replace = %d/%v, want 1", pts, ok)
	}

	// Unknown task is rejected with 404.
	status, data, _ = e.request("PUT", "/api/admin/tasks/9999/scores", map[string]any{"entries": []map[string]any{}})
	if status != http.StatusNotFound {
		t.Errorf("unknown task replace = %d, want 404 (%s)", status, data)
	}

	// Wrong method on a scoped route is 405, not 404.
	status, data, _ = e.request("GET", fmt.Sprintf("/api/admin/tasks/%d/scores", taskB), nil)
	if status != http.StatusMethodNotAllowed {
		t.Errorf("GET task scores = %d, want 405 (%s)", status, data)
	}
}

func TestTaskSeriesAndDistributionAPI(t *testing.T) {
	e := newEnv(t)
	e.login()

	alice := e.createPerson("Alice")
	ep := e.createEpisode(1, "One")
	taskA := e.createTask(ep, "Task A")
	taskB := e.createTask(ep, "Task B")

	e.addScores(
		map[string]any{"episodeId": ep, "taskId": taskA, "personId": alice, "teamId": nil, "points": 5},
		map[string]any{"episodeId": ep, "taskId": taskB, "personId": alice, "teamId": nil, "points": 3},
	)

	st := e.state()
	if len(st.TaskEpisodeDistribution) != 1 {
		t.Fatalf("taskEpisodeDistribution = %d rows, want 1", len(st.TaskEpisodeDistribution))
	}
	k := func(id int64) string { return fmt.Sprintf("%d", id) }
	row := st.TaskEpisodeDistribution[0]
	if row.Points[k(taskA)] != 5 || row.Points[k(taskB)] != 3 {
		t.Errorf("task distribution = %+v", row.Points)
	}

	// Replacing only task A leaves task B's per-task points untouched.
	status, data, _ := e.request("PUT", fmt.Sprintf("/api/admin/tasks/%d/scores", taskA), map[string]any{
		"entries": []map[string]any{{"personId": alice, "points": 9}},
	})
	if status != http.StatusOK {
		t.Fatalf("replace task A = %d (%s)", status, data)
	}
	st = e.state()
	row = st.TaskEpisodeDistribution[0]
	if row.Points[k(taskA)] != 9 || row.Points[k(taskB)] != 3 {
		t.Errorf("task distribution after replace = %+v, want A=9 B=3", row.Points)
	}
	if len(st.TaskSeries) != 1 || st.TaskSeries[0].Points[k(taskA)] != 9 {
		t.Errorf("task series after replace = %+v", st.TaskSeries)
	}
}

func TestTaskSeriesIncludesIndividualAndTeamScoresAPI(t *testing.T) {
	e := newEnv(t)
	e.login()

	alice := e.createPerson("Alice")
	bob := e.createPerson("Bob")
	reds := e.createTeam("Reds", alice, bob)
	ep := e.createEpisode(1, "One")
	taskA := e.createTask(ep, "Task A")
	taskB := e.createTask(ep, "Task B")

	e.addScores(
		map[string]any{"episodeId": ep, "taskId": taskA, "personId": alice, "teamId": nil, "points": 5},
		map[string]any{"episodeId": ep, "taskId": taskA, "personId": nil, "teamId": reds, "points": 4},
		map[string]any{"episodeId": ep, "taskId": taskB, "personId": bob, "teamId": nil, "points": 3},
	)

	st := e.state()
	k := func(id int64) string { return fmt.Sprintf("%d", id) }
	if len(st.TaskEpisodeDistribution) != 1 || len(st.TaskSeries) != 1 {
		t.Fatalf("task rows = %d/%d, want 1/1", len(st.TaskEpisodeDistribution), len(st.TaskSeries))
	}
	if got := st.TaskEpisodeDistribution[0].Points[k(taskA)]; got != 9 {
		t.Errorf("task A points = %d, want 9 (individual 5 + team 4)", got)
	}
	if got := st.TaskSeries[0].Points[k(taskA)]; got != 9 {
		t.Errorf("task A series = %d, want 9", got)
	}
	if got := st.EpisodeDistribution[0].Points[k(alice)]; got != 9 {
		t.Errorf("Alice episode points = %d, want 9", got)
	}
	if got := st.TeamEpisodeDistribution[0].Points[k(reds)]; got != 12 {
		t.Errorf("Reds episode points = %d, want 12", got)
	}
	if len(st.Leaderboard.Teams) != 1 || st.Leaderboard.Teams[0].TotalPoints != 12 {
		t.Errorf("team leaderboard = %+v, want total 12", st.Leaderboard.Teams)
	}
}

// ---------- admin: backups ----------

func TestBackupAPI(t *testing.T) {
	e := newEnv(t)
	e.login()

	// Unauthenticated list is rejected.
	if status, _ := e.requestAs("GET", "/api/admin/backups", nil, nil); status != http.StatusUnauthorized {
		t.Errorf("unauthenticated backups = %d, want 401", status)
	}

	status, data := e.requestAs("GET", "/api/admin/backups", nil, e.auth)
	if status != http.StatusOK {
		t.Fatalf("list backups = %d (%s)", status, data)
	}
	listed := decodeBody[struct {
		Backups []store.BackupInfo `json:"backups"`
	}](t, data)
	if listed.Backups == nil || len(listed.Backups) != 0 {
		t.Errorf("initial backups = %+v, want empty array", listed.Backups)
	}

	status, data, _ = e.request("POST", "/api/admin/backups", nil)
	if status != http.StatusCreated {
		t.Fatalf("create backup = %d (%s)", status, data)
	}
	created := decodeBody[struct {
		Backup store.BackupInfo `json:"backup"`
	}](t, data)
	if created.Backup.Name == "" || created.Backup.SizeBytes <= 0 {
		t.Fatalf("created backup = %+v", created.Backup)
	}

	status, data, _ = e.request("GET", "/api/admin/backups/"+created.Backup.Name, nil)
	if status != http.StatusOK {
		t.Fatalf("download backup = %d (%s)", status, data)
	}
	if len(data) != int(created.Backup.SizeBytes) {
		t.Errorf("downloaded %d bytes, want %d", len(data), created.Backup.SizeBytes)
	}

	// Filename validation rejects arbitrary names with 400.
	for _, bad := range []string{"not-a-backup.db", "taskmaster.db", "taskmaster-2026.db"} {
		status, data, _ = e.request("GET", "/api/admin/backups/"+bad, nil)
		if status != http.StatusBadRequest {
			t.Errorf("download %q = %d, want 400 (%s)", bad, status, data)
		}
	}
}

// ---------- admin: undo ----------

func TestUndoAPI(t *testing.T) {
	e := newEnv(t)
	e.login()

	// Empty journal.
	status, data := e.requestAs("POST", "/api/admin/undo", nil, e.auth)
	if status != http.StatusConflict {
		t.Fatalf("undo empty = %d, want 409 (%s)", status, data)
	}
	if got := decodeBody[map[string]string](t, data); got["error"] != "nothing to undo" {
		t.Errorf("error = %q, want nothing to undo", got["error"])
	}

	alice := e.createPerson("Alice")
	ep := e.createEpisode(1, "One")
	task := e.createTask(ep, "Task")
	e.addScores(map[string]any{"episodeId": ep, "taskId": task, "personId": alice, "teamId": nil, "points": 5})

	status, data, _ = e.request("PUT", fmt.Sprintf("/api/admin/tasks/%d/scores", task), map[string]any{
		"entries": []map[string]any{{"personId": alice, "points": 9}},
	})
	if status != http.StatusOK {
		t.Fatalf("replace task scores = %d (%s)", status, data)
	}

	status, data, _ = e.request("POST", "/api/admin/undo", nil)
	if status != http.StatusOK {
		t.Fatalf("undo = %d (%s)", status, data)
	}
	undone := decodeBody[struct {
		OK     bool `json:"ok"`
		Undone struct {
			Kind    string `json:"kind"`
			ScopeID int64  `json:"scopeId"`
			At      string `json:"at"`
		} `json:"undone"`
	}](t, data)
	if !undone.OK || undone.Undone.Kind != "task_scores" || undone.Undone.ScopeID != task || undone.Undone.At == "" {
		t.Errorf("undo response = %+v", undone)
	}

	st := e.state()
	if len(st.Scores) != 1 || st.Scores[0].Points != 5 {
		t.Errorf("scores after undo = %+v, want original 5", st.Scores)
	}

	// The newest entry is now undone.
	status, data, _ = e.request("POST", "/api/admin/undo", nil)
	if status != http.StatusConflict {
		t.Errorf("second undo = %d, want 409 (%s)", status, data)
	}
}

// ---------- admin: export / import ----------

func TestExportImportAPI(t *testing.T) {
	e := newEnv(t)
	e.login()

	alice := e.createPerson("Alice")
	ep := e.createEpisode(1, "Pilot")
	task := e.createTask(ep, "Prize")
	e.addScores(map[string]any{"episodeId": ep, "taskId": task, "personId": alice, "teamId": nil, "points": 6})

	// Make the password override visible without leaking it.
	if status, data, _ := e.request("POST", "/api/admin/password", map[string]string{
		"newPassword": "super-secret-pass",
	}); status != http.StatusOK {
		t.Fatalf("set password = %d (%s)", status, data)
	}

	status, data, _ := e.request("GET", "/api/admin/export", nil)
	if status != http.StatusOK {
		t.Fatalf("export = %d (%s)", status, data)
	}
	raw := string(data)
	for _, leak := range []string{"super-secret-pass", "password_override", "photoData", "photo_data", "photoUrl"} {
		if strings.Contains(raw, leak) {
			t.Errorf("export contains forbidden %q", leak)
		}
	}
	exported := decodeBody[store.Export](t, data)
	if exported.App != "taskmaster" || exported.Version == "" || exported.ExportedAt.IsZero() {
		t.Errorf("export metadata = %+v", exported)
	}
	if len(exported.People) != 1 || exported.People[0].Name != "Alice" || exported.People[0].Email != "" {
		t.Errorf("export people = %+v", exported.People)
	}
	if !exported.Settings.AdminPasswordOverridden || exported.Settings.Ranking.TieBreak != "wins" {
		t.Errorf("export settings = %+v", exported.Settings)
	}

	// confirm is mandatory.
	status, data, _ = e.request("POST", "/api/admin/import", map[string]any{
		"mode": "replace", "data": exported,
	})
	if status != http.StatusBadRequest {
		t.Fatalf("import without confirm = %d, want 400 (%s)", status, data)
	}
	if got := decodeBody[map[string]string](t, data); got["error"] != "import requires confirm:true" {
		t.Errorf("error = %q, want import requires confirm:true", got["error"])
	}

	// Invalid referential integrity is rejected and leaves the DB untouched.
	bad := store.Export{
		People:   []store.ExportPerson{{ID: 1, Name: "Zoe"}},
		Episodes: []store.ExportEpisode{{ID: 1, Number: 1, Name: "New"}},
		Scores: []store.Score{{
			ID: 1, EpisodeID: 1, PersonID: ptrInt64(999), Points: 1,
		}},
	}
	status, data, _ = e.request("POST", "/api/admin/import", map[string]any{
		"confirm": true, "mode": "replace", "data": bad,
	})
	if status != http.StatusBadRequest {
		t.Fatalf("invalid import = %d, want 400 (%s)", status, data)
	}
	before := e.state()
	if len(before.People) != 1 || before.People[0].Name != "Alice" {
		t.Errorf("invalid import changed people: %+v", before.People)
	}

	// Happy import.
	replacement := store.Export{
		People:   []store.ExportPerson{{ID: 10, Name: "Zoe", Email: "zoe@example.test"}},
		Episodes: []store.ExportEpisode{{ID: 20, Number: 1, Name: "Imported"}},
		Scores:   []store.Score{},
	}
	status, data, _ = e.request("POST", "/api/admin/import", map[string]any{
		"confirm": true, "mode": "replace", "data": replacement,
	})
	if status != http.StatusOK {
		t.Fatalf("import = %d (%s)", status, data)
	}
	counts := decodeBody[struct {
		OK       bool               `json:"ok"`
		Imported store.ImportCounts `json:"imported"`
	}](t, data)
	if !counts.OK || counts.Imported.People != 1 || counts.Imported.Episodes != 1 {
		t.Errorf("import response = %+v", counts)
	}
	st := e.state()
	if len(st.People) != 1 || st.People[0].Name != "Zoe" {
		t.Errorf("state after import = %+v", st.People)
	}

	// The import is undoable.
	status, data, _ = e.request("POST", "/api/admin/undo", nil)
	if status != http.StatusOK {
		t.Fatalf("undo import = %d (%s)", status, data)
	}
	st = e.state()
	if len(st.People) != 1 || st.People[0].Name != "Alice" || len(st.Scores) != 1 || st.Scores[0].Points != 6 {
		t.Errorf("state after import undo = %+v / %+v", st.People, st.Scores)
	}
}

func ptrInt64(v int64) *int64 { return &v }

// ---------- admin: ranking ----------

func TestRankingAPI(t *testing.T) {
	e := newEnv(t)
	e.login()

	status, data := e.requestAs("GET", "/api/admin/ranking", nil, e.auth)
	if status != http.StatusOK {
		t.Fatalf("get ranking = %d (%s)", status, data)
	}
	if got := decodeBody[store.RankingSettings](t, data); got.TieBreak != "wins" {
		t.Errorf("default tieBreak = %q, want wins", got.TieBreak)
	}

	alice := e.createPerson("Alice")
	bob := e.createPerson("Bob")
	ep1 := e.createEpisode(1, "One")
	ep2 := e.createEpisode(2, "Two")
	ep3 := e.createEpisode(3, "Three")
	e.addScores(
		personEntry(ep1, alice, 10),
		personEntry(ep2, bob, 3),
		personEntry(ep3, bob, 7),
	)

	st := e.state()
	if st.Leaderboard.Individuals[0].Name != "Bob" {
		t.Errorf("wins order first = %q, want Bob", st.Leaderboard.Individuals[0].Name)
	}

	status, data, _ = e.request("PUT", "/api/admin/ranking", map[string]string{"tieBreak": "name"})
	if status != http.StatusOK {
		t.Fatalf("set ranking = %d (%s)", status, data)
	}
	if got := decodeBody[store.RankingSettings](t, data); got.TieBreak != "name" {
		t.Errorf("updated tieBreak = %q, want name", got.TieBreak)
	}
	st = e.state()
	if st.Leaderboard.Individuals[0].Name != "Alice" {
		t.Errorf("name order first = %q, want Alice", st.Leaderboard.Individuals[0].Name)
	}

	status, data, _ = e.request("PUT", "/api/admin/ranking", map[string]string{"tieBreak": "bogus"})
	if status != http.StatusBadRequest {
		t.Errorf("invalid tieBreak = %d, want 400 (%s)", status, data)
	}
}
