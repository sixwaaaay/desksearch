package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"desksearch/internal/config"
	"desksearch/internal/search"
	"desksearch/internal/store"
	"desksearch/web"
)

type Server struct {
	DB       *store.Store
	Provider search.Provider
	Config   config.Config
	Logger   *slog.Logger
}

func (s *Server) Handler() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { respond(w, 200, map[string]string{"status": "ok"}) })
	m.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if s.DB.Pool.Ping(ctx) != nil {
			fail(w, 503, "database_unavailable", "database unavailable")
			return
		}
		if !s.Provider.Configured() {
			fail(w, 503, "upstream_not_configured", "search provider not configured")
			return
		}
		respond(w, 200, map[string]string{"status": "ready"})
	})
	m.HandleFunc("POST /api/auth/login", s.login)
	m.HandleFunc("POST /api/auth/logout", s.logout)
	m.HandleFunc("GET /api/me", s.me)
	m.HandleFunc("POST /api/me/password", s.password)
	m.HandleFunc("GET /api/keys", s.keys)
	m.HandleFunc("POST /api/keys", s.createKey)
	m.HandleFunc("DELETE /api/keys/{id}", s.revokeKey)
	m.HandleFunc("GET /api/usage", s.usage)
	m.HandleFunc("GET /api/logs", s.logs)
	m.HandleFunc("GET /api/admin/users", s.users)
	m.HandleFunc("POST /api/admin/users", s.createUser)
	m.HandleFunc("PATCH /api/admin/users/{id}", s.updateUser)
	m.HandleFunc("GET /api/admin/system", s.system)
	m.HandleFunc("GET /api/admin/audit", s.audits)
	m.HandleFunc("POST /api/playground/search", func(w http.ResponseWriter, r *http.Request) { s.doSearch(w, r, "console", true) })
	m.HandleFunc("POST /api/playground/fetch", func(w http.ResponseWriter, r *http.Request) { s.doFetch(w, r, "console", true) })
	for _, p := range []string{"/v1/search", "/v1/tools/search"} {
		protocol := "native"
		if strings.Contains(p, "tools") {
			protocol = "deepseek"
		}
		m.HandleFunc("POST "+p, func(w http.ResponseWriter, r *http.Request) { s.doSearch(w, r, protocol, false) })
	}
	for _, p := range []string{"/v1/fetch", "/v1/tools/fetch"} {
		protocol := "native"
		if strings.Contains(p, "tools") {
			protocol = "deepseek"
		}
		m.HandleFunc("POST "+p, func(w http.ResponseWriter, r *http.Request) { s.doFetch(w, r, protocol, false) })
	}
	m.HandleFunc("POST /kimi/search", func(w http.ResponseWriter, r *http.Request) { s.doSearch(w, r, "kimi", false) })
	m.HandleFunc("POST /kimi/fetch", func(w http.ResponseWriter, r *http.Request) { s.doFetch(w, r, "kimi", false) })
	m.HandleFunc("POST /v1/alpha/search", s.alpha)
	m.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) { fail(w, 404, "not_found", "endpoint not found") })
	m.HandleFunc("/v1/", func(w http.ResponseWriter, r *http.Request) { fail(w, 404, "not_found", "endpoint not found") })
	m.Handle("/", web.Handler())
	return s.middleware(m)
}

type requestIDKey struct{}

func requestID(r *http.Request) string { v, _ := r.Context().Value(requestIDKey{}).(string); return v }

type recorder struct {
	http.ResponseWriter
	status int
}

func (w *recorder) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
		w.ResponseWriter.WriteHeader(status)
	}
}
func (w *recorder) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(200)
	}
	return w.ResponseWriter.Write(b)
}
func (s *Server) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		id := store.ID()
		r = r.WithContext(search.WithRequestID(context.WithValue(r.Context(), requestIDKey{}, id), id))
		rw := &recorder{ResponseWriter: w}
		w.Header().Set("X-Request-ID", id)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'")
		if s.Config.CookieSecure {
			w.Header().Set("Strict-Transport-Security", "max-age=31536000")
		}
		defer func() {
			if recover() != nil {
				s.Logger.Error("request panic", "request_id", id)
				if rw.status == 0 {
					fail(rw, 500, "internal_error", "internal server error")
				}
			}
			status := rw.status
			if status == 0 {
				status = 200
			}
			s.Logger.Info("http_request", "request_id", id, "method", r.Method, "route", safeRoute(r.URL.Path), "status", status, "duration_ms", time.Since(start).Milliseconds())
		}()
		r.Body = http.MaxBytesReader(rw, r.Body, 1<<20)
		if r.Method != "GET" && r.Method != "HEAD" && r.Method != "OPTIONS" {
			if origin := r.Header.Get("Origin"); origin != "" && !s.allowedOrigin(r, origin) {
				fail(rw, 403, "origin_rejected", "browser origin does not match PUBLIC_URL; use the configured address")
				return
			}
			if r.Method != "DELETE" {
				ct, _, e := mime.ParseMediaType(r.Header.Get("Content-Type"))
				if e != nil || ct != "application/json" {
					fail(rw, 415, "unsupported_media_type", "Content-Type must be application/json")
					return
				}
			}
		}
		next.ServeHTTP(rw, r)
	})
}

