-- +goose Up
-- The whole schema. A change to it is a new migration in both engines' folders (ADR 0004).

-- A job's trace_id is 32 hex digits the jobs store makes when it creates a job while tracing is
-- on (ADR 0011), and empty when tracing is off, so the job is never traced.
-- An eval job keeps, for every one of its runs, the factory_snapshot it replays with and the
-- base_sha it starts from, replay_of names the job it replays, and trial is which of an eval's
-- replays of that job it is, from 1. All four are empty or 0 for any other job, which runs with
-- the factory that is current when a run is queued, from its base branch's tip.
-- runner_lost_retries and run_failed_retries count how many times a job ran again after a lost
-- runner and after a failed run since a person, or PR Steward, last set it to work. PR Steward's
-- own count stays in steward_retries. retry_at is when the next run of a job that waits to
-- retry may start, and NULL starts it at once.
-- merge_gate_head is the pull request head the job's next run, the merge gate run, checks out
-- and judges, and is empty when the next run is any other.
-- holds_place is 1 from when a runner claims the job's run until the job stops working or
-- waiting at a gate, and 0 otherwise.
-- replied is 1 from when a person replies to the job until a run that reads the reply starts,
-- or the job's turn ends, and 0 otherwise.
-- merged_by is who merged the job's pull request: jidoka for Jidoka's own merge, person for a
-- person merging from the web app, and empty for any other merge, such as one on the forge.
-- merged_by_user is the ID of the team member who merged it when merged_by is person: the one
-- signed in, or the owner of the token used. It is empty for a token that acts for no one.
CREATE TABLE jobs (
  id TEXT PRIMARY KEY,
  seq BIGINT NOT NULL DEFAULT 0,
  source TEXT NOT NULL,
  origin TEXT NOT NULL DEFAULT '',
  source_url TEXT NOT NULL DEFAULT '',
  repo TEXT NOT NULL,
  base_branch TEXT NOT NULL DEFAULT '',
  issue_number INTEGER,
  title TEXT NOT NULL,
  state TEXT NOT NULL,
  agent TEXT NOT NULL,
  harness TEXT NOT NULL DEFAULT '',
  model TEXT NOT NULL DEFAULT '',
  runs_on TEXT NOT NULL DEFAULT '',
  vars TEXT NOT NULL DEFAULT '',
  pr_number INTEGER,
  previous_pr_number INTEGER NOT NULL DEFAULT 0,
  created_by TEXT NOT NULL,
  human_commits INTEGER,
  merged_at TEXT,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  pr_state TEXT,
  pr_state_at TEXT,
  shipping TEXT,
  pr_opened_at TEXT,
  first_review_at TEXT,
  human_reviews INTEGER,
  merge_gate_decision TEXT NOT NULL DEFAULT '',
  merge_gate_risk TEXT NOT NULL DEFAULT '',
  merge_gate_reason TEXT NOT NULL DEFAULT '',
  steward_retries INTEGER NOT NULL DEFAULT 0,
  resume_from_step TEXT NOT NULL DEFAULT '',
  resume_checkpoint_run TEXT NOT NULL DEFAULT '',
  gate_step TEXT NOT NULL DEFAULT '',
  gate_message TEXT NOT NULL DEFAULT '',
  gate_details TEXT NOT NULL DEFAULT '',
  gate_waiting_since TEXT,
  gate_timeout_at TEXT,
  gate_decided_by TEXT NOT NULL DEFAULT '',
  gate_decided_at TEXT,
  gate_decision TEXT NOT NULL DEFAULT '',
  gate_reason TEXT NOT NULL DEFAULT '',
  remaining_timeout_ms BIGINT,
  parent_job_id TEXT NOT NULL DEFAULT '',
  merge_sha TEXT NOT NULL DEFAULT '',
  trace_id TEXT NOT NULL DEFAULT '',
  factory_snapshot TEXT NOT NULL DEFAULT '',
  base_sha TEXT NOT NULL DEFAULT '',
  replay_of TEXT NOT NULL DEFAULT '',
  runner_lost_retries INTEGER NOT NULL DEFAULT 0,
  run_failed_retries INTEGER NOT NULL DEFAULT 0,
  retry_at TEXT,
  merge_gate_head TEXT NOT NULL DEFAULT '',
  holds_place INTEGER NOT NULL DEFAULT 0,
  replied INTEGER NOT NULL DEFAULT 0,
  merged_by TEXT NOT NULL DEFAULT '',
  merged_by_user TEXT NOT NULL DEFAULT '',
  trial INTEGER NOT NULL DEFAULT 0);
