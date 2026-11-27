-- +goose Up
-- Audit log: who changed what. Idempotent, so an application whose own
-- history already created the table (TerraReality) applies it as a no-op.
-- Requires the application contract (docs/ADR/0001): users, organizations,
-- uuid_v7(), app_current_user(), app_user_org_ids().
CREATE TABLE IF NOT EXISTS audit_events (
  id              uuid PRIMARY KEY DEFAULT uuid_v7(),
  occurred_at     timestamptz NOT NULL DEFAULT now(),
  actor_id        uuid REFERENCES users(id) ON DELETE SET NULL,
  impersonator_id uuid REFERENCES users(id) ON DELETE SET NULL,
  org_id          uuid REFERENCES organizations(id) ON DELETE SET NULL,
  entity          text NOT NULL,
  entity_id       uuid,
  action          text NOT NULL,
  diff            jsonb NOT NULL DEFAULT '{}'::jsonb,
  ip              inet,
  request_id      text
);
CREATE INDEX IF NOT EXISTS audit_events_org ON audit_events (org_id, occurred_at DESC);
CREATE INDEX IF NOT EXISTS audit_events_actor ON audit_events (actor_id, occurred_at DESC);
CREATE INDEX IF NOT EXISTS audit_events_entity ON audit_events (entity, entity_id);

ALTER TABLE audit_events ENABLE ROW LEVEL SECURITY;
-- +goose StatementBegin
DO $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_policies WHERE tablename = 'audit_events' AND policyname = 'audit_events_member') THEN
    CREATE POLICY audit_events_member ON audit_events
      USING (org_id IN (SELECT app_user_org_ids()) OR actor_id = app_current_user());
  END IF;
END
$$;
-- +goose StatementEnd

-- +goose Down
-- Intentionally empty: the table may predate the kit (TerraReality).
SELECT 1;
