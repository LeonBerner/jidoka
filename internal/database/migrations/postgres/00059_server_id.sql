-- +goose Up

CREATE TABLE server_identity (
  id INTEGER PRIMARY KEY CHECK (id = 1),
  server_id TEXT NOT NULL CHECK (server_id <> ''));
INSERT INTO server_identity (id, server_id) VALUES (1, replace(gen_random_uuid()::text, '-', ''));