CREATE UNIQUE INDEX one_active_job_per_issue ON jobs(repo, issue_number)
  WHERE issue_number IS NOT NULL AND state IN ('working','waiting','pr_ready');
CREATE UNIQUE INDEX one_active_job_per_schedule ON jobs(source)
  WHERE source LIKE 'schedule:%' AND state IN ('working','waiting');
CREATE INDEX jobs_created_at ON jobs(created_at DESC, id DESC);
CREATE INDEX jobs_updated_at ON jobs(updated_at DESC, id DESC);
CREATE INDEX idx_jobs_seq ON jobs(seq DESC);
CREATE INDEX idx_jobs_source_seq ON jobs(source, seq DESC);
CREATE INDEX idx_jobs_parent ON jobs(parent_job_id) WHERE parent_job_id <> '';
CREATE INDEX jobs_factory_snapshot ON jobs(factory_snapshot) WHERE factory_snapshot <> '';
-- A claim counts the places of one project, so the jobs that hold one are indexed by it.
CREATE INDEX idx_jobs_places ON jobs(LOWER(repo)) WHERE holds_place = 1;
-- SQLite has no identity column besides the rowid, so a trigger numbers seq
-- the way Postgres's identity does. SQLite has one writer, so MAX+1 is safe.
-- +goose StatementBegin
CREATE TRIGGER number_jobs_seq AFTER INSERT ON jobs BEGIN
  UPDATE jobs SET seq = (SELECT MAX(seq) FROM jobs) + 1 WHERE rowid = NEW.rowid;
END;
-- +goose StatementEnd

CREATE TABLE job_entries (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  job_id TEXT NOT NULL,
  kind TEXT NOT NULL,
  author TEXT NOT NULL,
  body TEXT NOT NULL,
  source_key TEXT UNIQUE,
  created_at TEXT NOT NULL,
  consumed_by_run TEXT);
CREATE INDEX job_entries_job ON job_entries(job_id, id);

-- base_sha is the commit the run's job started from, and files_changed, additions and
-- deletions are what the run's branch held beyond it when the run ended, as the runner
-- measured it. NULL counts mean the runner measured nothing, such as for a run with no git
-- repository.
-- output_compacted is whether retention has compacted the finished run's output, so that each
-- step's output is one event of at most 16 KiB. A run is compacted once.
-- head_sha is the pull request head a merge gate run checks out, and empty for every other run.
-- queue_timeout_at is when the run fails its job if no runner has claimed it by then, and NULL
-- for a run that may wait for a runner without limit. A run is queued with it once and it never
-- changes, so a restart of the control plane neither resets nor loses it.
-- route is the route.json the run's agent left, as the runner reported it when the run ended:
-- JSON of runnerv1.Route, or NULL when the run left none.
-- holdout is the holdout.json jidoka holdout left, as the runner reported it when the run ended:
-- JSON of runnerv1.Holdout. Only an eval job's merge gate run keeps one; any other run has NULL.
CREATE TABLE runs (
  id TEXT PRIMARY KEY,
  seq BIGINT NOT NULL DEFAULT 0,
  job_id TEXT NOT NULL,
  kind TEXT NOT NULL,
  reviewer TEXT NOT NULL DEFAULT '',
  harness TEXT NOT NULL,
  runner TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL,
  lease_expires_at TEXT,
  tokens BIGINT,
  cost DOUBLE PRECISION,
  report TEXT,
  failed_step TEXT NOT NULL DEFAULT '',
  resume_from_step TEXT NOT NULL DEFAULT '',
  checkpoint_run_id TEXT NOT NULL DEFAULT '',
  factory_snapshot TEXT NOT NULL DEFAULT '',
  queued_at TEXT,
  started_at TEXT,
  ended_at TEXT,
  cancel_requested_at TEXT,
  base_sha TEXT NOT NULL DEFAULT '',
  files_changed BIGINT,
  additions BIGINT,
  deletions BIGINT,
  output_compacted INTEGER NOT NULL DEFAULT 0,
  head_sha TEXT NOT NULL DEFAULT '',
  queue_timeout_at TEXT,
  route TEXT,
  holdout TEXT);
