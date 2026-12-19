package store_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"desksearch/internal/store"
	"desksearch/internal/testutil"
)

func user(t *testing.T, db *store.Store, quota, rpm int) store.User {
	t.Helper()
	u, e := db.CreateUser(context.Background(), "", store.User{Email: store.ID() + "@example.com", PasswordHash: "test-only", Role: "user", DailyQuota: quota, RPM: rpm})
	if e != nil {
		t.Fatal(e)
	}
	return u
}
func key(t *testing.T, db *store.Store, u store.User, rpm int) (store.Key, string) {
	t.Helper()
	k, token, e := db.CreateKey(context.Background(), u.ID, store.Key{Name: "test", Scopes: []string{"search", "fetch"}, RPM: rpm})
	if e != nil {
		t.Fatal(e)
	}
	return k, token
}
func TestConcurrentQuotaAndIsolation(t *testing.T) {
	db := testutil.DB(t)
	u := user(t, db, 7, 1000)
	_, token := key(t, db, u, 1000)
	var ok atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 40; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			e := db.Reserve(context.Background(), token, "", store.ID(), "test", "search")
			if e == nil {
				ok.Add(1)
			} else if !errors.Is(e, store.ErrQuota) {
				t.Error(e)
			}
		}()
	}
	wg.Wait()
	if ok.Load() != 7 {
		t.Fatalf("accepted %d, want 7", ok.Load())
	}
	got, e := db.User(context.Background(), u.ID)
	if e != nil || got.UsedToday != 7 {
		t.Fatalf("usage=%+v %v", got, e)
	}
	other := user(t, db, 100, 60)
	logs, e := db.Logs(context.Background(), other.ID, 100, 0)
	if e != nil || len(logs) != 0 {
		t.Fatalf("cross-user logs leaked: %v %v", logs, e)
	}
	summary, e := db.Summary(context.Background(), u.ID)
	if e != nil || summary.Requests != 7 || len(summary.Days) != 7 {
		t.Fatalf("summary=%+v %v", summary, e)
	}
}
func TestRateLimitRevocationAndExpiry(t *testing.T) {
	db := testutil.DB(t)
	ctx := context.Background()
	u := user(t, db, 100, 100)
	k, token := key(t, db, u, 1)
	if e := db.Reserve(ctx, token, "", store.ID(), "test", "search"); e != nil {
		t.Fatal(e)
	}
	if e := db.Reserve(ctx, token, "", store.ID(), "test", "search"); !errors.Is(e, store.ErrRate) {
		t.Fatalf("want rate: %v", e)
	}
	if e := db.RevokeKey(ctx, u.ID, k.ID); e != nil {
		t.Fatal(e)
	}
	if e := db.Reserve(ctx, token, "", store.ID(), "test", "search"); !errors.Is(e, store.ErrUnauthorized) {
		t.Fatalf("revoked key accepted: %v", e)
	}
	past := time.Now().Add(-time.Hour)
	_, expired, e := db.CreateKey(ctx, u.ID, store.Key{Name: "expired", Scopes: []string{"search"}, RPM: 60, ExpiresAt: &past})
	if e != nil {
		t.Fatal(e)
	}
	if e = db.Reserve(ctx, expired, "", store.ID(), "test", "search"); !errors.Is(e, store.ErrUnauthorized) {
		t.Fatalf("expired key accepted: %v", e)
	}
	_, limited, e := db.CreateKey(ctx, u.ID, store.Key{Name: "search-only", Scopes: []string{"search"}, RPM: 60})
	if e != nil {
		t.Fatal(e)
	}
	if e = db.Reserve(ctx, limited, "", store.ID(), "test", "fetch"); !errors.Is(e, store.ErrUnauthorized) {
		t.Fatalf("scope bypass: %v", e)
	}
}
func TestSessionsAndLastAdmin(t *testing.T) {
	db := testutil.DB(t)
	ctx := context.Background()
	u, e := db.CreateUser(ctx, "", store.User{Email: "admin@example.com", PasswordHash: "hash", Role: "admin", DailyQuota: 100, RPM: 60})
	if e != nil {
		t.Fatal(e)
	}
	token := store.Token("")
	if e = db.NewSession(ctx, u.ID, token, time.Hour); e != nil {
		t.Fatal(e)
	}
	if got, e := db.Session(ctx, token); e != nil || got.ID != u.ID {
		t.Fatalf("session=%+v %v", got, e)
	}
	u.Active = false
	if e = db.UpdateUser(ctx, u.ID, u, ""); !errors.Is(e, store.ErrConflict) {
		t.Fatalf("last admin disabled: %v", e)
	}
	u.Active = true
	if e = db.ChangePassword(ctx, u.ID, "new-hash"); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Session(ctx, token); !errors.Is(e, store.ErrUnauthorized) {
		t.Fatal("password change did not revoke sessions")
	}
	if e = db.NewAuthenticatedSession(ctx, u.ID, store.Token(""), time.Hour, "hash"); !errors.Is(e, store.ErrUnauthorized) {
		t.Fatal("old password verification created a new session after reset", e)
	}
}
func TestMigrationsCleanupAndRefs(t *testing.T) {
	db := testutil.DB(t)
	ctx := context.Background()
	if e := db.Migrate(ctx); e != nil {
		t.Fatal("migration not idempotent", e)
	}
	u := user(t, db, 100, 60)
	other := user(t, db, 100, 60)
	ref, e := db.SaveRef(ctx, u.ID, "https://example.com")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.ResolveRef(ctx, other.ID, ref); e == nil {
		t.Fatal("cross-user reference leak")
	}
	if _, e = db.Pool.Exec(ctx, "UPDATE alpha_refs SET expires_at=now()-interval '1 second'"); e != nil {
		t.Fatal(e)
	}
	if e = db.Cleanup(ctx, 30); e != nil {
		t.Fatal(e)
	}
	var n int
	db.Pool.QueryRow(ctx, "SELECT count(*) FROM alpha_refs").Scan(&n)
	if n != 0 {
		t.Fatal("expired references not deleted")
	}
}
func TestUTCDayReset(t *testing.T) {
	db := testutil.DB(t)
	ctx := context.Background()
	u := user(t, db, 1, 60)
	_, token := key(t, db, u, 60)
	db.Pool.Exec(ctx, "UPDATE users SET used_day=current_date-1,used_today=999 WHERE id=$1", u.ID)
	if e := db.Reserve(ctx, token, "", store.ID(), "test", "search"); e != nil {
		t.Fatal(e)
	}
	got, _ := db.User(ctx, u.ID)
	if got.UsedToday != 1 {
		t.Fatalf("usage did not reset: %d", got.UsedToday)
	}
}
