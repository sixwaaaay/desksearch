package config

import "testing"

func TestCookieOriginConsistency(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://localhost/test")
	for _, tc := range []struct {
		origin, secure string
		ok             bool
	}{
		{"http://localhost:8080", "false", true},
		{"http://127.0.0.1:8080", "true", false},
		{"https://search.example.com", "true", true},
		{"https://search.example.com", "false", false},
		{"http://search.example.com", "false", false},
	} {
		t.Run(tc.origin+tc.secure, func(t *testing.T) {
			t.Setenv("PUBLIC_URL", tc.origin)
			t.Setenv("COOKIE_SECURE", tc.secure)
			_, e := Load()
			if (e == nil) != tc.ok {
				t.Fatalf("unexpected config result: %v", e)
			}
		})
	}
}

func TestConfig(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://localhost/test")
	t.Setenv("COOKIE_SECURE", "false")
	c, e := Load()
	if e != nil || c.DBMaxConns != 20 {
		t.Fatalf("%+v %v", c, e)
	}
	for _, tc := range []struct{ k, v string }{{"PUBLIC_URL", "https://example.com/path"}, {"PUBLIC_URL", "http://example.com?secret=x"}, {"UPSTREAM_TIMEOUT", "0s"}, {"DB_MAX_CONNS", "-1"}, {"SESSION_TTL", "forever"}, {"LOG_LEVEL", "verbose"}, {"LOG_RETENTION_DAYS", "0"}, {"TAVILY_BASE_URL", "file:///etc/passwd"}} {
		t.Run(tc.k+tc.v, func(t *testing.T) {
			t.Setenv(tc.k, tc.v)
			if _, e := Load(); e == nil {
				t.Fatal("invalid config accepted")
			}
		})
	}
}
