package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"desksearch/internal/config"
	"desksearch/internal/search"
	"desksearch/internal/store"
	"desksearch/internal/testutil"
)

type fakeProvider struct{}

func (fakeProvider) Configured() bool { return true }
func (fakeProvider) Search(_ context.Context, r search.Request) (search.Response, error) {
	content := ""
	if r.NeedContent {
		content = "body"
	}
	return search.Response{Query: r.Query, Credits: 1, Results: []search.Result{{Title: "Go", URL: "https://go.dev/", SiteName: "go.dev", Snippet: "summary", Summary: "summary", Content: content, Score: .9}}}, nil
}
func (fakeProvider) Fetch(_ context.Context, u string) (search.Page, error) {
	return search.Page{URL: u, Title: "Go", Content: "# Go\nhello world\nhello again", Credits: .1}, nil
}
func setup(t *testing.T) (*Server, http.Handler, store.User, string) {
	t.Helper()
	db := testutil.DB(t)
	hash, e := PasswordHash("test-password-long")
	if e != nil {
		t.Fatal(e)
	}
	u, e := db.CreateUser(context.Background(), "", store.User{Email: "admin@example.com", PasswordHash: hash, Role: "admin", DailyQuota: 100, RPM: 1000})
	if e != nil {
		t.Fatal(e)
	}
	_, key, e := db.CreateKey(context.Background(), u.ID, store.Key{Name: "test-key", Scopes: []string{"search", "fetch"}, RPM: 1000})
	if e != nil {
		t.Fatal(e)
	}
	s := &Server{DB: db, Provider: fakeProvider{}, Config: config.Config{PublicURL: "http://localhost:8080", SessionTTL: time.Hour, UpstreamTimeout: time.Second}, Logger: slog.New(slog.NewJSONHandler(io.Discard, nil))}
	return s, s.Handler(), u, key
}
func call(h http.Handler, method, path, body, token string, cookie *http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	if cookie != nil {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}
func TestCompatibilityContracts(t *testing.T) {
	_, h, _, token := setup(t)
	cases := []struct{ path, body, want string }{{"/v1/search", `{"query":"go","count":5}`, `"query":"go"`}, {"/v1/tools/search", `{"query":"go","count":50,"need_content":true,"unknown":true}`, `"rerank_score":2.7`}, {"/kimi/search", `{"text_query":"go","limit":5,"enable_page_crawling":true,"timeout_seconds":30}`, `"search_results"`}, {"/kimi/fetch", `{"url":"https://go.dev"}`, "# Go\nhello world"}, {"/v1/tools/fetch", `{"url":"https://go.dev"}`, `"content":"# Go\nhello world`}}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			w := call(h, "POST", tc.path, tc.body, token, nil)
			if w.Code != 200 || !strings.Contains(w.Body.String(), tc.want) {
				t.Fatalf("%d %s", w.Code, w.Body.String())
			}
			if w.Header().Get("X-Request-ID") == "" {
				t.Fatal("missing request ID")
			}
		})
	}
}

func TestKimiRetriesReserveQuotaOnce(t *testing.T) {
	s, h, user, token := setup(t)
	var attempts atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if attempts.Add(1) < 3 {
			w.WriteHeader(522)
			return
		}
		_, _ = w.Write([]byte(`{"results":[{"title":"Go","url":"https://go.dev/","content":"summary"}],"usage":{"credits":1}}`))
	}))
	defer upstream.Close()
	s.Provider = search.NewTavilyWithOptions(upstream.URL, "test-upstream-key", search.TavilyOptions{
		Timeout: time.Second, AttemptTimeout: time.Second, MaxAttempts: 3,
		RetryBaseDelay: time.Millisecond, Logger: s.Logger,
	})
	w := call(h, "POST", "/kimi/search", `{"text_query":"go","search_mode":"links"}`, token, nil)
	if w.Code != 200 || attempts.Load() != 3 || !strings.Contains(w.Body.String(), `"search_results"`) {
		t.Fatalf("status=%d attempts=%d", w.Code, attempts.Load())
	}
	var used, rows, status int
	if err := s.DB.Pool.QueryRow(context.Background(), "SELECT used_today FROM users WHERE id=$1", user.ID).Scan(&used); err != nil {
		t.Fatal(err)
	}
	if err := s.DB.Pool.QueryRow(context.Background(), "SELECT count(*),max(status) FROM request_logs WHERE user_id=$1", user.ID).Scan(&rows, &status); err != nil {
		t.Fatal(err)
	}
	if used != 1 || rows != 1 || status != 200 {
		t.Fatalf("retries duplicated reservation: used=%d rows=%d status=%d", used, rows, status)
	}
}

