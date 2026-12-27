package api

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"

	"taskmaster/internal/store"
)

// auditEvent is the explicit business context a handler supplies for one
// request. The audit middleware fills in actor, IP, user agent and outcome from
// the actual request and response.
type auditEvent struct {
	Action        string
	EntityType    string
	EntityID      string
	Summary       string
	Metadata      map[string]any
	Outcome       string
	ActorType     string
	ActorID       string
	ActorUsername string
	ActorRole     string
	AuthMethod    string
	HTTPStatus    int
}

type auditCaptureKey struct{}

type auditCapture struct {
	event  *auditEvent
	status int
	wrote  bool
}

func captureAudit(r *http.Request) *auditCapture {
	c, _ := r.Context().Value(auditCaptureKey{}).(*auditCapture)
	return c
}

func isMutatingMethod(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	}
	return false
}

// auditStatusWriter records the response status without changing behaviour.
type auditStatusWriter struct {
	http.ResponseWriter
	capture *auditCapture
}

func (w *auditStatusWriter) WriteHeader(status int) {
	if !w.capture.wrote {
		w.capture.status = status
		w.capture.wrote = true
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *auditStatusWriter) Write(b []byte) (int, error) {
	if !w.capture.wrote {
		w.capture.status = http.StatusOK
		w.capture.wrote = true
	}
	return w.ResponseWriter.Write(b)
}

func (w *auditStatusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// auditMiddleware wraps every /api/admin request. Explicit handler audit events
// are recorded once; mutating requests without one get a safe generic record.
func (s *Server) auditMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/admin/") &&
			r.URL.Path != "/api/admin" {
			next.ServeHTTP(w, r)
			return
		}
		_, pattern := s.mux.Handler(r)
		capture := &auditCapture{}
		r = r.WithContext(context.WithValue(r.Context(), auditCaptureKey{}, capture))
		sw := &auditStatusWriter{ResponseWriter: w, capture: capture}
		next.ServeHTTP(sw, r)

		status := capture.status
		if !capture.wrote {
			status = http.StatusOK
		}
		if capture.event == nil {
			if !isMutatingMethod(r.Method) {
				return
			}
			route := pattern
			if fields := strings.Fields(pattern); len(fields) == 2 {
				route = fields[1]
			}
			if route == "" {
				route = r.URL.Path
			}
			capture.event = &auditEvent{
				Action:     "http." + strings.ToLower(r.Method) + "." + route,
				EntityType: entityTypeFromRoute(route),
				EntityID:   pathEntityID(r),
				Metadata: map[string]any{
					"method": r.Method,
					"route":  route,
					"status": status,
				},
			}
		}
		s.writeAudit(r, capture.event, pattern, status)
	})
}

func entityTypeFromRoute(route string) string {
	rest := strings.TrimPrefix(route, "/api/admin/")
	if i := strings.IndexByte(rest, '/'); i >= 0 {
		rest = rest[:i]
	}
	switch rest {
	case "people":
		return "person"
	case "teams":
		return "team"
	case "episodes":
		return "episode"
	case "tasks":
		return "task"
	case "scores":
		return "score"
	case "backups":
		return "backup"
	case "umami", "ranking":
		return "settings"
	case "import":
		return "board"
	case "undo":
		return "journal"
	case "login", "logout", "password", "session":
		return "admin"
	case "audit":
		return "audit"
	}
	return ""
}

func pathEntityID(r *http.Request) string {
	if id := r.PathValue("id"); id != "" {
		return id
	}
	return r.PathValue("name")
}

// audit records explicit business context on the request's capture. The
// middleware writes it after the response so the HTTP status is accurate.
func (s *Server) audit(r *http.Request, ev auditEvent) {
	if c := captureAudit(r); c != nil {
		evCopy := ev
		c.event = &evCopy
		return
	}
	// No middleware (direct handler call in a test): write immediately.
	s.writeAudit(r, &ev, "", http.StatusOK)
}