CREATE UNIQUE INDEX one_active_agent_run ON runs(job_id) WHERE kind='agent' AND status IN ('queued','running');
CREATE INDEX runs_status ON runs(status);
CREATE INDEX runs_job_status ON runs(job_id, status);
CREATE INDEX idx_runs_seq ON runs(seq DESC);
CREATE INDEX idx_runs_queued_seq ON runs(status, kind, seq, id);
-- The runs still to compact, so the retention job finds them without reading any run's events.
CREATE INDEX runs_output_to_compact ON runs(ended_at) WHERE output_compacted = 0;
-- +goose StatementBegin
CREATE TRIGGER number_runs_seq AFTER INSERT ON runs BEGIN
  UPDATE runs SET seq = (SELECT MAX(seq) FROM runs) + 1 WHERE rowid = NEW.rowid;
END;
-- +goose StatementEnd

CREATE TABLE run_activity_events (
  run TEXT NOT NULL,
  sequence BIGINT NOT NULL,
  body TEXT NOT NULL,
  PRIMARY KEY(run, sequence));

CREATE TABLE run_progress (
  run TEXT PRIMARY KEY,
  step TEXT NOT NULL DEFAULT '',
  step_started_at TEXT,
  action TEXT NOT NULL DEFAULT '',
  partial TEXT NOT NULL DEFAULT '');

-- started_at is when the step started, as the runner reported it, and NULL for a step that
-- never ran. The job's trace (ADR 0011) places the step's span on its timeline with it.
CREATE TABLE run_stages (
  run TEXT NOT NULL,
  position INTEGER NOT NULL,
  name TEXT NOT NULL,
  kind TEXT NOT NULL,
  state TEXT NOT NULL,
  outcome TEXT NOT NULL DEFAULT '',
  tokens BIGINT,
  cost DOUBLE PRECISION,
  cost_unknown INTEGER NOT NULL DEFAULT 0,
  duration_millis BIGINT NOT NULL DEFAULT 0,
  error TEXT NOT NULL DEFAULT '',
  agents TEXT NOT NULL DEFAULT '',
  started_at TEXT,
  PRIMARY KEY(run, position));

CREATE TABLE run_patches (
  run TEXT PRIMARY KEY,
  body BLOB NOT NULL);

CREATE TABLE run_checkpoints (
  run TEXT PRIMARY KEY,
  failed_step TEXT NOT NULL DEFAULT '',
  head_sha TEXT NOT NULL DEFAULT '',
  base_ref TEXT NOT NULL DEFAULT '',
  base_sha TEXT NOT NULL DEFAULT '',
  patch BLOB,
  worktree BLOB,
  control_files TEXT NOT NULL DEFAULT '');

CREATE TABLE factory_snapshots (
  hash TEXT PRIMARY KEY,
  body BLOB NOT NULL,
  used_at TEXT NOT NULL);

CREATE TABLE human_touches (
  job_id TEXT NOT NULL,
  kind TEXT NOT NULL,
  author TEXT NOT NULL,
  at TEXT NOT NULL);
