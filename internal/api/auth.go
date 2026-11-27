package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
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
	if subtle.ConstantTimeCompare([]byte(body.Password), []byte(s.password)) != 1 {
		s.limiter.fail(ip, time.Now())
		writeError(w, http.StatusUnauthorized, "invalid password")
		return
	}
	s.limiter.reset(ip)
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
	w.WriteHeader(http.StatusNoContent)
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
	writeJSON(w, http.StatusOK, map[string]bool{"authenticated": s.authenticated(r)})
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
