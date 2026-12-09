-- +goose Up
-- The name a tracker last saw on each of its labels, and since when. Forgejo's timeline shows a
-- label by its current name, so a label renamed after someone put it on must not count as
-- theirs under the new name. named_at is empty when the label has had its name since the
-- tracker first saw it.
CREATE TABLE tracker_label_names (
  scope TEXT NOT NULL,
  label_id TEXT NOT NULL,
  name TEXT NOT NULL,
  named_at TEXT NOT NULL DEFAULT '',
  PRIMARY KEY(scope, label_id));