// auditStoreFailure records a failed mutation with a safe error reason.
func (s *Server) auditStoreFailure(r *http.Request, action, entityType, entityID string, err error, metadata map[string]any) {
	reason := "internal error"
	var ve *store.ValidationError
	var ce *store.ConflictError
	switch {
	case asValidation(err, &ve):
		reason = ve.Msg
	case asConflict(err, &ce):
		reason = ce.Msg
	case err == store.ErrNotFound:
		reason = "not found"
	}
	meta := map[string]any{"reason": reason}
	for k, v := range metadata {
		meta[k] = v
	}
	s.audit(r, auditEvent{
		Action:     action,
		EntityType: entityType,
		EntityID:   entityID,
		Summary:    fmt.Sprintf("admin failed %s: %s", action, reason),
		Metadata:   meta,
		Outcome:    "failure",
	})
}

func (s *Server) writeAudit(r *http.Request, ev *auditEvent, pattern string, status int) {
	if s.st == nil || ev == nil {
		return
	}
	ip := s.clientIP(r)
	actorType, actorID, actorUsername, actorRole, authMethod := s.defaultAuditActor(r, pattern, ip)
	if ev.ActorType != "" {
		actorType = ev.ActorType
	}
	if ev.ActorID != "" {
		actorID = ev.ActorID
	}
	if ev.ActorUsername != "" {
		actorUsername = ev.ActorUsername
	}
	if ev.ActorRole != "" {
		actorRole = ev.ActorRole
	}
	if ev.AuthMethod != "" {
		authMethod = ev.AuthMethod
	}
	outcome := ev.Outcome
	if outcome == "" {
		switch {
		case status >= 200 && status < 400:
			outcome = "success"
		case status == http.StatusUnauthorized || status == http.StatusForbidden:
			outcome = "denied"
		default:
			outcome = "failure"
		}
	}
	httpStatus := status
	if ev.HTTPStatus != 0 && !captureWrote(r) {
		httpStatus = ev.HTTPStatus
	}
	summary := strings.TrimSpace(ev.Summary)
	if summary == "" {
		summary = defaultAuditSummary(actorUsername, r.Method, pattern, ev)
	}
	meta := ev.Metadata
	if meta == nil {
		meta = map[string]any{}
	}
	metaBytes, err := json.Marshal(meta)
	if err != nil {
		metaBytes = []byte("{}")
	}
	entry := store.AuditEntry{
		ActorType:     actorType,
		ActorID:       actorID,
		ActorUsername: actorUsername,
		ActorRole:     actorRole,
		AuthMethod:    authMethod,
		IP:            ip,
		UserAgent:     truncateUserAgent(r.UserAgent()),
		Action:        ev.Action,
		EntityType:    ev.EntityType,
		EntityID:      ev.EntityID,
		Summary:       summary,
		Metadata:      metaBytes,
		Outcome:       outcome,
		Status:        outcome,
		HTTPStatus:    httpStatus,
	}
	if _, err := s.st.RecordAudit(context.Background(), entry); err != nil {
		log.Printf("audit write failed: %v", err)
	}
}

func captureWrote(r *http.Request) bool {
	c := captureAudit(r)
	return c != nil && c.wrote
}

func defaultAuditSummary(actor, method, pattern string, ev *auditEvent) string {
	if pattern == "" {
		pattern = ev.Action
	}
	entity := ev.EntityType
	if ev.EntityID != "" {
		entity += " #" + ev.EntityID
	}
	if entity != "" {
		return fmt.Sprintf("%s %s %s (%s)", actor, method, pattern, entity)
	}
	return fmt.Sprintf("%s %s %s", actor, method, pattern)
}

func truncateUserAgent(ua string) string {
	ua = strings.TrimSpace(ua)
	const max = 512
	if len(ua) <= max {
		return ua
	}
	runes := []rune(ua)
	if len(runes) <= max {
		return ua
	}
	return string(runes[:max])
}

// defaultAuditActor resolves the single shared admin identity and auth method.
func (s *Server) defaultAuditActor(r *http.Request, pattern string, ip string) (actorType, actorID, actorUsername, actorRole, authMethod string) {
	authed := s.authenticated(r)
	authRoute := pattern == "POST /api/admin/login" ||
		pattern == "POST /api/admin/password/reset" ||
		pattern == "GET /api/admin/session"
	if authed {
		method := "password"
		if isLoopbackIP(ip) {
			method = "loopback"
		}
		return "admin", "admin", "admin", "admin", method
	}
	if authRoute {
		return "admin", "admin", "admin", "admin", "password"
	}
	return "anonymous", "", "anonymous", "", "none"
}

