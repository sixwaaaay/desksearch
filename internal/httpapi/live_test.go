package httpapi

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"desksearch/internal/search"
)

// Opt-in only: these read-only tests consume real upstream search credits.
func TestLiveTavily(t *testing.T) {
	token := os.Getenv("LIVE_TAVILY_API_KEY")
	if token == "" {
		t.Skip("LIVE_TAVILY_API_KEY is not set")
	}
	s, _, _, key := setup(t)
	base := os.Getenv("TAVILY_BASE_URL")
	if base == "" {
		base = "https://tavily.ivanli.cc/api/tavily"
	}
	s.Provider = search.NewTavily(base, token, 30*time.Second)
	s.Config.UpstreamTimeout = 30 * time.Second
	h := s.Handler()
	for _, tc := range []struct{ path, body string }{{"/v1/tools/search", `{"query":"Go programming language","count":1}`}, {"/kimi/search", `{"text_query":"Go programming language","limit":1}`}, {"/v1/alpha/search", `{"id":"test","model":"ignored","commands":{"search_query":[{"q":"Go programming language","domains":["go.dev"]}],"response_length":"short"}}`}, {"/v1/tools/fetch", `{"url":"https://go.dev/doc/"}`}, {"/kimi/fetch", `{"url":"https://go.dev/doc/"}`}} {
		t.Run(tc.path, func(t *testing.T) {
			w := call(h, "POST", tc.path, tc.body, key, nil)
			if w.Code != 200 {
				t.Fatalf("%d %s", w.Code, w.Body.String())
			}
			if tc.path != "/kimi/fetch" {
				var body map[string]any
				if e := json.Unmarshal(w.Body.Bytes(), &body); e != nil {
					t.Fatal(e)
				}
				if arr, ok := body["results"].([]any); ok && len(arr) == 0 {
					t.Fatal("empty results")
				}
				if arr, ok := body["search_results"].([]any); ok && len(arr) == 0 {
					t.Fatal("empty Kimi results")
				}
			} else if w.Body.Len() == 0 {
				t.Fatal("empty Markdown")
			}
		})
	}
	var n int
	if e := s.DB.Pool.QueryRow(context.Background(), "SELECT count(*) FROM request_logs WHERE status=200").Scan(&n); e != nil || n != 5 {
		t.Fatalf("successful log count=%d %v", n, e)
	}
}