CREATE INDEX human_touches_job ON human_touches(job_id, at);

CREATE TABLE automations (
  name TEXT PRIMARY KEY,
  repo TEXT NOT NULL,
  base_branch TEXT NOT NULL DEFAULT '',
  pipeline TEXT NOT NULL,
  prompt TEXT NOT NULL,
  schedule TEXT NOT NULL DEFAULT '',
  timezone TEXT NOT NULL DEFAULT '',
  harness TEXT NOT NULL DEFAULT '',
  model TEXT NOT NULL DEFAULT '',
  runs_on TEXT NOT NULL DEFAULT '',
  vars TEXT NOT NULL DEFAULT '',
  created_by TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL);

-- max_running_jobs is how many of the project's jobs may hold a place at once, and NULL lets
-- any number. It is set for a project added in the web app; config.yaml sets it for the
-- projects it lists.
CREATE TABLE projects (
  repo TEXT PRIMARY KEY,
  added_by TEXT NOT NULL,
  added_at TEXT NOT NULL,
  max_running_jobs INTEGER);
CREATE UNIQUE INDEX idx_projects_repo_lower ON projects(LOWER(repo));

-- isolation is how strongly the runner said it keeps a run from its host, by the level's name.
-- allowed_labels and allowed_isolation are the most it may claim: the labels and isolation of
-- its first hello. A later hello may name fewer labels or weaker isolation, never more, until
-- an admin removes the runner.
CREATE TABLE runners (
  name TEXT PRIMARY KEY,
  kind TEXT NOT NULL DEFAULT '',
  harnesses TEXT NOT NULL DEFAULT '',
  labels TEXT NOT NULL DEFAULT '',
  slots INTEGER NOT NULL DEFAULT 1,
  last_contact TEXT NOT NULL,
  probed INTEGER NOT NULL DEFAULT 0,
  isolation TEXT NOT NULL DEFAULT 'none',
  allowed_labels TEXT NOT NULL DEFAULT '',
  allowed_isolation TEXT NOT NULL DEFAULT 'none');

CREATE TABLE source_cursors (
  source TEXT NOT NULL,
  repo TEXT NOT NULL,
  cursor TEXT NOT NULL,
  PRIMARY KEY(source, repo));

CREATE TABLE leader_leases (
  name TEXT PRIMARY KEY,
  holder_id TEXT NOT NULL,
  lease_expires_at TEXT NOT NULL);

-- expires_at is when the token stops working. A token a command makes for itself, such as
-- jidoka reload, ends on its own even if the command never deletes it. NULL means the token
-- lasts until revoked.
-- created_by is the user the token belongs to: the person who was shown its secret, or the
-- owner of the token they used to make it. Disabling that user revokes it. NULL is a token made
-- on the host, such as with jidoka token create.
CREATE TABLE tokens (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  token_hash TEXT NOT NULL UNIQUE,
  role TEXT NOT NULL DEFAULT '',
  prefix TEXT NOT NULL DEFAULT '',
  scope TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  last_used_at TEXT,
  revoked_at TEXT,
  expires_at TEXT,
  created_by TEXT);
CREATE UNIQUE INDEX one_active_token_per_name ON tokens(name) WHERE revoked_at IS NULL;

CREATE TABLE auth_state (
  id INTEGER PRIMARY KEY CHECK (id = 1),
  bootstrapped_at TEXT);
INSERT INTO auth_state (id) VALUES (1);

CREATE TABLE users (
  id TEXT PRIMARY KEY,
  role TEXT NOT NULL CHECK (role IN ('admin', 'member', 'viewer')),
  email TEXT NOT NULL DEFAULT '',
  name TEXT NOT NULL DEFAULT '',
  avatar_url TEXT NOT NULL DEFAULT '',
  invited_by TEXT NOT NULL DEFAULT '',
  disabled_at TEXT,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL);