func isLoopbackIP(ip string) bool {
	parsed := net.ParseIP(strings.TrimSpace(ip))
	return parsed != nil && parsed.IsLoopback()
}

// clientIP resolves the client address. Forwarding headers are honoured only
// when the direct peer is listed in TM_TRUSTED_PROXIES.
func (s *Server) clientIP(r *http.Request) string {
	remote := clientIP(r)
	if !s.isTrustedProxy(remote) {
		return remote
	}
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		parts := strings.Split(xff, ",")
		for i := len(parts) - 1; i >= 0; i-- {
			candidate := strings.TrimSpace(parts[i])
			if candidate == "" {
				continue
			}
			if ip := net.ParseIP(candidate); ip == nil {
				continue
			}
			if !s.isTrustedProxy(candidate) {
				return candidate
			}
		}
	}
	if real := strings.TrimSpace(r.Header.Get("X-Real-IP")); real != "" {
		if ip := net.ParseIP(real); ip != nil {
			return real
		}
	}
	return remote
}

func (s *Server) isTrustedProxy(raw string) bool {
	ip := net.ParseIP(strings.TrimSpace(raw))
	if ip == nil {
		return false
	}
	for _, network := range s.trustedProxies {
		if network.Contains(ip) {
			return true
		}
	}
	return false
}

func parseTrustedProxies(raw string) []*net.IPNet {
	var out []*net.IPNet
	for _, item := range strings.Split(raw, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if strings.Contains(item, "/") {
			if _, network, err := net.ParseCIDR(item); err == nil {
				out = append(out, network)
			}
			continue
		}
		if ip := net.ParseIP(item); ip != nil {
			bits := 128
			if v4 := ip.To4(); v4 != nil {
				ip = v4
				bits = 32
			}
			out = append(out, &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)})
		}
	}
	return out
}

func trustedProxiesFromEnv() []*net.IPNet {
	return parseTrustedProxies(os.Getenv("TM_TRUSTED_PROXIES"))
}

// handleListAudit serves GET /api/admin/audit with filters and pagination.
func (s *Server) handleListAudit(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, offset := 50, 0
	if raw := q.Get("limit"); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 1 {
			writeError(w, http.StatusBadRequest, "invalid limit")
			return
		}
		if v > 500 {
			v = 500
		}
		limit = v
	}
	if raw := q.Get("offset"); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 0 {
			writeError(w, http.StatusBadRequest, "invalid offset")
			return
		}
		offset = v
	}
	filter := store.AuditFilter{
		Actor:      q.Get("actor"),
		Action:     q.Get("action"),
		EntityType: q.Get("entity_type"),
		EntityID:   q.Get("entity_id"),
		IP:         q.Get("ip"),
		Status:     q.Get("status"),
		From:       q.Get("from"),
		To:         q.Get("to"),
		Limit:      limit,
		Offset:     offset,
	}
	entries, total, err := s.st.ListAudit(r.Context(), filter)
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"entries": entries,
		"total":   total,
		"limit":   limit,
		"offset":  offset,
	})
}

func idString(id int64) string { return strconv.FormatInt(id, 10) }

func scoreEntriesMetadata(entries []scoreEntry, count int) map[string]any {
	safe := make([]map[string]any, 0, min(len(entries), 100))
	for i, e := range entries {
		if i >= 100 {
			break
		}
		item := map[string]any{
			"episodeId": e.EpisodeID,
			"points":    e.Points,
		}
		if e.TaskID != nil {
			item["taskId"] = *e.TaskID
		}
		if e.PersonID != nil {
			item["personId"] = *e.PersonID
		}
		if e.TeamID != nil {
			item["teamId"] = *e.TeamID
		}
		safe = append(safe, item)
	}
	return map[string]any{"count": count, "entries": safe}
}
