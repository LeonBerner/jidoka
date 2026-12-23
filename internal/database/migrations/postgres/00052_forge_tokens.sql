-- +goose Up

-- forge_read is the repositories that a token with the role forge can get forge tokens for, which
-- only read. It holds names such as owner/name with a space between them. It is empty for any
-- other role.
ALTER TABLE tokens ADD COLUMN forge_read TEXT NOT NULL DEFAULT '';
