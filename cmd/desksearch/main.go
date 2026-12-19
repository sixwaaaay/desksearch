package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"desksearch/internal/config"
	"desksearch/internal/httpapi"
	"desksearch/internal/search"
	"desksearch/internal/store"
)

func main() {
	if e := run(); e != nil {
		slog.Error("application stopped", "error", e)
		os.Exit(1)
	}
}
func run() error {
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		addr := os.Getenv("HTTP_ADDR")
		if addr == "" {
			addr = ":8080"
		}
		_, port, e := net.SplitHostPort(addr)
		if e != nil {
			return fmt.Errorf("invalid HTTP_ADDR")
		}
		client := http.Client{Timeout: 3 * time.Second}
		res, e := client.Get("http://127.0.0.1:" + port + "/readyz")
		if e != nil {
			return fmt.Errorf("readiness probe failed")
		}
		defer res.Body.Close()
		if res.StatusCode != 200 {
			return fmt.Errorf("readiness probe returned %d", res.StatusCode)
		}
		return nil
	}
	c, e := config.Load()
	if e != nil {
		return e
	}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: c.LogLevel}))
	slog.SetDefault(logger)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	db, e := store.Open(ctx, c.DatabaseURL, c.DBMaxConns)
	if e != nil {
		return e
	}
	defer db.Pool.Close()
	command := "serve"
	if len(os.Args) > 1 {
		command = os.Args[1]
	}
	switch command {
	case "migrate":
		return db.Migrate(ctx)
	case "bootstrap-admin":
		email := strings.ToLower(strings.TrimSpace(os.Getenv("ADMIN_EMAIL")))
		password := os.Getenv("ADMIN_PASSWORD")
		if !httpapi.ValidEmail(email) {
			return fmt.Errorf("ADMIN_EMAIL must be a valid email address")
		}
		hash, e := httpapi.PasswordHash(password)
		if e != nil {
			return e
		}
		// The command never overwrites an existing account or resets a password.
		_, e = db.CreateUser(ctx, "", store.User{Email: email, PasswordHash: hash, Role: "admin", DailyQuota: 10000, RPM: 120})
		if e != nil {
			return fmt.Errorf("bootstrap failed; verify migrations and that email is not already registered")
		}
		logger.Info("administrator created", "email", email)
		return nil
	case "cleanup":
		return db.Cleanup(ctx, c.RetentionDays)
	case "serve":
	default:
		return fmt.Errorf("usage: desksearch [serve|migrate|bootstrap-admin|cleanup]")
	}
	// Migrations are an explicit release step; a missing schema is a startup error.
	if e = db.CheckSchema(ctx); e != nil {
		return e
	}
	provider := search.NewTavilyWithOptions(c.TavilyBaseURL, c.TavilyAPIKey, search.TavilyOptions{
		Timeout: c.UpstreamTimeout, AttemptTimeout: c.UpstreamAttemptTimeout,
		MaxAttempts: c.UpstreamMaxAttempts, RetryBaseDelay: c.UpstreamRetryBaseDelay, Logger: logger,
		ProxyURL: c.UpstreamProxyURL,
	})
	app := &httpapi.Server{DB: db, Provider: provider, Config: c, Logger: logger}
	srv := &http.Server{Addr: c.Addr, Handler: app.Handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: c.UpstreamTimeout + 10*time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10}
	done := make(chan error, 1)
	go func() { logger.Info("listening", "address", c.Addr); done <- srv.ListenAndServe() }()
	select {
	case e = <-done:
		if errors.Is(e, http.ErrServerClosed) {
			return nil
		}
		return e
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), c.ShutdownTimeout)
		defer cancel()
		logger.Info("draining requests")
		if e = srv.Shutdown(shutdown); e != nil {
			_ = srv.Close()
			return fmt.Errorf("graceful shutdown timed out")
		}
		return nil
	}
}
