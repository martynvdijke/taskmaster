package api

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	cookieName         = "tm_session"
	sessionLifetime    = 30 * 24 * time.Hour
	maxLoginFailures   = 10
	loginFailureWindow = 5 * time.Minute
)

// sessionKey derives the cookie HMAC key: SHA256("tm-session:" + password).
func sessionKey(password string) []byte {
	sum := sha256.Sum256([]byte("tm-session:" + password))
	return sum[:]
}

// issue builds a signed cookie value: "admin|<expiryUnix>|<hex hmac>".
func (s *Server) issue(expiry time.Time) string {
	payload := "admin|" + strconv.FormatInt(expiry.Unix(), 10)
	mac := hmac.New(sha256.New, s.key)
	mac.Write([]byte(payload))
	return payload + "|" + hex.EncodeToString(mac.Sum(nil))
}

// validCookie verifies signature and expiry in constant time where it matters.
func (s *Server) validCookie(value string) bool {
	parts := strings.Split(value, "|")
	if len(parts) != 3 || parts[0] != "admin" {
		return false
	}
	expUnary, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return false
	}
	if time.Now().Unix() >= expUnary {
		return false
	}
	sig, err := hex.DecodeString(parts[2])
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, s.key)
	mac.Write([]byte(parts[0] + "|" + parts[1]))
	return hmac.Equal(sig, mac.Sum(nil))
}

// authenticated reports whether the request carries a valid session cookie.
func (s *Server) authenticated(r *http.Request) bool {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return false
	}
	return s.validCookie(c.Value)
}

// requireAuth wraps handlers under /api/admin/*.
func (s *Server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.authenticated(r) {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Password string `json:"password"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	ip := clientIP(r)
	if s.limiter.blocked(ip, time.Now()) {
		writeError(w, http.StatusTooManyRequests, "too many login attempts")
		return
	}
	if !s.validPassword(r.Context(), body.Password) {
		s.limiter.fail(ip, time.Now())
		writeError(w, http.StatusUnauthorized, "invalid password")
		return
	}
	s.limiter.reset(ip)
	s.setSessionCookie(w)
	w.WriteHeader(http.StatusNoContent)
}

// activePassword returns the stored override when one is set, otherwise the
// environment password supplied at startup.
func (s *Server) activePassword(ctx context.Context) string {
	if s.st != nil {
		if pw, err := s.st.GetAdminPasswordOverride(ctx); err == nil && pw != "" {
			return pw
		}
	}
	return s.password
}

// validPassword compares candidate against the active password in constant time.
func (s *Server) validPassword(ctx context.Context, candidate string) bool {
	return constantTimeEqual(candidate, s.activePassword(ctx))
}

func constantTimeEqual(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func (s *Server) setSessionCookie(w http.ResponseWriter) {
	expiry := time.Now().Add(sessionLifetime)
	http.SetCookie(w, &http.Cookie{
		Name:     cookieName,
		Value:    s.issue(expiry),
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Expires:  expiry,
		MaxAge:   int(sessionLifetime.Seconds()),
	})
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	var body struct {
		CurrentPassword string `json:"currentPassword"`
		NewPassword     string `json:"newPassword"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.CurrentPassword != "" && !s.validPassword(r.Context(), body.CurrentPassword) {
		writeError(w, http.StatusUnauthorized, "invalid current password")
		return
	}
	newPassword := strings.TrimSpace(body.NewPassword)
	if n := utf8.RuneCountInString(newPassword); n < 4 || n > 200 {
		writeError(w, http.StatusBadRequest, "new password must be between 4 and 200 characters")
		return
	}
	if err := s.st.SetAdminPasswordOverride(r.Context(), newPassword); err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true, "hasOverride": true})
}

// handleResetPassword clears or replaces the password override. It works with
// an admin session or with the environment recovery password from the login
// screen.
func (s *Server) handleResetPassword(w http.ResponseWriter, r *http.Request) {
	var body struct {
		RecoveryPassword string `json:"recoveryPassword"`
		NewPassword      string `json:"newPassword"`
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, 4<<20))
	if err := dec.Decode(&body); err != nil && err != io.EOF {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	authed := s.authenticated(r)
	recovery := body.RecoveryPassword != "" && constantTimeEqual(body.RecoveryPassword, s.password)
	if !authed && !recovery {
		writeError(w, http.StatusUnauthorized, "invalid recovery password")
		return
	}
	newPassword := strings.TrimSpace(body.NewPassword)
	if newPassword != "" {
		if n := utf8.RuneCountInString(newPassword); n < 4 || n > 200 {
			writeError(w, http.StatusBadRequest, "new password must be between 4 and 200 characters")
			return
		}
	}
	if err := s.st.SetAdminPasswordOverride(r.Context(), newPassword); err != nil {
		respondError(w, err)
		return
	}
	if body.RecoveryPassword != "" {
		s.setSessionCookie(w)
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true, "resetToDefault": newPassword == ""})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     cookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Expires:  time.Unix(0, 0),
		MaxAge:   -1,
	})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleSession(w http.ResponseWriter, r *http.Request) {
	override := ""
	if s.st != nil {
		override, _ = s.st.GetAdminPasswordOverride(r.Context())
	}
	writeJSON(w, http.StatusOK, map[string]bool{
		"authenticated":       s.authenticated(r),
		"hasPasswordOverride": override != "",
	})
}

// clientIP extracts the peer address without trusting forwarding headers.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// loginLimiter records failed login attempts per client IP in memory.
type loginLimiter struct {
	mu       sync.Mutex
	failures map[string][]time.Time
}

func newLoginLimiter() *loginLimiter {
	return &loginLimiter{failures: map[string][]time.Time{}}
}

func (l *loginLimiter) blocked(ip string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	s := l.prune(ip, now)
	return len(s) >= maxLoginFailures
}

func (l *loginLimiter) fail(ip string, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	s := l.prune(ip, now)
	l.failures[ip] = append(s, now)
}

func (l *loginLimiter) reset(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.failures, ip)
}

// prune drops attempts older than the window.
func (l *loginLimiter) prune(ip string, now time.Time) []time.Time {
	s := l.failures[ip]
	cutoff := now.Add(-loginFailureWindow)
	keep := s[:0]
	for _, t := range s {
		if t.After(cutoff) {
			keep = append(keep, t)
		}
	}
	if len(keep) == 0 {
		delete(l.failures, ip)
		return nil
	}
	l.failures[ip] = keep
	return keep
}
