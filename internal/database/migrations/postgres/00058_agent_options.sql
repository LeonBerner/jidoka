-- +goose Up

-- agent_options is the options of an agent that the job or the automation asks for, as JSON, or ''
-- when it asks for none. The old values are not converted (ADR 0002).
ALTER TABLE jobs ADD COLUMN agent_options TEXT NOT NULL DEFAULT '';
ALTER TABLE jobs DROP COLUMN harness;
ALTER TABLE jobs DROP COLUMN model;
ALTER TABLE jobs DROP COLUMN effort;
ALTER TABLE jobs DROP COLUMN advisor;
ALTER TABLE automations ADD COLUMN agent_options TEXT NOT NULL DEFAULT '';
ALTER TABLE automations DROP COLUMN harness;
ALTER TABLE automations DROP COLUMN model;
ALTER TABLE automations DROP COLUMN effort;
ALTER TABLE automations DROP COLUMN advisor;
