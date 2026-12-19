// Package testutil provides isolated PostgreSQL schemas for integration tests.
package testutil

import (
	"context"
	"net/url"
	"os"
	"testing"

	"desksearch/internal/store"
	"github.com/jackc/pgx/v5"
)

func DB(t *testing.T) *store.Store {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set; PostgreSQL integration test skipped")
	}
	ctx := context.Background()
	conn, e := pgx.Connect(ctx, dsn)
	if e != nil {
		t.Fatal(e)
	}
	name := "test_" + store.ID()
	quoted := pgx.Identifier{name}.Sanitize()
	if _, e = conn.Exec(ctx, "CREATE SCHEMA "+quoted); e != nil {
		t.Fatal(e)
	}
	u, e := url.Parse(dsn)
	if e != nil {
		t.Fatal(e)
	}
	q := u.Query()
	q.Set("search_path", name)
	u.RawQuery = q.Encode()
	db, e := store.Open(ctx, u.String(), 20)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() {
		db.Pool.Close()
		_, e := conn.Exec(context.Background(), "DROP SCHEMA "+quoted+" CASCADE")
		if e != nil {
			t.Error(e)
		}
		conn.Close(context.Background())
	})
	if e = db.Migrate(ctx); e != nil {
		t.Fatal(e)
	}
	return db
}
