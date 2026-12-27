// Package api exposes the HTTP surface described in docs/API.md.
package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"io/fs"
	"log"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"

	"taskmaster/internal/store"
)

// Server wires the HTTP handlers to the store.
type Server struct {
	st             *store.Store
	password       string
	key            []byte
	mcpToken       string
	web            fs.FS
	mux            *http.ServeMux
	limiter        *loginLimiter
	trustedProxies []*net.IPNet
}

// Version is reported by GET /api/version. main sets it from main.Version.
var Version = "dev"

// New builds a Server. web is the embedded filesystem rooted at web/.
func New(st *store.Store, password string, web fs.FS) *Server {
	s := &Server{
		st:             st,
		password:       password,
		key:            sessionKey(password),
		mcpToken:       os.Getenv("TASKMASTER_MCP_TOKEN"),
		web:            web,
		mux:            http.NewServeMux(),
		limiter:        newLoginLimiter(),
		trustedProxies: trustedProxiesFromEnv(),
	}
	s.routes()
	return s
}

// Handler returns the root HTTP handler.
func (s *Server) Handler() http.Handler { return s.auditMiddleware(s.mux) }

func (s *Server) routes() {
	m := s.mux

	m.HandleFunc("GET /healthz", s.handleHealth)
	m.HandleFunc("GET /api/state", s.handleState)
	m.HandleFunc("GET /api/version", s.handleVersion)
	m.HandleFunc("GET /api/photos/{kind}/{id}", s.handleGetPhoto)

	// Read-only MCP server (Streamable HTTP, JSON-RPC 2.0). Protected by the
	// TASKMASTER_MCP_TOKEN bearer secret only, outside the cookie auth/CSRF paths.
	m.Handle("/api/mcp", s.requireMCPToken(http.HandlerFunc(s.handleMCP)))

	// Public auth endpoints (session is always answerable, login is the entry).
	m.HandleFunc("POST /api/admin/login", s.handleLogin)
	m.HandleFunc("GET /api/admin/session", s.handleSession)
	m.HandleFunc("POST /api/admin/password/reset", s.handleResetPassword)

	// Everything else under /api/admin requires a valid session.
	m.Handle("POST /api/admin/logout", s.requireAuth(http.HandlerFunc(s.handleLogout)))
	m.Handle("POST /api/admin/password", s.requireAuth(http.HandlerFunc(s.handleChangePassword)))
	m.Handle("GET /api/admin/umami", s.requireAuth(http.HandlerFunc(s.handleGetUmami)))
	m.Handle("PUT /api/admin/umami", s.requireAuth(http.HandlerFunc(s.handleUpdateUmami)))

	m.Handle("GET /api/admin/backups", s.requireAuth(http.HandlerFunc(s.handleListBackups)))
	m.Handle("POST /api/admin/backups", s.requireAuth(http.HandlerFunc(s.handleCreateBackup)))
	m.Handle("GET /api/admin/backups/{name}", s.requireAuth(http.HandlerFunc(s.handleDownloadBackup)))
	m.Handle("POST /api/admin/undo", s.requireAuth(http.HandlerFunc(s.handleUndo)))
	m.Handle("GET /api/admin/export", s.requireAuth(http.HandlerFunc(s.handleExport)))
	m.Handle("POST /api/admin/import", s.requireAuth(http.HandlerFunc(s.handleImport)))
	m.Handle("GET /api/admin/ranking", s.requireAuth(http.HandlerFunc(s.handleGetRanking)))
	m.Handle("PUT /api/admin/ranking", s.requireAuth(http.HandlerFunc(s.handleUpdateRanking)))
	m.Handle("GET /api/admin/audit", s.requireAuth(http.HandlerFunc(s.handleListAudit)))

	m.Handle("GET /api/admin/people", s.requireAuth(http.HandlerFunc(s.handleListPeople)))
	m.Handle("POST /api/admin/people", s.requireAuth(http.HandlerFunc(s.handleCreatePerson)))
	m.Handle("PATCH /api/admin/people/{id}", s.requireAuth(http.HandlerFunc(s.handleUpdatePerson)))
	m.Handle("PUT /api/admin/people/{id}", s.requireAuth(http.HandlerFunc(s.handleUpdatePerson)))
	m.Handle("DELETE /api/admin/people/{id}", s.requireAuth(http.HandlerFunc(s.handleDeletePerson)))
	m.Handle("POST /api/admin/people/{id}/photo", s.requireAuth(http.HandlerFunc(s.handleUploadPersonPhoto)))
	m.Handle("DELETE /api/admin/people/{id}/photo", s.requireAuth(http.HandlerFunc(s.handleDeletePersonPhoto)))

	m.Handle("GET /api/admin/teams", s.requireAuth(http.HandlerFunc(s.handleListTeams)))
	m.Handle("POST /api/admin/teams", s.requireAuth(http.HandlerFunc(s.handleCreateTeam)))
	m.Handle("PATCH /api/admin/teams/{id}", s.requireAuth(http.HandlerFunc(s.handleUpdateTeam)))
	m.Handle("PUT /api/admin/teams/{id}", s.requireAuth(http.HandlerFunc(s.handleUpdateTeam)))
	m.Handle("DELETE /api/admin/teams/{id}", s.requireAuth(http.HandlerFunc(s.handleDeleteTeam)))
	m.Handle("POST /api/admin/teams/{id}/photo", s.requireAuth(http.HandlerFunc(s.handleUploadTeamPhoto)))
	m.Handle("DELETE /api/admin/teams/{id}/photo", s.requireAuth(http.HandlerFunc(s.handleDeleteTeamPhoto)))

	m.Handle("POST /api/admin/episodes", s.requireAuth(http.HandlerFunc(s.handleCreateEpisode)))
	m.Handle("PATCH /api/admin/episodes/{id}", s.requireAuth(http.HandlerFunc(s.handleUpdateEpisode)))
	m.Handle("DELETE /api/admin/episodes/{id}", s.requireAuth(http.HandlerFunc(s.handleDeleteEpisode)))
	m.Handle("PUT /api/admin/episodes/{id}/scores", s.requireAuth(http.HandlerFunc(s.handleReplaceEpisodeScoresByID)))

	m.Handle("POST /api/admin/tasks", s.requireAuth(http.HandlerFunc(s.handleCreateTask)))
	m.Handle("DELETE /api/admin/tasks/{id}", s.requireAuth(http.HandlerFunc(s.handleDeleteTask)))
	m.Handle("PUT /api/admin/tasks/{id}/scores", s.requireAuth(http.HandlerFunc(s.handleReplaceTaskScores)))

	m.Handle("POST /api/admin/scores", s.requireAuth(http.HandlerFunc(s.handleCreateScores)))
	m.Handle("POST /api/admin/scores/replace-episode", s.requireAuth(http.HandlerFunc(s.handleReplaceEpisodeScores)))
	m.Handle("POST /api/admin/scores/import", s.requireAuth(http.HandlerFunc(s.handleImportScores)))
	m.Handle("DELETE /api/admin/scores/{id}", s.requireAuth(http.HandlerFunc(s.handleDeleteScore)))

	// Pages and assets.
	m.HandleFunc("GET /{$}", s.handleIndex)
	m.HandleFunc("GET /admin", s.handleAdmin)
	m.HandleFunc("GET /assets/{path...}", s.handleAsset)

	// JSON fallback for unknown or wrong-method API paths.
	m.Handle("/api/", http.HandlerFunc(s.handleAPIFallback))
}

