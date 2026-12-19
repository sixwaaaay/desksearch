package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrations embed.FS

var ErrUnauthorized = errors.New("unauthorized")
var ErrQuota = errors.New("daily quota exhausted")
var ErrRate = errors.New("rate limit exceeded")
var ErrConflict = errors.New("conflict")

type Store struct{ Pool *pgxpool.Pool }
type User struct {
	ID           string    `json:"id"`
	Email        string    `json:"email"`
	PasswordHash string    `json:"-"`
	Role         string    `json:"role"`
	Active       bool      `json:"active"`
	DailyQuota   int       `json:"daily_quota"`
	RPM          int       `json:"rpm"`
	UsedToday    int       `json:"used_today"`
	CreatedAt    time.Time `json:"created_at"`
}
type Key struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Prefix     string     `json:"prefix"`
	Scopes     []string   `json:"scopes"`
	RPM        int        `json:"rpm"`
	ExpiresAt  *time.Time `json:"expires_at"`
	RevokedAt  *time.Time `json:"revoked_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
	CreatedAt  time.Time  `json:"created_at"`
}
type Log struct {
	ID          string    `json:"id"`
	Email       string    `json:"email"`
	KeyName     string    `json:"key_name"`
	Protocol    string    `json:"protocol"`
	Operation   string    `json:"operation"`
	Status      int       `json:"status"`
	ResultCount int       `json:"result_count"`
	DurationMS  int64     `json:"duration_ms"`
	Credits     float64   `json:"upstream_credits"`
	ErrorCode   string    `json:"error_code"`
	CreatedAt   time.Time `json:"created_at"`
}

func ID() string {
	b := make([]byte, 16)
	if _, e := rand.Read(b); e != nil {
		panic(e)
	}
	return hex.EncodeToString(b)
}
func Token(prefix string) string {
	b := make([]byte, 32)
	if _, e := rand.Read(b); e != nil {
		panic(e)
	}
	return prefix + hex.EncodeToString(b)
}
func Hash(v string) string { b := sha256.Sum256([]byte(v)); return hex.EncodeToString(b[:]) }
func Open(ctx context.Context, dsn string, max int32) (*Store, error) {
	c, e := pgxpool.ParseConfig(dsn)
	if e != nil {
		return nil, errors.New("invalid database configuration")
	}
	c.MaxConns = max
	c.ConnConfig.ConnectTimeout = 5 * time.Second
	c.ConnConfig.RuntimeParams["timezone"] = "UTC"
	c.ConnConfig.RuntimeParams["statement_timeout"] = "10000"
	p, e := pgxpool.NewWithConfig(ctx, c)
	if e != nil {
		return nil, e
	}
	if e = p.Ping(ctx); e != nil {
		p.Close()
		return nil, errors.New("database unavailable")
	}
	return &Store{p}, nil
}
func (s *Store) Migrate(ctx context.Context) error {
	tx, e := s.Pool.Begin(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	if _, e = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(812347019)"); e != nil {
		return e
	}
	if _, e = tx.Exec(ctx, "CREATE TABLE IF NOT EXISTS schema_migrations(version text PRIMARY KEY, checksum text NOT NULL, applied_at timestamptz NOT NULL DEFAULT now())"); e != nil {
		return e
	}
	entries, e := migrations.ReadDir("migrations")
	if e != nil {
		return e
	}
	for _, f := range entries {
		data, e := migrations.ReadFile("migrations/" + f.Name())
		if e != nil {
			return e
		}
		var checksum string
		e = tx.QueryRow(ctx, "SELECT checksum FROM schema_migrations WHERE version=$1", f.Name()).Scan(&checksum)
		if e == nil {
			if checksum != Hash(string(data)) {
				return fmt.Errorf("migration checksum mismatch: %s", f.Name())
			}
			continue
		}
		if !errors.Is(e, pgx.ErrNoRows) {
			return e
		}
		if _, e = tx.Exec(ctx, string(data)); e != nil {
			return fmt.Errorf("migration %s: %w", f.Name(), e)
		}
		if _, e = tx.Exec(ctx, "INSERT INTO schema_migrations(version,checksum) VALUES($1,$2)", f.Name(), Hash(string(data))); e != nil {
			return e
		}
	}
	return tx.Commit(ctx)
}

const userColumns = "id,email,password_hash,role,active,daily_quota,rpm,CASE WHEN used_day=(now() AT TIME ZONE 'UTC')::date THEN used_today ELSE 0 END,created_at"

func scanUser(r pgx.Row) (u User, e error) {
	e = r.Scan(&u.ID, &u.Email, &u.PasswordHash, &u.Role, &u.Active, &u.DailyQuota, &u.RPM, &u.UsedToday, &u.CreatedAt)
	return
}
func (s *Store) UserByEmail(ctx context.Context, email string) (User, error) {
	return scanUser(s.Pool.QueryRow(ctx, "SELECT "+userColumns+" FROM users WHERE email=$1", strings.ToLower(strings.TrimSpace(email))))
}
func (s *Store) User(ctx context.Context, id string) (User, error) {
	return scanUser(s.Pool.QueryRow(ctx, "SELECT "+userColumns+" FROM users WHERE id=$1", id))
}
func (s *Store) CreateUser(ctx context.Context, actor string, u User) (User, error) {
	tx, e := s.Pool.Begin(ctx)
	if e != nil {
		return u, e
	}
	defer tx.Rollback(ctx)
	u.ID = ID()
	_, e = tx.Exec(ctx, "INSERT INTO users(id,email,password_hash,role,daily_quota,rpm) VALUES($1,$2,$3,$4,$5,$6)", u.ID, u.Email, u.PasswordHash, u.Role, u.DailyQuota, u.RPM)
	if e != nil {
		return u, e
	}
	if actor != "" {
		if e = audit(ctx, tx, actor, "user.create", u.ID); e != nil {
			return u, e
		}
	}
	if e = tx.Commit(ctx); e != nil {
		return u, e
	}
	return s.User(ctx, u.ID)
}
func audit(ctx context.Context, tx pgx.Tx, actor, action, target string) error {
	_, e := tx.Exec(ctx, "INSERT INTO audit_logs(id,actor_id,action,target_id) VALUES($1,$2,$3,$4)", ID(), actor, action, target)
	return e
}
func (s *Store) UpdateUser(ctx context.Context, actor string, u User, newHash string) error {
	tx, e := s.Pool.Begin(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	// Serialize administrator mutations, preventing concurrent last-admin removal.
	if _, e = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(812347020)"); e != nil {
		return e
	}
	old, e := scanUser(tx.QueryRow(ctx, "SELECT "+userColumns+" FROM users WHERE id=$1 FOR UPDATE", u.ID))
	if e != nil {
		return e
	}
	if old.Role == "admin" && old.Active && (u.Role != "admin" || !u.Active) {
		var count int
		if e = tx.QueryRow(ctx, "SELECT count(*) FROM users WHERE role='admin' AND active").Scan(&count); e != nil {
			return e
		}
		if count <= 1 {
			return ErrConflict
		}
	}
	_, e = tx.Exec(ctx, "UPDATE users SET role=$2,active=$3,daily_quota=$4,rpm=$5,password_hash=CASE WHEN $6='' THEN password_hash ELSE $6 END WHERE id=$1", u.ID, u.Role, u.Active, u.DailyQuota, u.RPM, newHash)
	if e != nil {
		return e
	}
	if newHash != "" || !u.Active {
		if _, e = tx.Exec(ctx, "DELETE FROM sessions WHERE user_id=$1", u.ID); e != nil {
			return e
		}
	}
	if e = audit(ctx, tx, actor, "user.update", u.ID); e != nil {
		return e
	}
	return tx.Commit(ctx)
}
func (s *Store) Users(ctx context.Context) ([]User, error) {
	rows, e := s.Pool.Query(ctx, "SELECT "+userColumns+" FROM users ORDER BY created_at DESC LIMIT 1000")
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []User{}
	for rows.Next() {
		u, e := scanUser(rows)
		if e != nil {
			return nil, e
		}
		out = append(out, u)
	}
	return out, rows.Err()
}
func (s *Store) NewSession(ctx context.Context, user, token string, ttl time.Duration) error {
	return s.NewAuthenticatedSession(ctx, user, token, ttl, "")
}

// Lock against password reset/disable so a previously verified password cannot
// create a new session after the administrator has revoked access.
func (s *Store) NewAuthenticatedSession(ctx context.Context, user, token string, ttl time.Duration, verifiedHash string) error {
	tx, e := s.Pool.Begin(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	var hash string
	if e = tx.QueryRow(ctx, "SELECT password_hash FROM users WHERE id=$1 AND active FOR SHARE", user).Scan(&hash); e != nil {
		if errors.Is(e, pgx.ErrNoRows) {
			return ErrUnauthorized
		}
		return e
	}
	if verifiedHash != "" && hash != verifiedHash {
		return ErrUnauthorized
	}
	if _, e = tx.Exec(ctx, "INSERT INTO sessions(token_hash,user_id,expires_at) VALUES($1,$2,now()+$3 * interval '1 second')", Hash(token), user, int64(ttl.Seconds())); e != nil {
		return e
	}
	return tx.Commit(ctx)
}
func (s *Store) Session(ctx context.Context, token string) (User, error) {
	var id string
	e := s.Pool.QueryRow(ctx, "SELECT s.user_id FROM sessions s JOIN users u ON u.id=s.user_id WHERE token_hash=$1 AND expires_at>now() AND u.active", Hash(token)).Scan(&id)
	if e != nil {
		if errors.Is(e, pgx.ErrNoRows) {
			return User{}, ErrUnauthorized
		}
		return User{}, e
	}
	u, e := s.User(ctx, id)
	if e == nil && !u.Active {
		return User{}, ErrUnauthorized
	}
	return u, e
}
func (s *Store) Logout(ctx context.Context, token string) error {
	_, e := s.Pool.Exec(ctx, "DELETE FROM sessions WHERE token_hash=$1", Hash(token))
	return e
}
func (s *Store) ChangePassword(ctx context.Context, user, hash string) error {
	tx, e := s.Pool.Begin(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	if _, e = tx.Exec(ctx, "UPDATE users SET password_hash=$2 WHERE id=$1", user, hash); e != nil {
		return e
	}
	if _, e = tx.Exec(ctx, "DELETE FROM sessions WHERE user_id=$1", user); e != nil {
		return e
	}
	if e = audit(ctx, tx, user, "password.change", user); e != nil {
		return e
	}
	return tx.Commit(ctx)
}
func (s *Store) LoginAttempt(ctx context.Context, bucket string) (bool, error) {
	var n int
	e := s.Pool.QueryRow(ctx, `INSERT INTO rate_windows(bucket,window_start,count) VALUES($1,date_trunc('hour',now()),1) ON CONFLICT(bucket) DO UPDATE SET window_start=excluded.window_start,count=CASE WHEN rate_windows.window_start=excluded.window_start THEN rate_windows.count+1 ELSE 1 END RETURNING count`, "login:"+Hash(bucket)).Scan(&n)
	return n <= 30, e
}
func (s *Store) CreateKey(ctx context.Context, user string, k Key) (Key, string, error) {
	token := Token("ds_")
	k.ID = ID()
	k.Prefix = token[:11]
	tx, e := s.Pool.Begin(ctx)
	if e != nil {
		return k, "", e
	}
	defer tx.Rollback(ctx)
	if _, e = tx.Exec(ctx, "SELECT id FROM users WHERE id=$1 FOR UPDATE", user); e != nil {
		return k, "", e
	}
	var n int
	if e = tx.QueryRow(ctx, "SELECT count(*) FROM api_keys WHERE user_id=$1 AND revoked_at IS NULL", user).Scan(&n); e != nil {
		return k, "", e
	}
	if n >= 50 {
		return k, "", ErrConflict
	}
	e = tx.QueryRow(ctx, "INSERT INTO api_keys(id,user_id,name,prefix,token_hash,scopes,rpm,expires_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8) RETURNING created_at", k.ID, user, k.Name, k.Prefix, Hash(token), k.Scopes, k.RPM, k.ExpiresAt).Scan(&k.CreatedAt)
	if e != nil {
		return k, "", e
	}
	if e = audit(ctx, tx, user, "key.create", k.ID); e != nil {
		return k, "", e
	}
	e = tx.Commit(ctx)
	return k, token, e
}
func (s *Store) Keys(ctx context.Context, user string) ([]Key, error) {
	rows, e := s.Pool.Query(ctx, "SELECT id,name,prefix,scopes,rpm,expires_at,revoked_at,last_used_at,created_at FROM api_keys WHERE user_id=$1 ORDER BY created_at DESC LIMIT 200", user)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []Key{}
	for rows.Next() {
		var k Key
		if e = rows.Scan(&k.ID, &k.Name, &k.Prefix, &k.Scopes, &k.RPM, &k.ExpiresAt, &k.RevokedAt, &k.LastUsedAt, &k.CreatedAt); e != nil {
			return nil, e
		}
		out = append(out, k)
	}
	return out, rows.Err()
}
func (s *Store) RevokeKey(ctx context.Context, user, id string) error {
	tx, e := s.Pool.Begin(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	tag, e := tx.Exec(ctx, "UPDATE api_keys SET revoked_at=coalesce(revoked_at,now()) WHERE id=$1 AND user_id=$2", id, user)
	if e != nil {
		return e
	}
	if tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	if e = audit(ctx, tx, user, "key.revoke", id); e != nil {
		return e
	}
	return tx.Commit(ctx)
}

// Reserve atomically authenticates, applies cross-instance limits and records an accepted attempt.
// Accepted attempts consume one unit, including upstream failures; rejected requests consume none.
func (s *Store) Reserve(ctx context.Context, token, user, id, protocol, op string) error {
	tx, e := s.Pool.Begin(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	keyID := ""
	keyRPM := 0
	var scopes []string
	if token != "" {
		if e = tx.QueryRow(ctx, "SELECT user_id,id FROM api_keys WHERE token_hash=$1", Hash(token)).Scan(&user, &keyID); e != nil {
			if errors.Is(e, pgx.ErrNoRows) {
				return ErrUnauthorized
			}
			return e
		}
	}
	u, e := scanUser(tx.QueryRow(ctx, "SELECT "+userColumns+" FROM users WHERE id=$1 FOR UPDATE", user))
	if e != nil {
		return e
	}
	if !u.Active {
		return ErrUnauthorized
	}
	if keyID != "" {
		e = tx.QueryRow(ctx, "SELECT rpm,scopes FROM api_keys WHERE id=$1 AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at>now()) FOR UPDATE", keyID).Scan(&keyRPM, &scopes)
		if errors.Is(e, pgx.ErrNoRows) {
			return ErrUnauthorized
		}
		if e != nil {
			return e
		}
		found := false
		for _, v := range scopes {
			if v == op {
				found = true
			}
		}
		if !found {
			return ErrUnauthorized
		}
	}
	if u.UsedToday >= u.DailyQuota {
		return ErrQuota
	}
	for _, b := range []struct {
		name  string
		limit int
	}{{"user:" + user, u.RPM}, {"key:" + keyID, keyRPM}} {
		if b.limit == 0 {
			continue
		}
		var count int
		e = tx.QueryRow(ctx, `INSERT INTO rate_windows(bucket,window_start,count) VALUES($1,date_trunc('minute',now()),1) ON CONFLICT(bucket) DO UPDATE SET window_start=excluded.window_start,count=CASE WHEN rate_windows.window_start=excluded.window_start THEN rate_windows.count+1 ELSE 1 END RETURNING count`, b.name).Scan(&count)
		if e != nil {
			return e
		}
		if count > b.limit {
			return ErrRate
		}
	}
	if _, e = tx.Exec(ctx, "UPDATE users SET used_today=CASE WHEN used_day=(now() AT TIME ZONE 'UTC')::date THEN used_today+1 ELSE 1 END,used_day=(now() AT TIME ZONE 'UTC')::date WHERE id=$1", user); e != nil {
		return e
	}
	var key any
	if keyID != "" {
		key = keyID
		if _, e = tx.Exec(ctx, "UPDATE api_keys SET last_used_at=now() WHERE id=$1", keyID); e != nil {
			return e
		}
	}
	if _, e = tx.Exec(ctx, "INSERT INTO request_logs(id,user_id,key_id,protocol,operation) VALUES($1,$2,$3,$4,$5)", id, user, key, protocol, op); e != nil {
		return e
	}
	return tx.Commit(ctx)
}
func (s *Store) Finish(ctx context.Context, id string, status, count int, ms int64, credits float64, code string) error {
	_, e := s.Pool.Exec(ctx, "UPDATE request_logs SET status=$2,result_count=$3,duration_ms=$4,upstream_credits=$5,error_code=$6 WHERE id=$1", id, status, count, ms, credits, code)
	return e
}
func (s *Store) Logs(ctx context.Context, user string, limit, offset int) ([]Log, error) {
	rows, e := s.Pool.Query(ctx, `SELECT l.id,u.email,coalesce(k.name,'控制台'),l.protocol,l.operation,l.status,l.result_count,l.duration_ms,l.upstream_credits,l.error_code,l.created_at FROM request_logs l JOIN users u ON u.id=l.user_id LEFT JOIN api_keys k ON k.id=l.key_id WHERE ($1='' OR l.user_id=$1) ORDER BY l.created_at DESC,l.id DESC LIMIT $2 OFFSET $3`, user, limit, offset)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []Log{}
	for rows.Next() {
		var l Log
		if e = rows.Scan(&l.ID, &l.Email, &l.KeyName, &l.Protocol, &l.Operation, &l.Status, &l.ResultCount, &l.DurationMS, &l.Credits, &l.ErrorCode, &l.CreatedAt); e != nil {
			return nil, e
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

type Day struct {
	Date     string `json:"date"`
	Requests int    `json:"requests"`
	Errors   int    `json:"errors"`
}
type Summary struct {
	Requests   int     `json:"requests"`
	Errors     int     `json:"errors"`
	AverageMS  float64 `json:"average_ms"`
	Credits    float64 `json:"upstream_credits"`
	ActiveKeys int     `json:"active_keys"`
	Days       []Day   `json:"days"`
}

func (s *Store) Summary(ctx context.Context, user string) (Summary, error) {
	v := Summary{Days: []Day{}}
	e := s.Pool.QueryRow(ctx, `SELECT count(*),count(*) FILTER(WHERE status>=400),coalesce(avg(duration_ms) FILTER(WHERE status>0),0),coalesce(sum(upstream_credits),0) FROM request_logs WHERE ($1='' OR user_id=$1) AND created_at>=date_trunc('day',now())`, user).Scan(&v.Requests, &v.Errors, &v.AverageMS, &v.Credits)
	if e != nil {
		return v, e
	}
	e = s.Pool.QueryRow(ctx, "SELECT count(*) FROM api_keys WHERE ($1='' OR user_id=$1) AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at>now())", user).Scan(&v.ActiveKeys)
	if e != nil {
		return v, e
	}
	rows, e := s.Pool.Query(ctx, `SELECT to_char(d,'MM-DD'),count(l.id),count(l.id) FILTER(WHERE l.status>=400) FROM generate_series(date_trunc('day',now())-interval '6 days',date_trunc('day',now()),interval '1 day') d LEFT JOIN request_logs l ON l.created_at>=d AND l.created_at<d+interval '1 day' AND ($1='' OR l.user_id=$1) GROUP BY d ORDER BY d`, user)
	if e != nil {
		return v, e
	}
	defer rows.Close()
	for rows.Next() {
		var d Day
		if e = rows.Scan(&d.Date, &d.Requests, &d.Errors); e != nil {
			return v, e
		}
		v.Days = append(v.Days, d)
	}
	return v, rows.Err()
}
func (s *Store) Cleanup(ctx context.Context, days int) error {
	tx, e := s.Pool.Begin(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	for _, q := range []string{"DELETE FROM sessions WHERE expires_at<now()", "DELETE FROM alpha_refs WHERE expires_at<now()", "DELETE FROM rate_windows WHERE window_start<now()-interval '2 hours'", "UPDATE request_logs SET status=499,error_code='interrupted' WHERE status=0 AND created_at<now()-interval '5 minutes'", "DELETE FROM request_logs WHERE created_at<now()-make_interval(days=>$1)", "DELETE FROM audit_logs WHERE created_at<now()-make_interval(days=>$1)"} {
		if strings.Contains(q, "$1") {
			_, e = tx.Exec(ctx, q, days)
		} else {
			_, e = tx.Exec(ctx, q)
		}
		if e != nil {
			return e
		}
	}
	return tx.Commit(ctx)
}
