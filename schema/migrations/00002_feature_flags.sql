-- +goose Up
-- Feature flags; keys without a row fall back to process defaults.
-- System context only (no RLS), like in TerraReality.
CREATE TABLE IF NOT EXISTS feature_flags (
  key         text PRIMARY KEY CHECK (key ~ '^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)*$'),
  enabled     boolean NOT NULL,
  description text NOT NULL DEFAULT '',
  updated_by  uuid REFERENCES users(id) ON DELETE SET NULL,
  updated_at  timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
SELECT 1;
