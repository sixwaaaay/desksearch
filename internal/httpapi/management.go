package httpapi

import (
	"errors"
	"net/http"
	"net/mail"
	"strconv"
	"strings"
	"time"

	"desksearch/internal/store"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"golang.org/x/crypto/bcrypt"
)

// A fixed bcrypt hash keeps missing-account login timing comparable.
const dummyHash = "$2a$12$R9h/cIPz0gi.URNNX3kh2OPST9/PgBkqquzi.Ss7KIUgO2t0jWMUW"

func PasswordHash(p string) (string, error) {
	if len(p) < 12 || len(p) > 72 {
		return "", errors.New("password must contain 12..72 UTF-8 bytes")
	}
	h, e := bcrypt.GenerateFromPassword([]byte(p), 12)
	return string(h), e
}
func ValidEmail(v string) bool {
	a, e := mail.ParseAddress(v)
	return e == nil && a.Address == v && len(v) <= 254
}
func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	// Rate-limit by the actual connection address, never by spoofable proxy headers.
	ok, e := s.DB.LoginAttempt(r.Context(), clientIP(r))
	if e != nil {
		s.internal(w, r, e)
		return
	}
	if !ok {
		w.Header().Set("Retry-After", "3600")
		fail(w, 429, "rate_limit_exceeded", "too many sign-in attempts")
		return
	}
	var in struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if !decode(w, r, &in) {
		return
	}
	in.Email = strings.ToLower(strings.TrimSpace(in.Email))
	if len(in.Password) > 72 || !ValidEmail(in.Email) {
		fail(w, 401, "authentication_error", "invalid email or password")
		return
	}
	u, e := s.DB.UserByEmail(r.Context(), in.Email)
	hash := dummyHash
	if e == nil {
		hash = u.PasswordHash
	}
	passwordError := bcrypt.CompareHashAndPassword([]byte(hash), []byte(in.Password))
	if e != nil || passwordError != nil || !u.Active {
		fail(w, 401, "authentication_error", "invalid email or password")
		return
	}
	token := store.Token("")
	if e = s.DB.NewAuthenticatedSession(r.Context(), u.ID, token, s.Config.SessionTTL, u.PasswordHash); errors.Is(e, store.ErrUnauthorized) {
		fail(w, 401, "authentication_error", "invalid email or password")
		return
	} else if e != nil {
		s.internal(w, r, e)
		return
	}
	s.cookie(w, token, int(s.Config.SessionTTL.Seconds()))
	respond(w, 200, u)
}
func (s *Server) cookie(w http.ResponseWriter, token string, max int) {
	http.SetCookie(w, &http.Cookie{Name: "ds_session", Value: token, Path: "/", HttpOnly: true, Secure: s.Config.CookieSecure, SameSite: http.SameSiteStrictMode, MaxAge: max})
}
func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if c, e := r.Cookie("ds_session"); e == nil {
		if e = s.DB.Logout(r.Context(), c.Value); e != nil {
			s.internal(w, r, e)
			return
		}
	}
	s.cookie(w, "", -1)
	respond(w, 200, map[string]bool{"ok": true})
}
func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	if u, ok := s.session(w, r, false); ok {
		respond(w, 200, u)
	}
}
func (s *Server) password(w http.ResponseWriter, r *http.Request) {
	u, ok := s.session(w, r, false)
	if !ok {
		return
	}
	var in struct {
		Current string `json:"current_password"`
		New     string `json:"new_password"`
	}
	if !decode(w, r, &in) {
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(in.Current)) != nil {
		fail(w, 400, "invalid_password", "current password is incorrect")
		return
	}
	hash, e := PasswordHash(in.New)
	if e != nil {
		fail(w, 400, "invalid_request_error", e.Error())
		return
	}
	if e = s.DB.ChangePassword(r.Context(), u.ID, hash); e != nil {
		s.internal(w, r, e)
		return
	}
	s.cookie(w, "", -1)
	respond(w, 200, map[string]bool{"ok": true})
}
func (s *Server) keys(w http.ResponseWriter, r *http.Request) {
	u, ok := s.session(w, r, false)
	if !ok {
		return
	}
	v, e := s.DB.Keys(r.Context(), u.ID)
	if e != nil {
		s.internal(w, r, e)
		return
	}
	respond(w, 200, v)
}
func (s *Server) createKey(w http.ResponseWriter, r *http.Request) {
	u, ok := s.session(w, r, false)
	if !ok {
		return
	}
	var in struct {
		Name      string     `json:"name"`
		Scopes    []string   `json:"scopes"`
		RPM       int        `json:"rpm"`
		ExpiresAt *time.Time `json:"expires_at"`
	}
	if !decode(w, r, &in) {
		return
	}
	k := store.Key{Name: in.Name, Scopes: in.Scopes, RPM: in.RPM, ExpiresAt: in.ExpiresAt}
	k.Name = strings.TrimSpace(k.Name)
	if k.RPM == 0 {
		k.RPM = u.RPM
	}
	if k.RPM < 1 || k.RPM > 10000 || len(k.Name) < 1 || len(k.Name) > 80 || len(k.Scopes) < 1 || len(k.Scopes) > 2 {
		fail(w, 400, "invalid_request_error", "name, rpm and at least one scope are required")
		return
	}
	seen := map[string]bool{}
	for _, v := range k.Scopes {
		if (v != "search" && v != "fetch") || seen[v] {
			fail(w, 400, "invalid_request_error", "scopes must be search and/or fetch")
			return
		}
		seen[v] = true
	}
	if k.ExpiresAt != nil && !k.ExpiresAt.After(time.Now()) {
		fail(w, 400, "invalid_request_error", "expires_at must be in the future")
		return
	}
	k, token, e := s.DB.CreateKey(r.Context(), u.ID, k)
	if errors.Is(e, store.ErrConflict) {
		fail(w, 409, "key_limit", "maximum 50 non-revoked keys")
		return
	}
	if e != nil {
		s.internal(w, r, e)
		return
	}
	respond(w, 201, map[string]any{"key": k, "token": token})
}
func (s *Server) revokeKey(w http.ResponseWriter, r *http.Request) {
	u, ok := s.session(w, r, false)
	if !ok {
		return
	}
	e := s.DB.RevokeKey(r.Context(), u.ID, r.PathValue("id"))
	if errors.Is(e, pgx.ErrNoRows) {
		fail(w, 404, "not_found", "key not found")
		return
	}
	if e != nil {
		s.internal(w, r, e)
		return
	}
	respond(w, 200, map[string]bool{"ok": true})
}
func (s *Server) usage(w http.ResponseWriter, r *http.Request) {
	u, ok := s.session(w, r, false)
	if !ok {
		return
	}
	id := u.ID
	if r.URL.Query().Get("all") == "true" {
		if u.Role != "admin" {
			fail(w, 403, "permission_denied", "administrator access required")
			return
		}
		id = ""
	}
	v, e := s.DB.Summary(r.Context(), id)
	if e != nil {
		s.internal(w, r, e)
		return
	}
	respond(w, 200, v)
}
func (s *Server) logs(w http.ResponseWriter, r *http.Request) {
	u, ok := s.session(w, r, false)
	if !ok {
		return
	}
	id := u.ID
	if r.URL.Query().Get("all") == "true" {
		if u.Role != "admin" {
			fail(w, 403, "permission_denied", "administrator access required")
			return
		}
		id = ""
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 100 {
		limit = 25
	}
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	if offset < 0 || offset > 100000 {
		fail(w, 400, "invalid_request_error", "invalid offset")
		return
	}
	v, e := s.DB.Logs(r.Context(), id, limit, offset)
	if e != nil {
		s.internal(w, r, e)
		return
	}
	respond(w, 200, map[string]any{"items": v, "limit": limit, "offset": offset, "has_more": len(v) == limit})
}
func (s *Server) users(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.session(w, r, true); !ok {
		return
	}
	v, e := s.DB.Users(r.Context())
	if e != nil {
		s.internal(w, r, e)
		return
	}
	respond(w, 200, v)
}
func (s *Server) createUser(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.session(w, r, true)
	if !ok {
		return
	}
	var in struct {
		Email      string `json:"email"`
		Password   string `json:"password"`
		Role       string `json:"role"`
		DailyQuota *int   `json:"daily_quota"`
		RPM        int    `json:"rpm"`
	}
	if !decode(w, r, &in) {
		return
	}
	in.Email = strings.ToLower(strings.TrimSpace(in.Email))
	if in.Role == "" {
		in.Role = "user"
	}
	if in.RPM == 0 {
		in.RPM = 60
	}
	quota := 1000
	if in.DailyQuota != nil {
		quota = *in.DailyQuota
	}
	if !ValidEmail(in.Email) || !validUser(in.Role, quota, in.RPM) {
		fail(w, 400, "invalid_request_error", "invalid email, role, quota or rpm")
		return
	}
	hash, e := PasswordHash(in.Password)
	if e != nil {
		fail(w, 400, "invalid_request_error", e.Error())
		return
	}
	u, e := s.DB.CreateUser(r.Context(), actor.ID, store.User{Email: in.Email, PasswordHash: hash, Role: in.Role, DailyQuota: quota, RPM: in.RPM})
	var pg *pgconn.PgError
	if errors.As(e, &pg) && pg.Code == "23505" {
		fail(w, 409, "email_exists", "email already exists")
		return
	}
	if e != nil {
		s.internal(w, r, e)
		return
	}
	respond(w, 201, u)
}
func validUser(role string, quota, rpm int) bool {
	return (role == "user" || role == "admin") && quota >= 0 && quota <= 10000000 && rpm >= 1 && rpm <= 10000
}
func (s *Server) updateUser(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.session(w, r, true)
	if !ok {
		return
	}
	u, e := s.DB.User(r.Context(), r.PathValue("id"))
	if errors.Is(e, pgx.ErrNoRows) {
		fail(w, 404, "not_found", "user not found")
		return
	}
	if e != nil {
		s.internal(w, r, e)
		return
	}
	var in struct {
		Role       *string `json:"role"`
		Active     *bool   `json:"active"`
		DailyQuota *int    `json:"daily_quota"`
		RPM        *int    `json:"rpm"`
		Password   string  `json:"password"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Role != nil {
		u.Role = *in.Role
	}
	if in.Active != nil {
		u.Active = *in.Active
	}
	if in.DailyQuota != nil {
		u.DailyQuota = *in.DailyQuota
	}
	if in.RPM != nil {
		u.RPM = *in.RPM
	}
	if !validUser(u.Role, u.DailyQuota, u.RPM) {
		fail(w, 400, "invalid_request_error", "invalid role, quota or rpm")
		return
	}
	hash := ""
	if in.Password != "" {
		hash, e = PasswordHash(in.Password)
		if e != nil {
			fail(w, 400, "invalid_request_error", e.Error())
			return
		}
	}
	e = s.DB.UpdateUser(r.Context(), actor.ID, u, hash)
	if errors.Is(e, store.ErrConflict) {
		fail(w, 409, "last_admin", "cannot disable or demote the last active administrator")
		return
	}
	if e != nil {
		s.internal(w, r, e)
		return
	}
	respond(w, 200, map[string]bool{"ok": true})
}
func (s *Server) system(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.session(w, r, true); !ok {
		return
	}
	respond(w, 200, map[string]any{"provider": "Tavily", "base_url": s.Config.TavilyBaseURL, "configured": s.Provider.Configured(), "timeout": s.Config.UpstreamTimeout.String(), "database": "PostgreSQL", "retention_days": s.Config.RetentionDays, "config_source": "environment", "version": "1.0.0"})
}
func (s *Server) audits(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.session(w, r, true); !ok {
		return
	}
	rows, e := s.DB.Pool.Query(r.Context(), `SELECT a.id,u.email,a.action,a.target_id,a.created_at FROM audit_logs a JOIN users u ON u.id=a.actor_id ORDER BY a.created_at DESC LIMIT 100`)
	if e != nil {
		s.internal(w, r, e)
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, email, action, target string
		var created time.Time
		if e = rows.Scan(&id, &email, &action, &target, &created); e != nil {
			s.internal(w, r, e)
			return
		}
		out = append(out, map[string]any{"id": id, "actor": email, "action": action, "target_id": target, "created_at": created})
	}
	if e = rows.Err(); e != nil {
		s.internal(w, r, e)
		return
	}
	respond(w, 200, out)
}
