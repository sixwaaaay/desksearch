package config

import (
	"strings"
	"testing"
	"time"
)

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

func TestScopedUpstreamProxyConfig(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://localhost/test")
	t.Setenv("PUBLIC_URL", "http://localhost:8080")
	t.Setenv("COOKIE_SECURE", "false")
	for _, value := range []string{"http://proxy.example:8080", "https://proxy.example", "socks5://proxy.example:2080", "socks5h://proxy.example:2080"} {
		t.Setenv("UPSTREAM_PROXY_URL", value)
		config, err := Load()
		if err != nil || config.UpstreamProxyURL.String() != value {
			t.Fatalf("supported proxy rejected: %v", err)
		}
	}
	for _, value := range []string{"http://", "file:///tmp/proxy", "ftp://proxy.example", "http://proxy.example/path", "http://proxy.example?key=x", "http://proxy.example/#fragment", "http://private-sentinel:%zz@proxy.example"} {
		t.Setenv("UPSTREAM_PROXY_URL", value)
		_, err := Load()
		if err == nil {
			t.Fatal("invalid proxy accepted")
		}
		if strings.Contains(err.Error(), "private-sentinel") {
			t.Fatal("proxy credential leaked to config error")
		}
	}
}

func TestUpstreamRetryConfig(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://localhost/test")
	t.Setenv("PUBLIC_URL", "http://localhost:8080")
	t.Setenv("COOKIE_SECURE", "false")
	c, err := Load()
	if err != nil || c.UpstreamMaxAttempts != 3 || c.UpstreamAttemptTimeout != 15*time.Second || c.UpstreamRetryBaseDelay != 250*time.Millisecond {
		t.Fatalf("unexpected retry defaults: %v", err)
	}
	for _, tc := range []struct{ key, value string }{
		{"UPSTREAM_MAX_ATTEMPTS", "0"}, {"UPSTREAM_MAX_ATTEMPTS", "6"},
		{"UPSTREAM_MAX_ATTEMPTS", "no"}, {"UPSTREAM_ATTEMPT_TIMEOUT", "0s"},
		{"UPSTREAM_ATTEMPT_TIMEOUT", "3m"}, {"UPSTREAM_RETRY_BASE_DELAY", "0ms"},
		{"UPSTREAM_RETRY_BASE_DELAY", "3s"},
	} {
		t.Run(tc.key+tc.value, func(t *testing.T) {
			t.Setenv(tc.key, tc.value)
			if _, err := Load(); err == nil {
				t.Fatal("invalid retry configuration accepted")
			}
		})
	}
	t.Setenv("UPSTREAM_MAX_ATTEMPTS", "1")
	t.Setenv("UPSTREAM_TIMEOUT", "1s")
	c, err = Load()
	if err != nil || c.UpstreamMaxAttempts != 1 || c.UpstreamAttemptTimeout != time.Second {
		t.Fatal("single-attempt mode or total timeout cap not respected")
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