// ---------- response helpers ----------

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if v == nil {
		return
	}
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("write json: %v", err)
	}
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func internalError(w http.ResponseWriter, err error) {
	log.Printf("internal error: %v", err)
	writeError(w, http.StatusInternalServerError, "internal server error")
}

// decodeJSON decodes the request body into v, writing a 400 on failure.
func decodeJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	defer r.Body.Close()
	dec := json.NewDecoder(io.LimitReader(r.Body, 4<<20))
	if err := dec.Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return false
	}
	return true
}

// respondError maps a store error onto an HTTP status.
func respondError(w http.ResponseWriter, err error) {
	var ve *store.ValidationError
	var ce *store.ConflictError
	switch {
	case err == nil:
		return
	case asValidation(err, &ve):
		writeError(w, http.StatusBadRequest, ve.Msg)
	case asConflict(err, &ce):
		writeError(w, http.StatusConflict, ce.Msg)
	case err == store.ErrNotFound:
		writeError(w, http.StatusNotFound, "not found")
	default:
		internalError(w, err)
	}
}

func asValidation(err error, target **store.ValidationError) bool {
	v, ok := err.(*store.ValidationError)
	if ok {
		*target = v
	}
	return ok
}

func asConflict(err error, target **store.ConflictError) bool {
	c, ok := err.(*store.ConflictError)
	if ok {
		*target = c
	}
	return ok
}

