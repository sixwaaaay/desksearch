package search

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestValidate(t *testing.T) {
	for _, tc := range []struct {
		name string
		r    Request
		ok   bool
	}{{"default", Request{Query: " hello "}, true}, {"empty", Request{}, false}, {"too long", Request{Query: strings.Repeat("字", 10001)}, false}, {"count", Request{Query: "go", Count: 51}, false}, {"negative", Request{Query: "go", Count: -1}, false}, {"topic", Request{Query: "go", Topic: "other"}, false}, {"depth", Request{Query: "go", Depth: "other"}, false}, {"domain", Request{Query: "go", IncludeDomains: []string{"https://example.com"}}, false}, {"time", Request{Query: "go", TimeRange: "hour"}, false}} {
		t.Run(tc.name, func(t *testing.T) {
			e := Validate(&tc.r, 50)
			if (e == nil) != tc.ok {
				t.Fatal(e)
			}
		})
	}
}
func TestURLPolicy(t *testing.T) {
	for _, u := range []string{"http://127.0.0.1", "https://10.0.0.1", "http://169.254.169.254", "http://[::1]", "http://[::ffff:127.0.0.1]", "file:///etc/passwd", "http://user:pass@example.com", "http://localhost.", "https://host.local", "https://example.com:9999", "http://2130706433"} {
		if ValidateURL(u) == nil {
			t.Errorf("accepted %q", u)
		}
	}
	for _, u := range []string{"https://example.com/a?b=c", "https://go.dev/doc/"} {
		if e := ValidateURL(u); e != nil {
			t.Error(e)
		}
	}
}
func TestTavilyContract(t *testing.T) {
	calls := 0
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Header.Get("Authorization") != "Bearer secret-test" {
			t.Error("missing upstream credential")
		}
		var body map[string]any
		if e := json.NewDecoder(r.Body).Decode(&body); e != nil {
			t.Error(e)
		}
		if _, ok := body["api_key"]; ok {
			t.Error("credential in request body")
		}
		if r.URL.Path == "/search" {
			if body["max_results"] != float64(5) || body["include_answer"] != false || body["include_raw_content"] != true {
				t.Errorf("bad params: %v", body)
			}
			w.Write([]byte(`{"results":[{"title":"Go","url":"https://go.dev","content":"summary","raw_content":"body","score":0.9,"published_date":"2026-12-01"}],"usage":{"credits":1}}`))
		} else {
			w.Write([]byte(`{"results":[{"url":"https://go.dev","raw_content":"# Go"}],"usage":{"credits":0.1}}`))
		}
	}))
	defer up.Close()
	p := NewTavily(up.URL, "secret-test", time.Second)
	out, e := p.Search(context.Background(), Request{Query: "go", Count: 5, NeedContent: true})
	if e != nil || len(out.Results) != 1 || out.Results[0].Content != "body" || out.Credits != 1 {
		t.Fatalf("%+v %v", out, e)
	}
	page, e := p.Fetch(context.Background(), "https://go.dev")
	if e != nil || page.Content != "# Go" {
		t.Fatalf("%+v %v", page, e)
	}
	if calls != 2 {
		t.Fatal(calls)
	}
}
func TestUpstreamErrorsRedacted(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   int
	}{{"unauthorized", 401, `{"error":"secret-test"}`, 502}, {"limited", 429, `secret-test`, 503}, {"invalid JSON", 200, `<html>secret-test</html>`, 502}, {"missing results", 200, `{}`, 502}, {"oversized", 200, strings.Repeat("x", 10*1024*1024+1), 502}} {
		t.Run(tc.name, func(t *testing.T) {
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(tc.status); w.Write([]byte(tc.body)) }))
			defer up.Close()
			p := NewTavily(up.URL, "secret-test", time.Second)
			_, e := p.Search(context.Background(), Request{Query: "go", Count: 1})
			var se *Error
			if !errors.As(e, &se) || se.Status != tc.want || strings.Contains(e.Error(), "secret-test") {
				t.Fatalf("%v", e)
			}
		})
	}
}
func TestTimeoutAndNotConfigured(t *testing.T) {
	p := NewTavily("https://example.com", "", time.Second)
	_, e := p.Search(context.Background(), Request{Query: "go", Count: 1})
	var se *Error
	if !errors.As(e, &se) || se.Status != 503 {
		t.Fatal(e)
	}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { time.Sleep(50 * time.Millisecond) }))
	defer up.Close()
	p = NewTavily(up.URL, "test", time.Millisecond)
	_, e = p.Search(context.Background(), Request{Query: "go", Count: 1})
	if !errors.As(e, &se) || se.Status != 504 {
		t.Fatal(e)
	}
}