func TestBrowserLoopbackOrigin(t *testing.T) {
	s, _, _, _ := setup(t)
	for _, tc := range []struct {
		configured, host, origin string
		ok                       bool
	}{
		{"http://127.0.0.1:8080", "localhost:8080", "http://localhost:8080", true},
		{"http://localhost:8080", "127.0.0.1:8080", "http://127.0.0.1:8080", true},
		{"http://127.0.0.1:8080", "localhost:8080", "http://localhost:8081", false},
		{"http://127.0.0.1:8080", "evil.example:8080", "http://localhost:8080", false},
		{"http://127.0.0.1:8080", "evil.example:8080", "http://evil.example:8080", false},
		{"https://search.example.com", "localhost:8080", "http://localhost:8080", false},
		{"https://search.example.com", "search.example.com", "https://search.example.com", true},
	} {
		s.Config.PublicURL = tc.configured
		r := httptest.NewRequest("POST", "http://"+tc.host+"/api/auth/login", nil)
		if s.allowedOrigin(r, tc.origin) != tc.ok {
			t.Errorf("origin check: %+v", tc)
		}
	}
}
func TestAuthValidationAndQuota(t *testing.T) {
	s, h, u, token := setup(t)
	for _, tc := range []struct {
		body, key string
		want      int
	}{{`{"query":"go"}`, "", 401}, {`{"query":""}`, token, 400}, {`{"query":"go","count":0}`, token, 400}, {`{"query":"go","count":51}`, token, 400}, {`{"query":"go"}{}`, token, 400}, {`no JSON`, token, 400}} {
		w := call(h, "POST", "/v1/search", tc.body, tc.key, nil)
		if w.Code != tc.want {
			t.Fatalf("want %d got %d: %s", tc.want, w.Code, w.Body.String())
		}
	}
	got, _ := s.DB.User(context.Background(), u.ID)
	if got.UsedToday != 0 {
		t.Fatal("invalid requests charged quota")
	}
	s.DB.Pool.Exec(context.Background(), "UPDATE users SET daily_quota=0 WHERE id=$1", u.ID)
	if w := call(h, "POST", "/v1/search", `{"query":"go"}`, token, nil); w.Code != 402 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := call(h, "POST", "/v1/fetch", `{"url":"http://169.254.169.254/"}`, token, nil); w.Code != 403 {
		t.Fatal(w.Code, w.Body.String())
	}
}
func TestLoginManagementAndIsolation(t *testing.T) {
	s, h, u, _ := setup(t)
	bad := call(h, "POST", "/api/auth/login", `{"email":"admin@example.com","password":"wrong"}`, "", nil)
	if bad.Code != 401 {
		t.Fatal(bad.Code)
	}
	login := call(h, "POST", "/api/auth/login", `{"email":"admin@example.com","password":"test-password-long"}`, "", nil)
	if login.Code != 200 || len(login.Result().Cookies()) != 1 {
		t.Fatalf("%d %s", login.Code, login.Body.String())
	}
	cookie := login.Result().Cookies()[0]
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode {
		t.Fatal("unsafe session cookie")
	}
	me := call(h, "GET", "/api/me", "", "", cookie)
	if me.Code != 200 || strings.Contains(me.Body.String(), "password_hash") {
		t.Fatal(me.Code, me.Body.String())
	}
	key := call(h, "POST", "/api/keys", `{"name":"new key","scopes":["search"],"rpm":10}`, "", cookie)
	if key.Code != 201 {
		t.Fatal(key.Code, key.Body.String())
	}
	var k struct {
		Token string `json:"token"`
	}
	json.Unmarshal(key.Body.Bytes(), &k)
	list := call(h, "GET", "/api/keys", "", "", cookie)
	if strings.Contains(list.Body.String(), k.Token) || strings.Contains(list.Body.String(), "token_hash") {
		t.Fatal("secret disclosed in key list")
	}
	other, e := s.DB.CreateUser(context.Background(), u.ID, store.User{Email: "other@example.com", PasswordHash: u.PasswordHash, Role: "user", DailyQuota: 100, RPM: 60})
	if e != nil {
		t.Fatal(e)
	}
	ot := store.Token("")
	s.DB.NewSession(context.Background(), other.ID, ot, time.Hour)
	oc := &http.Cookie{Name: "ds_session", Value: ot}
	for _, path := range []string{"/api/admin/users", "/api/admin/system", "/api/logs?all=true", "/api/usage?all=true"} {
		w := call(h, "GET", path, "", "", oc)
		if w.Code != 403 {
			t.Fatalf("%s allowed: %d", path, w.Code)
		}
	}
	r := httptest.NewRequest("POST", "/api/keys", bytes.NewBufferString(`{"name":"evil"}`))
	r.Header.Set("Origin", "https://evil.example")
	r.Header.Set("Content-Type", "application/json")
	r.AddCookie(cookie)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("CSRF accepted")
	}
	logout := call(h, "POST", "/api/auth/logout", `{}`, "", cookie)
	if logout.Code != 200 {
		t.Fatal(logout.Code)
	}
	if call(h, "GET", "/api/me", "", "", cookie).Code != 401 {
		t.Fatal("session valid after logout")
	}
}
func TestAlphaSearchOpenFindAndIsolation(t *testing.T) {
	s, h, _, key := setup(t)
	w := call(h, "POST", "/v1/alpha/search", `{"commands":{"search_query":[{"q":"go","domains":["go.dev"]}],"response_length":"short"}}`, key, nil)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var out struct {
		Output  string `json:"output"`
		Results []struct {
			Ref string `json:"ref_id"`
		} `json:"results"`
	}
	if e := json.Unmarshal(w.Body.Bytes(), &out); e != nil || len(out.Results) != 1 || out.Output == "" {
		t.Fatal(w.Body.String())
	}
	ref := out.Results[0].Ref
	for _, body := range []string{`{"commands":{"open":[{"ref_id":"` + ref + `","lineno":1}]}}`, `{"commands":{"find":[{"ref_id":"` + ref + `","pattern":"hello"}]}}`} {
		w = call(h, "POST", "/v1/alpha/search", body, key, nil)
		if w.Code != 200 || !strings.Contains(w.Body.String(), "hello") {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	u, e := s.DB.CreateUser(context.Background(), "", store.User{Email: "other@example.com", PasswordHash: "hash", Role: "user", DailyQuota: 100, RPM: 60})
	if e != nil {
		t.Fatal(e)
	}
	_, other, e := s.DB.CreateKey(context.Background(), u.ID, store.Key{Name: "other", Scopes: []string{"fetch"}, RPM: 60})
	if e != nil {
		t.Fatal(e)
	}
	w = call(h, "POST", "/v1/alpha/search", `{"commands":{"open":[{"ref_id":"`+ref+`"}]}}`, other, nil)
	if w.Code != 400 {
		t.Fatal("cross-user reference opened", w.Code)
	}
	w = call(h, "POST", "/v1/alpha/search", `{"commands":{"image_query":[{"q":"go"}]}}`, key, nil)
	if w.Code != 400 {
		t.Fatal("unsupported operation accepted")
	}
}
func TestPasswordRules(t *testing.T) {
	for _, p := range []string{"short", strings.Repeat("x", 73)} {
		if _, e := PasswordHash(p); e == nil {
			t.Fatal("weak password accepted")
		}
	}
}

func TestAdminMutations(t *testing.T) {
	s, h, u, _ := setup(t)
	ctx := context.Background()
	token := store.Token("")
	if e := s.DB.NewSession(ctx, u.ID, token, time.Hour); e != nil {
		t.Fatal(e)
	}
	cookie := &http.Cookie{Name: "ds_session", Value: token}
	w := call(h, "POST", "/api/admin/users", `{"email":"new@example.com","password":"new-password-long","daily_quota":50,"rpm":10}`, "", cookie)
	if w.Code != 201 {
		t.Fatal(w.Code, w.Body.String())
	}
	var created store.User
	json.Unmarshal(w.Body.Bytes(), &created)
	w = call(h, "PATCH", "/api/admin/users/"+created.ID, `{"daily_quota":100,"rpm":20,"active":false}`, "", cookie)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	got, e := s.DB.User(ctx, created.ID)
	if e != nil || got.Active || got.DailyQuota != 100 {
		t.Fatalf("%+v %v", got, e)
	}
	w = call(h, "PATCH", "/api/admin/users/"+u.ID, `{"role":"user"}`, "", cookie)
	if w.Code != 409 {
		t.Fatal(w.Code, w.Body.String())
	}
	for _, p := range []string{"/api/admin/users", "/api/admin/system", "/api/admin/audit", "/api/usage?all=true", "/api/logs?all=true"} {
		w = call(h, "GET", p, "", "", cookie)
		if w.Code != 200 {
			t.Fatal(p, w.Code, w.Body.String())
		}
	}
	w = call(h, "POST", "/api/me/password", `{"current_password":"test-password-long","new_password":"changed-password-long"}`, "", cookie)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w = call(h, "GET", "/api/me", "", "", cookie); w.Code != 401 {
		t.Fatal("password change retained session")
	}
}

func TestAlphaValidationAndBodyBounds(t *testing.T) {
	_, h, _, token := setup(t)
	for _, body := range []string{`{}`, `{"commands":{"search_query":[{"q":"go"}]},"settings":{"external_web_access":"cached"}}`, `{"commands":{"search_query":[{"q":"go","domains":["example.com"]}]},"settings":{"filters":{"allowed_domains":["go.dev"]}}}`, `{"commands":{"open":[{"ref_id":"https://go.dev","lineno":-1}]}}`, `{"commands":{"find":[{"ref_id":"https://go.dev","pattern":""}]}}`, `{"commands":{"search_query":[{"q":"go","recency":0}]}}`} {
		w := call(h, "POST", "/v1/alpha/search", body, token, nil)
		if w.Code != 400 {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	w := call(h, "POST", "/v1/search", `{"query":"`+strings.Repeat("x", 1<<20)+`"}`, token, nil)
	if w.Code != 413 {
		t.Fatal(w.Code, w.Body.String())
	}
	req := httptest.NewRequest("POST", "/v1/search", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "text/plain")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 415 {
		t.Fatal(w.Code)
	}
}
func TestStaticAssetsAndHealth(t *testing.T) {
	_, h, _, _ := setup(t)
	for _, p := range []string{"/", "/keys", "/healthz", "/readyz"} {
		w := call(h, "GET", p, "", "", nil)
		if w.Code != 200 {
			t.Fatal(p, w.Code, w.Body.String())
		}
	}
	w := call(h, "GET", "/api/missing", "", "", nil)
	if w.Code != 404 || !strings.Contains(w.Body.String(), "not_found") {
		t.Fatal(w.Code, w.Body.String())
	}
	if call(h, "GET", "/assets/missing.js", "", "", nil).Code != 404 {
		t.Fatal("missing asset served HTML")
	}
}
