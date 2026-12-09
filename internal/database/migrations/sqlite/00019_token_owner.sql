-- +goose Up
-- The user a token belongs to: the person who was shown its secret, or the owner of the token
-- they used to make it. Disabling that user revokes it. NULL is a token made on the host, such
-- as with jidoka token create.
ALTER TABLE tokens ADD COLUMN created_by TEXT;
