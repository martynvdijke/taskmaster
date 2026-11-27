package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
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
}

func newEnv(t *testing.T) *env {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { st.Close() })

	web := fstest.MapFS{
		"index.html":    &fstest.MapFile{Data: []byte("<html>index</html>")},
		"admin.html":    &fstest.MapFile{Data: []byte("<html>admin</html>")},
		"assets/app.js": &fstest.MapFile{Data: []byte("console.log('hi')")},
	}
	srv := httptest.NewServer(New(st, "correct-horse", web).Handler())
	t.Cleanup(srv.Close)
	return &env{t: t, srv: srv, client: srv.Client()}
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
