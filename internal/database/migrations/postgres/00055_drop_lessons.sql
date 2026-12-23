-- +goose Up

-- An ordinary pipeline now learns from review comments, so the built-in lessons pass and its
-- tables are gone.
DROP TABLE lesson_reads;
DROP TABLE lesson_evidence;
DROP TABLE lessons;
