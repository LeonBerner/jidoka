-- +goose Up
-- When a token stops working. A token a command makes for itself, such as jidoka reload, ends
-- on its own even if the command never deletes it. NULL means the token lasts until revoked.
ALTER TABLE tokens ADD COLUMN expires_at TEXT;
