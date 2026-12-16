-- +goose Up

-- partial is the step's output after its last newline. A chunk of output ends anywhere and can
-- hold any bytes, and PostgreSQL's TEXT takes neither a NUL nor part of a character. The tails
-- stored so far are dropped, which costs a run in progress at most one action.
ALTER TABLE run_progress DROP COLUMN partial;
ALTER TABLE run_progress ADD COLUMN partial BLOB NOT NULL DEFAULT X'';