// Loopback aliases are safe only for local HTTP and the actual request host.
// Production HTTPS continues to require an exact configured origin.
func (s *Server) allowedOrigin(r *http.Request, origin string) bool {
	if origin == s.Config.PublicURL {
		return true
	}
	configured, e := url.Parse(s.Config.PublicURL)
	if e != nil || configured.Scheme != "http" || !loopbackHost(configured.Hostname()) {
		return false
	}
	u, e := url.Parse(origin)
	return e == nil && u.Scheme == "http" && u.User == nil && u.Path == "" && u.RawQuery == "" && u.Fragment == "" && loopbackHost(u.Hostname()) && u.Port() == configured.Port() && u.Host == r.Host
}
func loopbackHost(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}
func safeRoute(path string) string {
	if strings.HasPrefix(path, "/api/keys/") {
		return "/api/keys/:id"
	}
	if strings.HasPrefix(path, "/api/admin/users/") {
		return "/api/admin/users/:id"
	}
	switch path {
	case "/api/auth/login", "/api/auth/logout", "/api/me", "/api/me/password", "/api/keys", "/api/usage", "/api/logs", "/api/admin/users", "/api/admin/system", "/api/admin/audit", "/api/playground/search", "/api/playground/fetch", "/v1/search", "/v1/fetch", "/v1/tools/search", "/v1/tools/fetch", "/kimi/search", "/kimi/fetch", "/v1/alpha/search", "/healthz", "/readyz":
		return path
	}
	return "/static"
}
func respond(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func fail(w http.ResponseWriter, status int, code, message string) {
	respond(w, status, map[string]any{"error": map[string]any{"message": message, "type": code, "param": nil, "code": code}})
}
func decode(w http.ResponseWriter, r *http.Request, out any) bool {
	d := json.NewDecoder(r.Body)
	if e := d.Decode(out); e != nil {
		var max *http.MaxBytesError
		if errors.As(e, &max) {
			fail(w, 413, "request_too_large", "request body exceeds 1 MiB")
		} else {
			fail(w, 400, "invalid_request_error", "invalid JSON request")
		}
		return false
	}
	var rest any
	if e := d.Decode(&rest); e != io.EOF {
		fail(w, 400, "invalid_request_error", "request must contain one JSON object")
		return false
	}
	return true
}
func (s *Server) internal(w http.ResponseWriter, r *http.Request, e error) {
	s.Logger.Error("database operation failed", "request_id", requestID(r))
	fail(w, 503, "database_unavailable", "service temporarily unavailable")
}
func (s *Server) session(w http.ResponseWriter, r *http.Request, admin bool) (store.User, bool) {
	c, e := r.Cookie("ds_session")
	if e != nil {
		fail(w, 401, "authentication_error", "please sign in")
		return store.User{}, false
	}
	u, e := s.DB.Session(r.Context(), c.Value)
	if e != nil {
		if !errors.Is(e, store.ErrUnauthorized) {
			s.internal(w, r, e)
			return u, false
		}
		fail(w, 401, "authentication_error", "session expired")
		return u, false
	}
	if admin && u.Role != "admin" {
		fail(w, 403, "permission_denied", "administrator access required")
		return u, false
	}
	return u, true
}
func bearer(r *http.Request) string {
	parts := strings.Fields(r.Header.Get("Authorization"))
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || !strings.HasPrefix(parts[1], "ds_") || len(parts[1]) != 67 {
		return ""
	}
	return parts[1]
}
func (s *Server) reserve(w http.ResponseWriter, r *http.Request, protocol, op string, console bool) bool {
	user := ""
	token := ""
	if console {
		u, ok := s.session(w, r, false)
		if !ok {
			return false
		}
		user = u.ID
	} else {
		token = bearer(r)
		if token == "" {
			fail(w, 401, "authentication_error", "a valid DeskSearch Bearer API key is required")
			return false
		}
	}
	e := s.DB.Reserve(r.Context(), token, user, requestID(r), protocol, op)
	switch {
	case e == nil:
		return true
	case errors.Is(e, store.ErrUnauthorized):
		fail(w, 401, "authentication_error", "invalid, expired, revoked or unauthorized API key")
	case errors.Is(e, store.ErrQuota):
		fail(w, 402, "quota_exceeded", "daily quota exhausted (resets at 00:00 UTC)")
	case errors.Is(e, store.ErrRate):
		w.Header().Set("Retry-After", strconv.Itoa(60-time.Now().Second()))
		fail(w, 429, "rate_limit_exceeded", "per-minute request limit exceeded")
	default:
		s.internal(w, r, e)
	}
	return false
}
func (s *Server) finish(r *http.Request, start time.Time, status, count int, credits float64, code string) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if e := s.DB.Finish(ctx, requestID(r), status, count, time.Since(start).Milliseconds(), credits, code); e != nil {
		s.Logger.Error("usage finalization failed", "request_id", requestID(r))
	}
}
func (s *Server) providerError(w http.ResponseWriter, r *http.Request, start time.Time, e error) {
	var problem *search.Error
	if !errors.As(e, &problem) {
		problem = &search.Error{Status: 502, Code: "upstream_error", Message: "search provider request failed"}
	}
	s.finish(r, start, problem.Status, 0, 0, problem.Code)
	fail(w, problem.Status, problem.Code, problem.Message)
}
func clientIP(r *http.Request) string {
	ip, _, e := net.SplitHostPort(r.RemoteAddr)
	if e != nil {
		return r.RemoteAddr
	}
	return ip
}
