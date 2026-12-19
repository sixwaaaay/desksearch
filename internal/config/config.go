package config

import (
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Addr, PublicURL, DatabaseURL, TavilyBaseURL, TavilyAPIKey string
	DBMaxConns                                                int32
	UpstreamTimeout, ShutdownTimeout, SessionTTL              time.Duration
	CookieSecure                                              bool
	LogLevel                                                  slog.Level
	RetentionDays                                             int
}

func Load() (Config, error) {
	c := Config{Addr: env("HTTP_ADDR", ":8080"), PublicURL: env("PUBLIC_URL", "http://localhost:8080"), DatabaseURL: os.Getenv("DATABASE_URL"), TavilyBaseURL: env("TAVILY_BASE_URL", "https://tavily.ivanli.cc/api/tavily"), TavilyAPIKey: os.Getenv("TAVILY_API_KEY")}
	if c.DatabaseURL == "" {
		return c, fmt.Errorf("DATABASE_URL is required")
	}
	u, e := url.Parse(c.PublicURL)
	if e != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return c, fmt.Errorf("PUBLIC_URL must be an HTTP(S) origin")
	}
	c.PublicURL = strings.TrimRight(c.PublicURL, "/")
	u, e = url.Parse(c.TavilyBaseURL)
	if e != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return c, fmt.Errorf("invalid TAVILY_BASE_URL")
	}
	if u.Scheme != "https" && u.Hostname() != "localhost" && u.Hostname() != "127.0.0.1" && u.Hostname() != "::1" {
		return c, fmt.Errorf("TAVILY_BASE_URL requires HTTPS except for loopback tests")
	}
	c.TavilyBaseURL = strings.TrimRight(c.TavilyBaseURL, "/")
	if c.UpstreamTimeout, e = duration("UPSTREAM_TIMEOUT", "30s", time.Second, 2*time.Minute); e != nil {
		return c, e
	}
	if c.ShutdownTimeout, e = duration("SHUTDOWN_TIMEOUT", "15s", time.Second, time.Minute); e != nil {
		return c, e
	}
	if c.SessionTTL, e = duration("SESSION_TTL", "12h", time.Minute, 7*24*time.Hour); e != nil {
		return c, e
	}
	n, e := integer("DB_MAX_CONNS", 20, 2, 200)
	if e != nil {
		return c, e
	}
	c.DBMaxConns = int32(n)
	if c.RetentionDays, e = integer("LOG_RETENTION_DAYS", 30, 1, 3650); e != nil {
		return c, e
	}
	publicOrigin, _ := url.Parse(c.PublicURL)
	if c.CookieSecure, e = strconv.ParseBool(env("COOKIE_SECURE", strconv.FormatBool(publicOrigin.Scheme == "https"))); e != nil {
		return c, fmt.Errorf("invalid COOKIE_SECURE")
	}
	if c.CookieSecure != (publicOrigin.Scheme == "https") {
		return c, fmt.Errorf("COOKIE_SECURE must match PUBLIC_URL scheme (true for HTTPS, false for local HTTP)")
	}
	if publicOrigin.Scheme == "http" && publicOrigin.Hostname() != "localhost" && publicOrigin.Hostname() != "127.0.0.1" && publicOrigin.Hostname() != "::1" {
		return c, fmt.Errorf("PUBLIC_URL requires HTTPS except for loopback development or SSH tunnels")
	}
	if e = c.LogLevel.UnmarshalText([]byte(env("LOG_LEVEL", "info"))); e != nil {
		return c, fmt.Errorf("invalid LOG_LEVEL")
	}
	return c, nil
}
func env(k, d string) string {
	if v, ok := os.LookupEnv(k); ok {
		return v
	}
	return d
}
func integer(k string, d, min, max int) (int, error) {
	v, e := strconv.Atoi(env(k, strconv.Itoa(d)))
	if e != nil || v < min || v > max {
		return 0, fmt.Errorf("%s must be %d..%d", k, min, max)
	}
	return v, nil
}
func duration(k, d string, min, max time.Duration) (time.Duration, error) {
	v, e := time.ParseDuration(env(k, d))
	if e != nil || v < min || v > max {
		return 0, fmt.Errorf("invalid %s", k)
	}
	return v, nil
}
