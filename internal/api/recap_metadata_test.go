package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"taskmaster/internal/store"
)

// recapTestIndex mirrors the production head so metadata rewrites are tested
// against the real title and description tags.
const recapTestIndex = `<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>Taskmaster Points — The points table</title>
  <meta name="description" content="Every task, every tantrum, every point — the running Taskmaster scoreboard.">
  <meta name="theme-color" content="#0b0b0b">
</head>
<body>index</body>
</html>`

func newRecapEnv(t *testing.T) *env {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { st.Close() })

	web := fstest.MapFS{
		"index.html": &fstest.MapFile{Data: []byte(recapTestIndex)},
		"admin.html": &fstest.MapFile{Data: []byte(`<html><head><title>Admin</title></head><body>admin</body></html>`)},
	}
	srv := httptest.NewServer(New(st, "correct-horse", web).Handler())
	t.Cleanup(srv.Close)
	return &env{t: t, srv: srv, client: srv.Client(), st: st}
}

func (e *env) getWithHeadersMap(path string, headers map[string]string) (int, []byte) {
	e.t.Helper()
	req, err := http.NewRequest("GET", e.srv.URL+path, nil)
	if err != nil {
		e.t.Fatalf("new request: %v", err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := e.client.Do(req)
	if err != nil {
		e.t.Fatalf("GET %s: %v", path, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		e.t.Fatalf("read %s: %v", path, err)
	}
	return resp.StatusCode, data
}

func assertGenericMetadata(t *testing.T, body []byte) {
	t.Helper()
	page := string(body)
	if !strings.Contains(page, "<title>Taskmaster Points — The points table</title>") {
		t.Errorf("generic title missing: %s", page)
	}
	if !strings.Contains(page, `name="description" content="Every task, every tantrum`) {
		t.Errorf("generic description missing: %s", page)
	}
	if strings.Contains(page, "og:title") || strings.Contains(page, "twitter:card") || strings.Contains(page, `rel="canonical"`) {
		t.Errorf("generic page unexpectedly has sharing metadata: %s", page)
	}
}

func TestRecapMetadataValid(t *testing.T) {
	e := newRecapEnv(t)
	e.login()
	const rawName = `The <Best> & "Worst"`
	id := e.createEpisode(1, rawName)

	status, body := e.getWithHeadersMap("/?recap="+recapID(id)+"&utm_source=share", nil)
	if status != http.StatusOK {
		t.Fatalf("recap GET = %d", status)
	}
	page := string(body)

	wantTitle := "<title>Episode 1 recap — Taskmaster Points</title>"
	if !strings.Contains(page, wantTitle) {
		t.Errorf("missing recap title %q: %s", wantTitle, page)
	}
	for _, want := range []string{
		`<meta property="og:type" content="website">`,
		`<meta property="og:title" content="Episode 1 recap — Taskmaster Points">`,
		`<meta name="twitter:card" content="summary">`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("missing %q: %s", want, page)
		}
	}

	escapedName := "The &lt;Best&gt; &amp; &#34;Worst&#34;"
	if !strings.Contains(page, escapedName) {
		t.Errorf("episode name not HTML-escaped: %s", page)
	}
	if strings.Contains(page, rawName) {
		t.Errorf("raw episode name leaked into page: %s", page)
	}
	if !strings.Contains(page, "Episode 1 recap: "+escapedName) {
		t.Errorf("description does not contain escaped episode name: %s", page)
	}

	wantURL := e.srv.URL + "/?recap=" + recapID(id)
	if !strings.Contains(page, `<link rel="canonical" href="`+wantURL+`">`) {
		t.Errorf("canonical link = missing or wrong, want %s: %s", wantURL, page)
	}
	if !strings.Contains(page, `<meta property="og:url" content="`+wantURL+`">`) {
		t.Errorf("og:url = missing or wrong, want %s: %s", wantURL, page)
	}
	if strings.Contains(page, "utm_source") {
		t.Errorf("canonical URL leaked unrelated query parameters: %s", page)
	}
}

func TestRecapMetadataForwardedProto(t *testing.T) {
	e := newRecapEnv(t)
	e.login()
	id := e.createEpisode(3, "Proto Episode")

	status, body := e.getWithHeadersMap("/?recap="+recapID(id), map[string]string{"X-Forwarded-Proto": "https"})
	if status != http.StatusOK {
		t.Fatalf("recap GET = %d", status)
	}
	wantURL := strings.Replace(e.srv.URL, "http://", "https://", 1) + "/?recap=" + recapID(id)
	if !strings.Contains(string(body), `<link rel="canonical" href="`+wantURL+`">`) {
		t.Errorf("forwarded https canonical missing, want %s: %s", wantURL, body)
	}

	// An unrecognised forwarded protocol falls back to TLS detection (http here).
	status, body = e.getWithHeadersMap("/?recap="+recapID(id), map[string]string{"X-Forwarded-Proto": "ftp"})
	if status != http.StatusOK {
		t.Fatalf("recap GET = %d", status)
	}
	wantURL = e.srv.URL + "/?recap=" + recapID(id)
	if !strings.Contains(string(body), `<link rel="canonical" href="`+wantURL+`">`) {
		t.Errorf("invalid forwarded proto did not fall back, want %s: %s", wantURL, body)
	}
}

func TestRecapMetadataFallsBackToGeneric(t *testing.T) {
	e := newRecapEnv(t)
	e.login()
	id := e.createEpisode(2, "Known Episode")

	cases := []string{
		"/?recap=abc",
		"/?recap=1.5",
		"/?recap=0",
		"/?recap=-1",
		"/?recap=",
		"/?recap=999999",
		"/?recap=" + recapID(id) + "&view=live",
		"/",
	}
	for _, path := range cases {
		status, body := e.getWithHeadersMap(path, nil)
		if status != http.StatusOK {
			t.Errorf("GET %s = %d, want 200", path, status)
			continue
		}
		page := string(body)
		if strings.Contains(page, "og:title") {
			t.Errorf("GET %s kept recap metadata: %s", path, page)
			continue
		}
		if !strings.Contains(page, "<title>Taskmaster Points — The points table</title>") {
			t.Errorf("GET %s missing generic title: %s", path, page)
		}
	}
}

func TestRecapMetadataAdminUnaffected(t *testing.T) {
	e := newRecapEnv(t)
	e.login()
	id := e.createEpisode(4, "Admin Episode")

	status, body := e.getWithHeadersMap("/admin?recap="+recapID(id), nil)
	if status != http.StatusOK {
		t.Fatalf("admin GET = %d", status)
	}
	page := string(body)
	if strings.Contains(page, "og:title") || strings.Contains(page, "canonical") {
		t.Errorf("admin page received recap metadata: %s", page)
	}
	if !strings.Contains(page, "<title>Admin</title>") {
		t.Errorf("admin page title changed: %s", page)
	}
}

func TestRecapMetadataStoreFailureFallsBack(t *testing.T) {
	e := newRecapEnv(t)
	e.login()
	id := e.createEpisode(5, "Broken Store Episode")

	if err := e.st.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}

	status, body := e.getWithHeadersMap("/?recap="+recapID(id), nil)
	if status != http.StatusOK {
		t.Fatalf("recap GET with failing store = %d, want 200", status)
	}
	assertGenericMetadata(t, body)
}

func TestRecapMetadataSeasonValid(t *testing.T) {
	e := newRecapEnv(t)
	e.login()
	e.createEpisode(1, "First")
	e.createEpisode(2, "Second")

	status, body := e.getWithHeadersMap("/?recap=season&utm_source=share", nil)
	if status != http.StatusOK {
		t.Fatalf("season recap GET = %d", status)
	}
	page := string(body)

	const wantTitle = "Season recap — Taskmaster Points"
	if !strings.Contains(page, "<title>"+wantTitle+"</title>") {
		t.Errorf("missing season title %q: %s", wantTitle, page)
	}
	if !strings.Contains(page, `<meta property="og:title" content="`+wantTitle+`">`) {
		t.Errorf("missing season og:title: %s", page)
	}
	const wantDescription = "All 2 episodes — tasks, scores and standout performances from Taskmaster Points."
	if !strings.Contains(page, wantDescription) {
		t.Errorf("missing season description %q: %s", wantDescription, page)
	}
	wantURL := e.srv.URL + "/?recap=season"
	if !strings.Contains(page, `<link rel="canonical" href="`+wantURL+`">`) {
		t.Errorf("season canonical = missing or wrong, want %s: %s", wantURL, page)
	}
	if !strings.Contains(page, `<meta property="og:url" content="`+wantURL+`">`) {
		t.Errorf("season og:url = missing or wrong, want %s: %s", wantURL, page)
	}
	if strings.Contains(page, "view=live") || strings.Contains(page, "utm_source") {
		t.Errorf("season metadata leaked unrelated query parameters: %s", page)
	}
}

func TestRecapMetadataSeasonEmptyStoreFallsBack(t *testing.T) {
	e := newRecapEnv(t)

	status, body := e.getWithHeadersMap("/?recap=season", nil)
	if status != http.StatusOK {
		t.Fatalf("season recap GET with empty store = %d, want 200", status)
	}
	assertGenericMetadata(t, body)
}

func TestRecapMetadataSeasonLiveFallsBack(t *testing.T) {
	e := newRecapEnv(t)
	e.login()
	e.createEpisode(1, "Live Episode")

	status, body := e.getWithHeadersMap("/?recap=season&view=live", nil)
	if status != http.StatusOK {
		t.Fatalf("season recap GET with view=live = %d, want 200", status)
	}
	assertGenericMetadata(t, body)
}

func TestRecapMetadataSeasonAdminUnaffected(t *testing.T) {
	e := newRecapEnv(t)
	e.login()
	e.createEpisode(1, "Admin Season Episode")
	e.createEpisode(2, "Admin Season Episode 2")

	status, body := e.getWithHeadersMap("/admin?recap=season", nil)
	if status != http.StatusOK {
		t.Fatalf("admin GET = %d", status)
	}
	page := string(body)
	if strings.Contains(page, "og:title") || strings.Contains(page, "canonical") {
		t.Errorf("admin page received season recap metadata: %s", page)
	}
	if !strings.Contains(page, "<title>Admin</title>") {
		t.Errorf("admin page title changed: %s", page)
	}
}

func recapID(v int64) string {
	return strconv.FormatInt(v, 10)
}

func TestRequestOriginValidation(t *testing.T) {
	cases := []struct {
		name   string
		host   string
		proto  string
		want   string
		wantOK bool
	}{
		{"plain", "example.com", "", "http://example.com", true},
		{"forwarded https", "example.com", "https", "https://example.com", true},
		{"forwarded http", "example.com", "http", "http://example.com", true},
		{"multi proto falls back", "example.com", "https,http", "http://example.com", true},
		{"empty host", "", "", "", false},
		{"host with path", "example.com/path", "", "", false},
		{"host with query", "example.com?x=1", "", "", false},
		{"host with space", "exa mple.com", "", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "/", nil)
			r.Host = tc.host
			if tc.proto != "" {
				r.Header.Set("X-Forwarded-Proto", tc.proto)
			}
			got, ok := requestOrigin(r)
			if ok != tc.wantOK || got != tc.want {
				t.Errorf("requestOrigin(%q, %q) = (%q, %v), want (%q, %v)", tc.host, tc.proto, got, ok, tc.want, tc.wantOK)
			}
		})
	}
}