-- An invite for a GitHub account names the account by its numeric github_id, which never
-- changes. The github_login is kept to show who the invite is for.
CREATE TABLE invites (
  id TEXT PRIMARY KEY,
  role TEXT NOT NULL CHECK (role IN ('admin', 'member', 'viewer')),
  github_login TEXT NOT NULL DEFAULT '',
  email TEXT NOT NULL DEFAULT '',
  token_hash TEXT NOT NULL UNIQUE,
  created_by TEXT NOT NULL,
  expires_at TEXT NOT NULL,
  accepted_by TEXT REFERENCES users(id),
  accepted_at TEXT,
  revoked_at TEXT,
  created_at TEXT NOT NULL,
  github_id TEXT NOT NULL DEFAULT '',
  CHECK (github_login != '' OR email != ''));
CREATE INDEX idx_invites_email ON invites(email) WHERE accepted_at IS NULL AND revoked_at IS NULL;
CREATE INDEX idx_invites_github_id ON invites(github_id) WHERE accepted_at IS NULL AND revoked_at IS NULL;

CREATE TABLE sessions (
  id TEXT PRIMARY KEY,
  token_hash TEXT NOT NULL UNIQUE,
  auth_method TEXT NOT NULL CHECK (auth_method IN ('github', 'token')),
  user_id TEXT REFERENCES users(id),
  token_id TEXT REFERENCES tokens(id),
  user_agent TEXT NOT NULL DEFAULT '',
  ip_address TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  last_seen_at TEXT NOT NULL,
  idle_expires_at TEXT NOT NULL,
  expires_at TEXT NOT NULL,
  revoked_at TEXT,
  CHECK (
    (auth_method = 'github' AND user_id IS NOT NULL AND token_id IS NULL) OR
    (auth_method = 'token' AND token_id IS NOT NULL AND user_id IS NULL)
  ));
CREATE INDEX idx_sessions_user ON sessions(user_id, revoked_at);
CREATE INDEX idx_sessions_token ON sessions(token_id, revoked_at);

CREATE TABLE oauth_transactions (
  id_hash TEXT PRIMARY KEY,
  provider TEXT NOT NULL CHECK (provider IN ('github')),
  state TEXT NOT NULL,
  pkce_verifier TEXT NOT NULL,
  return_to TEXT NOT NULL DEFAULT '/',
  invite_id TEXT REFERENCES invites(id),
  expires_at TEXT NOT NULL,
  created_at TEXT NOT NULL);

-- The job event log: one row for every change to a job, written in the same
-- transaction as the change. seq counts a job's events 1, 2, 3 with no gap, and a
-- row is never updated. body is JSON text, which both engines store alike.
-- job is the job the event left: the job's row and its human touches as JSON text. The last
-- snapshot of a job's log is what the board, the job page and the stats read, so those tables
-- can be rebuilt from the log.
CREATE TABLE job_events (
  job_id TEXT NOT NULL,
  seq BIGINT NOT NULL,
  type TEXT NOT NULL,
  version INTEGER NOT NULL,
  body TEXT NOT NULL,
  actor TEXT NOT NULL,
  at TEXT NOT NULL,
  job TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (job_id, seq));
-- The job events that still hold a snapshot. Retention empties the snapshot of every event but
-- the newest of its job once it is old, and finds them through this index without reading the
-- whole log.
CREATE INDEX job_events_with_snapshot ON job_events(at) WHERE job <> '';

-- The outbox: one row for every message Jidoka sends outside itself, written in the
-- transaction of the event that causes it. One worker delivers the rows. key is the
-- same on every write of the same effect, so a retried transaction adds no second row.
-- payload is JSON text whose shape belongs to the kind. A row ends when delivered_at
-- is set, and a row that was dropped keeps the last_error that dropped it.
CREATE TABLE outbox (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  job_id TEXT NOT NULL,
  kind TEXT NOT NULL,
  key TEXT NOT NULL UNIQUE,
  payload TEXT NOT NULL,
  created_at TEXT NOT NULL,
  next_attempt_at TEXT NOT NULL,
  attempts INTEGER NOT NULL DEFAULT 0,
  last_error TEXT NOT NULL DEFAULT '',
  delivered_at TEXT);
