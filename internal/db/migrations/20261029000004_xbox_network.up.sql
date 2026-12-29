CREATE TABLE xbox_authorizations (
 user_id text PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
 id uuid NOT NULL UNIQUE, state text NOT NULL, device_cipher text,
 expires_at timestamptz NOT NULL, poll_at timestamptz NOT NULL, interval_seconds integer NOT NULL
);
CREATE INDEX xbox_authorizations_due ON xbox_authorizations(poll_at) WHERE state='pending';
CREATE TABLE xbox_accounts (
 id uuid PRIMARY KEY, user_id text NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 xuid text NOT NULL, UNIQUE(user_id,xuid), UNIQUE(user_id,id)
);
CREATE TABLE xbox_connections (
 user_id text PRIMARY KEY, account_id uuid NOT NULL, epoch uuid NOT NULL UNIQUE,
 retry_after timestamptz, generation bigint NOT NULL, refresh_cipher text, profile jsonb NOT NULL,
 next_sync timestamptz NOT NULL DEFAULT now(),
 FOREIGN KEY(user_id,account_id) REFERENCES xbox_accounts(user_id,id) ON DELETE CASCADE
);
CREATE TABLE xbox_titles (
 account_id uuid NOT NULL REFERENCES xbox_accounts(id) ON DELETE CASCADE, title_id text NOT NULL,
 external_game_id text NOT NULL UNIQUE REFERENCES external_games(id) ON DELETE CASCADE,
 activity boolean NOT NULL DEFAULT false, achievement_title boolean NOT NULL DEFAULT false,
 scid text, scid_conflict boolean NOT NULL DEFAULT false, platforms text[] NOT NULL DEFAULT '{}',
 seconds bigint CHECK(seconds>=0), playtime_at timestamptz, achievements_at timestamptz, minutes_status text, achievements jsonb, earned integer, possible integer,
 score bigint, max_score bigint, achievement_status text,
 PRIMARY KEY(account_id,title_id)
);
CREATE TABLE xbox_sync_runs (
 id uuid PRIMARY KEY, account_id uuid NOT NULL REFERENCES xbox_accounts(id) ON DELETE CASCADE,
 epoch uuid NOT NULL, status text NOT NULL DEFAULT 'running', started_at timestamptz NOT NULL DEFAULT now(),
 finished_at timestamptz, requests integer NOT NULL DEFAULT 0, titles_processed integer NOT NULL DEFAULT 0,
 issues jsonb NOT NULL DEFAULT '{}', succeeded integer NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX xbox_one_run ON xbox_sync_runs(epoch) WHERE status='running';
CREATE INDEX xbox_recent_run ON xbox_sync_runs(account_id,started_at DESC);
CREATE TABLE xbox_sync_work (
 run_id uuid NOT NULL REFERENCES xbox_sync_runs(id) ON DELETE CASCADE, kind text NOT NULL, title_id text NOT NULL DEFAULT '',
 cursor_value text NOT NULL DEFAULT '', cursors text[] NOT NULL DEFAULT '{}', seen_ids text[] NOT NULL DEFAULT '{}',
 expected integer, done boolean NOT NULL DEFAULT false, retries integer NOT NULL DEFAULT 0, due timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(run_id,kind,title_id)
);
CREATE INDEX xbox_work_due ON xbox_sync_work(due);
CREATE TABLE xbox_achievement_stage (
 run_id uuid NOT NULL REFERENCES xbox_sync_runs(id) ON DELETE CASCADE, title_id text NOT NULL,
 item_key text NOT NULL, item jsonb NOT NULL, PRIMARY KEY(run_id,title_id,item_key)
);
CREATE TABLE xbox_run_titles (
 run_id uuid NOT NULL REFERENCES xbox_sync_runs(id) ON DELETE CASCADE,
 title_id text NOT NULL, PRIMARY KEY(run_id,title_id)
);
CREATE INDEX xbox_scheduled_connections ON xbox_connections(next_sync) WHERE refresh_cipher IS NOT NULL;
CREATE INDEX xbox_title_scids ON xbox_titles(account_id,scid) WHERE scid IS NOT NULL;