// pathID parses the {id} path value.
func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	raw := r.PathValue("id")
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "invalid id")
		return 0, false
	}
	return id, true
}

// ---------- pages ----------

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleVersion(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"version": Version})
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	s.servePage(w, r, "index.html")
}

func (s *Server) handleAdmin(w http.ResponseWriter, r *http.Request) {
	s.servePage(w, r, "admin.html")
}

func (s *Server) servePage(w http.ResponseWriter, r *http.Request, name string) {
	if s.web == nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	data, err := fs.ReadFile(s.web, name)
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if name == "index.html" {
		if meta, ok := s.recapMeta(r); ok {
			data = applyRecapMeta(data, meta)
		}
	}
	if script := s.umamiScript(name); script != "" {
		data = bytes.Replace(data, []byte("</head>"), []byte(script+"</head>"), 1)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	w.Write(data)
}

// recapMeta is the crawler-visible metadata for a public episode recap.
type recapMeta struct {
	title       string
	description string
	url         string
}

// recapMeta builds metadata for a valid public episode recap request, or
// reports false so the page keeps its generic metadata. It never fails the
// page response.
func (s *Server) recapMeta(r *http.Request) (recapMeta, bool) {
	query := r.URL.Query()
	if query.Get("view") == "live" {
		return recapMeta{}, false
	}
	raw := query.Get("recap")
	if raw == "" {
		return recapMeta{}, false
	}
	if raw == "season" {
		return s.seasonRecapMeta(r)
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		return recapMeta{}, false
	}
	if s.st == nil {
		return recapMeta{}, false
	}
	origin, ok := requestOrigin(r)
	if !ok {
		return recapMeta{}, false
	}
	episodes, err := s.st.ListEpisodes(r.Context())
	if err != nil {
		log.Printf("recap metadata: list episodes: %v", err)
		return recapMeta{}, false
	}
	var episode *store.Episode
	for i := range episodes {
		if episodes[i].ID == id {
			episode = &episodes[i]
			break
		}
	}
	if episode == nil {
		return recapMeta{}, false
	}

	description := fmt.Sprintf("Episode %d recap", episode.Number)
	if name := strings.TrimSpace(episode.Name); name != "" {
		description += ": " + name
	}
	description += " — tasks, scores and standout performances from Taskmaster Points."

	return recapMeta{
		title:       fmt.Sprintf("Episode %d recap — Taskmaster Points", episode.Number),
		description: description,
		url:         origin + "/?recap=" + strconv.FormatInt(id, 10),
	}, true
}

// seasonRecapMeta builds metadata for the whole-season recap. It reports false
// when there is nothing to describe, so the page keeps its generic metadata.
func (s *Server) seasonRecapMeta(r *http.Request) (recapMeta, bool) {
	if s.st == nil {
		return recapMeta{}, false
	}
	origin, ok := requestOrigin(r)
	if !ok {
		return recapMeta{}, false
	}
	episodes, err := s.st.ListEpisodes(r.Context())
	if err != nil {
		log.Printf("recap metadata: list episodes: %v", err)
		return recapMeta{}, false
	}
	count := len(episodes)
	if count == 0 {
		return recapMeta{}, false
	}
	noun := "episodes"
	if count == 1 {
		noun = "episode"
	}
	return recapMeta{
		title:       "Season recap — Taskmaster Points",
		description: fmt.Sprintf("All %d %s — tasks, scores and standout performances from Taskmaster Points.", count, noun),
		url:         origin + "/?recap=season",
	}, true
}

// requestOrigin returns the absolute HTTP(S) origin for a request. The scheme
// honours X-Forwarded-Proto only when it is exactly http or https; otherwise
// it falls back to TLS detection. Invalid hosts are rejected.
func requestOrigin(r *http.Request) (string, bool) {
	scheme := ""
	switch proto := r.Header.Get("X-Forwarded-Proto"); proto {
	case "http", "https":
		scheme = proto
	default:
		if r.TLS != nil {
			scheme = "https"
		} else {
			scheme = "http"
		}
	}
	if r.Host == "" {
		return "", false
	}
	u, err := url.Parse(scheme + "://" + r.Host)
	if err != nil || u.Scheme != scheme || u.Host == "" || u.Hostname() == "" ||
		u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return "", false
	}
	return scheme + "://" + u.Host, true
}

