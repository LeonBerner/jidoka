-- name: ListAutomations :many
SELECT name, repo, base_branch, pipeline, prompt, schedule, timezone, harness, model, runs_on, vars, created_by, created_at, updated_at, effort, advisor, budget, daily_budget
FROM automations ORDER BY name;

-- name: GetAutomation :one
SELECT name, repo, base_branch, pipeline, prompt, schedule, timezone, harness, model, runs_on, vars, created_by, created_at, updated_at, effort, advisor, budget, daily_budget
FROM automations WHERE name = sqlc.arg(name);

-- name: InsertAutomation :exec
INSERT INTO automations(repo, base_branch, pipeline, prompt, schedule, timezone, harness, model, effort, advisor, runs_on, vars, budget, daily_budget, created_by, updated_at, created_at, name)
VALUES(sqlc.arg(repo), sqlc.arg(base_branch), sqlc.arg(pipeline), sqlc.arg(prompt), sqlc.arg(schedule), sqlc.arg(timezone), sqlc.arg(harness), sqlc.arg(model), sqlc.arg(effort), sqlc.arg(advisor), sqlc.arg(runs_on), sqlc.arg(vars), sqlc.arg(budget), sqlc.arg(daily_budget), sqlc.arg(created_by), sqlc.arg(updated_at), sqlc.arg(updated_at), sqlc.arg(name));

-- name: UpdateAutomation :execrows
UPDATE automations SET repo = sqlc.arg(repo), base_branch = sqlc.arg(base_branch), pipeline = sqlc.arg(pipeline), prompt = sqlc.arg(prompt), schedule = sqlc.arg(schedule), timezone = sqlc.arg(timezone), harness = sqlc.arg(harness), model = sqlc.arg(model), effort = sqlc.arg(effort), advisor = sqlc.arg(advisor), runs_on = sqlc.arg(runs_on), vars = sqlc.arg(vars), budget = sqlc.arg(budget), daily_budget = sqlc.arg(daily_budget), created_by = sqlc.arg(created_by), updated_at = sqlc.arg(updated_at)
WHERE name = sqlc.arg(name);

-- name: DeleteAutomation :execrows
DELETE FROM automations WHERE name = sqlc.arg(name);

-- name: ListProjects :many
SELECT repo, added_by, added_at, max_running_jobs, home, auto_merge, daily_budget FROM projects ORDER BY LOWER(repo), repo;

-- name: InsertProject :exec
INSERT INTO projects(repo, added_by, added_at) VALUES(sqlc.arg(repo), sqlc.arg(added_by), sqlc.arg(added_at))
ON CONFLICT DO NOTHING;

-- name: DeleteProject :execrows
DELETE FROM projects WHERE LOWER(repo) = LOWER(sqlc.arg(repo));

-- name: LockProjects :exec
-- Takes every row's lock, so changes that are checked against the other
-- projects run one after another.
UPDATE projects SET home = home;

-- name: UpdateProject :exec
UPDATE projects SET max_running_jobs = sqlc.narg(max_running_jobs), home = sqlc.arg(home), auto_merge = sqlc.arg(auto_merge), daily_budget = sqlc.arg(daily_budget)
WHERE repo = sqlc.arg(repo);

-- name: TouchSnapshot :exec
-- Moves used_at on only while it is older than stale, so of the queues that
-- find it stale at once, one writes it and the others skip the row.
UPDATE factory_snapshots SET used_at = sqlc.arg(used_at) WHERE hash = sqlc.arg(hash) AND used_at < sqlc.arg(stale);

-- name: InsertSnapshot :exec
INSERT INTO factory_snapshots(hash, body, used_at) VALUES(sqlc.arg(hash), sqlc.arg(body), sqlc.arg(used_at))
ON CONFLICT(hash) DO NOTHING;

-- name: GetSnapshot :one
SELECT body FROM factory_snapshots WHERE hash = sqlc.arg(hash);

-- name: DeleteSnapshot :execrows
DELETE FROM factory_snapshots WHERE hash = sqlc.arg(hash);
