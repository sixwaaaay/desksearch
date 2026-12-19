package store

import (
	"context"
	"fmt"
)

// CheckSchema verifies every embedded migration before accepting traffic.
func (s *Store) CheckSchema(ctx context.Context) error {
	entries, e := migrations.ReadDir("migrations")
	if e != nil {
		return e
	}
	for _, f := range entries {
		var checksum string
		if e = s.Pool.QueryRow(ctx, "SELECT checksum FROM schema_migrations WHERE version=$1", f.Name()).Scan(&checksum); e != nil {
			return fmt.Errorf("database schema is out of date; run desksearch migrate")
		}
		data, e := migrations.ReadFile("migrations/" + f.Name())
		if e != nil {
			return e
		}
		if checksum != Hash(string(data)) {
			return fmt.Errorf("migration checksum mismatch: %s", f.Name())
		}
	}
	return nil
}
