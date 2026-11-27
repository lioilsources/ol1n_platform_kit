-- name: InsertAuditEvent :exec
INSERT INTO audit_events (actor_id, impersonator_id, org_id, entity, entity_id, action, diff, ip, request_id)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9);
