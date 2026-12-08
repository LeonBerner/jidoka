-- +goose Up
-- The limit on each client's attempts to sign in, which every process of the control plane
-- shares, so that it holds however many processes serve sign-in. It is a token bucket kept as
-- one time: paid_off_at, in Unix milliseconds, is when the client will have earned back every
-- attempt it made. allowed is whether its last attempt was within the limit. Identity deletes
-- a row once it is paid off, which is the same as no row.
CREATE TABLE sign_in_limits (
  client TEXT PRIMARY KEY,
  paid_off_at BIGINT NOT NULL,
  allowed BIGINT NOT NULL);
