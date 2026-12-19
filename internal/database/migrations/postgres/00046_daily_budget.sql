-- +goose Up

-- budget is what each job of a saved automation may spend, in place of its pipeline's budget, and
-- daily_budget what all of its runs may spend in a UTC day. daily_budget on projects is the same
-- cap for a project added in the web app. Each is JSON such as {"tokens":5000000,"usd":50}, and
-- empty for none.
ALTER TABLE automations ADD COLUMN budget TEXT NOT NULL DEFAULT '';
ALTER TABLE automations ADD COLUMN daily_budget TEXT NOT NULL DEFAULT '';
ALTER TABLE projects ADD COLUMN daily_budget TEXT NOT NULL DEFAULT '';
