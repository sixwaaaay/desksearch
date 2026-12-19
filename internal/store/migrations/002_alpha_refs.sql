-- Short-lived URL references, scoped to a user. No page content or queries are stored.
CREATE TABLE alpha_refs (
 id text PRIMARY KEY,
 user_id text NOT NULL REFERENCES users(id),
 url text NOT NULL,
 expires_at timestamptz NOT NULL DEFAULT now()+interval '1 hour'
);
CREATE INDEX alpha_refs_expiry ON alpha_refs(expires_at);