// applyRecapMeta rewrites the page title and description meta tag, then adds
// Open Graph, Twitter and canonical tags before </head>. Dynamic values are
// HTML-escaped; a missing title or description is inserted rather than
// silently dropped.
func applyRecapMeta(data []byte, meta recapMeta) []byte {
	page := string(data)
	escTitle := html.EscapeString(meta.title)
	escDescription := html.EscapeString(meta.description)
	escURL := html.EscapeString(meta.url)

	var extra strings.Builder

	titleTag := "<title>" + escTitle + "</title>"
	if replaced, ok := replaceBetween(page, "<title>", "</title>", titleTag); ok {
		page = replaced
	} else {
		extra.WriteString(titleTag)
	}

	descriptionTag := `<meta name="description" content="` + escDescription + `">`
	if replaced, ok := replaceMetaByAttr(page, `name="description"`, descriptionTag); ok {
		page = replaced
	} else {
		extra.WriteString(descriptionTag)
	}

	extra.WriteString(`<meta property="og:type" content="website">`)
	extra.WriteString(`<meta property="og:title" content="` + escTitle + `">`)
	extra.WriteString(`<meta property="og:description" content="` + escDescription + `">`)
	extra.WriteString(`<meta property="og:url" content="` + escURL + `">`)
	extra.WriteString(`<meta name="twitter:card" content="summary">`)
	extra.WriteString(`<link rel="canonical" href="` + escURL + `">`)

	if i := strings.Index(page, "</head>"); i >= 0 {
		page = page[:i] + extra.String() + page[i:]
	}
	return []byte(page)
}

// replaceBetween replaces the first open..close span with replacement.
func replaceBetween(s, open, close, replacement string) (string, bool) {
	start := strings.Index(s, open)
	if start < 0 {
		return s, false
	}
	rel := strings.Index(s[start+len(open):], close)
	if rel < 0 {
		return s, false
	}
	end := start + len(open) + rel + len(close)
	return s[:start] + replacement + s[end:], true
}

// replaceMetaByAttr replaces the <meta> tag containing attr.
func replaceMetaByAttr(s, attr, replacement string) (string, bool) {
	idx := strings.Index(s, attr)
	if idx < 0 {
		return s, false
	}
	start := strings.LastIndex(s[:idx], "<meta")
	if start < 0 {
		return s, false
	}
	rel := strings.Index(s[idx:], ">")
	if rel < 0 {
		return s, false
	}
	end := idx + rel + 1
	return s[:start] + replacement + s[end:], true
}