CREATE INDEX idx_outbox_due ON outbox(kind, next_attempt_at) WHERE delivered_at IS NULL;
CREATE INDEX idx_outbox_job ON outbox(job_id, id);

-- The limit on each client's attempts to sign in, which every process of the control plane
-- shares, so that it holds however many processes serve sign-in. It is a token bucket kept as
-- one time: paid_off_at, in Unix milliseconds, is when the client will have earned back every
-- attempt it made. allowed is whether its last attempt was within the limit. Identity deletes
-- a row once it is paid off, which is the same as no row.
CREATE TABLE sign_in_limits (
  client TEXT PRIMARY KEY,
  paid_off_at BIGINT NOT NULL,
  allowed BIGINT NOT NULL);

-- The name a tracker last saw on each of its labels, and since when. Forgejo's timeline shows a
-- label by its current name, so a label renamed after someone put it on must not count as
-- theirs under the new name. named_at is empty when the label has had its name since the
-- tracker first saw it.
CREATE TABLE tracker_label_names (
  scope TEXT NOT NULL,
  label_id TEXT NOT NULL,
  name TEXT NOT NULL,
  named_at TEXT NOT NULL DEFAULT '',
  PRIMARY KEY(scope, label_id));

-- Lessons: what people kept correcting on merged jobs, kept between lessons passes. A
-- lesson's scope is the one repository its evidence comes from, or '' when it is shared.
-- proposed_in is the lessons job whose pull request carries it, or last carried it.
CREATE TABLE lessons (
  id TEXT PRIMARY KEY,
  statement TEXT NOT NULL,
  change TEXT NOT NULL,
  state TEXT NOT NULL,
  scope TEXT NOT NULL DEFAULT '',
  proposed_in TEXT NOT NULL DEFAULT '',
  proposed_jobs INTEGER NOT NULL DEFAULT 0,
  last_evidence_at TEXT NOT NULL,
  updated_at TEXT NOT NULL);
CREATE INDEX idx_lessons_state ON lessons(state);

-- One correction, or one struggle, on one merged job. id is the same each time the same
-- correction is read, so a job read twice adds nothing. lesson_id is '' until a pass puts
-- the evidence in a lesson.
CREATE TABLE lesson_evidence (
  id TEXT PRIMARY KEY,
  lesson_id TEXT NOT NULL DEFAULT '',
  job_id TEXT NOT NULL,
  repo TEXT NOT NULL,
  kind TEXT NOT NULL,
  author TEXT NOT NULL DEFAULT '',
  url TEXT NOT NULL DEFAULT '',
  pr_url TEXT NOT NULL DEFAULT '',
  quote TEXT NOT NULL,
  at TEXT NOT NULL);
CREATE INDEX idx_lesson_evidence_lesson ON lesson_evidence(lesson_id, at);

-- The merged jobs a lessons pass has read, each by the time it merged, so a job that is
-- run again and merges again is read again.
CREATE TABLE lesson_reads (
  job_id TEXT NOT NULL,
  merged_at TEXT NOT NULL,
  read_at TEXT NOT NULL,
  PRIMARY KEY (job_id, merged_at));

-- A person's account on a forge: github.com's from signing in, another's linked by an
-- admin. One account per forge per person, and one person per account. account_id is
-- the forge's numeric ID, which never changes; login is the name it had when last seen.
CREATE TABLE forge_accounts (
  user_id TEXT NOT NULL REFERENCES users(id),
  host TEXT NOT NULL,
  account_id TEXT NOT NULL CHECK (account_id != ''),
  login TEXT NOT NULL,
  PRIMARY KEY (user_id, host),
  UNIQUE (host, account_id));
