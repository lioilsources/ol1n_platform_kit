-- +goose Up
-- Push devices of a user (FCM/APNs token or web push endpoint). Idempotent:
-- TerraReality's own history created the table. Apps register devices with
-- their own queries; the kit lists and prunes them for delivery.
CREATE TABLE IF NOT EXISTS push_devices (
  id           uuid PRIMARY KEY DEFAULT uuid_v7(),
  user_id      uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  platform     text NOT NULL CHECK (platform IN ('fcm', 'apns', 'webpush')),
  token        text NOT NULL,              -- FCM/APNs token or web push endpoint URL
  keys         jsonb,                      -- web push p256dh/auth
  label        text NOT NULL DEFAULT '',
  created_at   timestamptz NOT NULL DEFAULT now(),
  last_seen_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (platform, token)
);
CREATE INDEX IF NOT EXISTS push_devices_user ON push_devices (user_id);

ALTER TABLE push_devices ENABLE ROW LEVEL SECURITY;
-- +goose StatementBegin
DO $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_policies WHERE tablename = 'push_devices' AND policyname = 'push_devices_self') THEN
    CREATE POLICY push_devices_self ON push_devices USING (user_id = app_current_user());
  END IF;
END
$$;
-- +goose StatementEnd

-- +goose Down
SELECT 1;
