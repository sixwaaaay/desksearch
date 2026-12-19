CREATE TABLE users (
 id text PRIMARY KEY,
 email text UNIQUE NOT NULL,
 password_hash text NOT NULL,
 role text NOT NULL DEFAULT 'user' CHECK (role IN ('user','admin')),
 active boolean NOT NULL DEFAULT true,
 daily_quota integer NOT NULL DEFAULT 1000 CHECK (daily_quota BETWEEN 0 AND 10000000),
 rpm integer NOT NULL DEFAULT 60 CHECK (rpm BETWEEN 1 AND 10000),
 used_day date NOT NULL DEFAULT (CURRENT_TIMESTAMP AT TIME ZONE 'UTC')::date,
 used_today integer NOT NULL DEFAULT 0,
 created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE sessions (
 token_hash text PRIMARY KEY,
 user_id text NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 expires_at timestamptz NOT NULL
);
CREATE INDEX sessions_expiry ON sessions(expires_at);
CREATE TABLE api_keys (
 id text PRIMARY KEY,
 user_id text NOT NULL REFERENCES users(id),
 name text NOT NULL,
 prefix text NOT NULL,
 token_hash text UNIQUE NOT NULL,
 scopes text[] NOT NULL,
 rpm integer NOT NULL CHECK (rpm BETWEEN 1 AND 10000),
 expires_at timestamptz,
 revoked_at timestamptz,
 last_used_at timestamptz,
 created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX keys_user ON api_keys(user_id, created_at DESC);
CREATE TABLE rate_windows (
 bucket text PRIMARY KEY,
 window_start timestamptz NOT NULL,
 count integer NOT NULL
);
CREATE TABLE request_logs (
 id text PRIMARY KEY,
 user_id text NOT NULL REFERENCES users(id),
 key_id text REFERENCES api_keys(id),
 protocol text NOT NULL,
 operation text NOT NULL,
 status integer NOT NULL DEFAULT 0,
 result_count integer NOT NULL DEFAULT 0,
 duration_ms bigint NOT NULL DEFAULT 0,
 upstream_credits numeric(16,6) NOT NULL DEFAULT 0,
 error_code text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX logs_user_time ON request_logs(user_id,created_at DESC);
CREATE INDEX logs_time ON request_logs(created_at DESC);
CREATE TABLE audit_logs (
 id text PRIMARY KEY,
 actor_id text NOT NULL REFERENCES users(id),
 action text NOT NULL,
 target_id text NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now()
);