// umamiScript returns the tracker snippet for a page, or "" when tracking is
// disabled, misconfigured, or not wanted on that page.
func (s *Server) umamiScript(page string) string {
	if s.st == nil {
		return ""
	}
	u, err := s.st.GetUmamiSettings(context.Background())
	if err != nil {
		return ""
	}
	if !u.Enabled || u.TrackerURL == "" || u.WebsiteID == "" {
		return ""
	}
	if page != "index.html" && page != "admin.html" {
		return ""
	}
	if page == "admin.html" && !u.EnableAdminTracking {
		return ""
	}
	src := strings.TrimRight(u.TrackerURL, "/") + "/script.js"
	return `<script defer src="` + html.EscapeString(src) + `" data-website-id="` + html.EscapeString(u.WebsiteID) + `"></script>`
}

func (s *Server) handleAsset(w http.ResponseWriter, r *http.Request) {
	if s.web == nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	rel := r.PathValue("path")
	if rel == "" {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	name := path.Clean("assets/" + rel)
	if name == "assets" || !strings.HasPrefix(name, "assets/") || strings.HasPrefix(name, "assets/../") {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	f, err := s.web.Open(name)
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.IsDir() {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	ctype := mime.TypeByExtension(path.Ext(name))
	if ctype == "" {
		ctype = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ctype)
	if rs, ok := f.(io.ReadSeeker); ok {
		http.ServeContent(w, r, info.Name(), info.ModTime(), rs)
		return
	}
	w.WriteHeader(http.StatusOK)
	io.Copy(w, f)
}

// ---------- API fallback ----------

var exactAPIPaths = map[string]bool{
	"/api/state":                        true,
	"/api/version":                      true,
	"/api/admin/login":                  true,
	"/api/admin/logout":                 true,
	"/api/admin/session":                true,
	"/api/admin/password":               true,
	"/api/admin/password/reset":         true,
	"/api/admin/umami":                  true,
	"/api/admin/backups":                true,
	"/api/admin/undo":                   true,
	"/api/admin/export":                 true,
	"/api/admin/import":                 true,
	"/api/admin/ranking":                true,
	"/api/admin/audit":                  true,
	"/api/admin/people":                 true,
	"/api/admin/teams":                  true,
	"/api/admin/episodes":               true,
	"/api/admin/tasks":                  true,
	"/api/admin/scores":                 true,
	"/api/admin/scores/replace-episode": true,
	"/api/admin/scores/import":          true,
}

var idAPIPrefixes = []string{
	"/api/admin/people/",
	"/api/admin/teams/",
	"/api/admin/episodes/",
	"/api/admin/tasks/",
	"/api/admin/scores/",
}

func (s *Server) handleAPIFallback(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path
	if exactAPIPaths[p] {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if rest, ok := strings.CutPrefix(p, "/api/admin/backups/"); ok && rest != "" && !strings.Contains(rest, "/") {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	for _, prefix := range []string{"/api/admin/episodes/", "/api/admin/tasks/"} {
		if rest, ok := strings.CutPrefix(p, prefix); ok {
			if idPart, suffix, found := strings.Cut(rest, "/"); found && suffix == "scores" {
				if _, err := strconv.ParseInt(idPart, 10, 64); err == nil {
					writeError(w, http.StatusMethodNotAllowed, "method not allowed")
					return
				}
			}
		}
	}
	for _, prefix := range idAPIPrefixes {
		if rest, ok := strings.CutPrefix(p, prefix); ok {
			if _, err := strconv.ParseInt(rest, 10, 64); err == nil {
				writeError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
		}
	}
	writeError(w, http.StatusNotFound, "not found")
}
