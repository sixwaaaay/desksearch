package store

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
)

func (s *Store) KeyUser(ctx context.Context, token string, scopes []string) (string, error) {
	var id string
	e := s.Pool.QueryRow(ctx, `SELECT k.user_id FROM api_keys k JOIN users u ON u.id=k.user_id WHERE k.token_hash=$1 AND k.revoked_at IS NULL AND (k.expires_at IS NULL OR k.expires_at>now()) AND u.active AND k.scopes @> $2::text[]`, Hash(token), scopes).Scan(&id)
	if errors.Is(e, pgx.ErrNoRows) {
		return "", ErrUnauthorized
	}
	return id, e
}
func (s *Store) SaveRef(ctx context.Context, user, url string) (string, error) {
	id := "dsref_" + ID()
	_, e := s.Pool.Exec(ctx, "INSERT INTO alpha_refs(id,user_id,url) VALUES($1,$2,$3)", id, user, url)
	return id, e
}
func (s *Store) ResolveRef(ctx context.Context, user, id string) (string, error) {
	var url string
	e := s.Pool.QueryRow(ctx, "SELECT url FROM alpha_refs WHERE id=$1 AND user_id=$2 AND expires_at>now()", id, user).Scan(&url)
	return url, e
}
