// Package audit records who changed what. Every state change and manual
// intervention writes one append-only audit_events row, usually in the
// transaction of the change.
package audit

import (
	"context"
	"encoding/json"
	"net/netip"

	"github.com/google/uuid"

	"github.com/lioilsources/ol1n_platform_kit/audit/internal/auditq"
	"github.com/lioilsources/ol1n_platform_kit/principal"
)

// Event describes one change. Actor and request data come from ctx.
type Event struct {
	OrgID    *uuid.UUID
	Entity   string
	EntityID *uuid.UUID
	Action   string
	Diff     map[string]any
	// ActorID overrides the principal (e.g. a job acting for a user).
	ActorID *uuid.UUID
}

// Row is one audit_events insert. Its fields match the sqlc params of an
// application that keeps its own InsertAuditEvent query, so the application
// can convert it directly.
type Row = auditq.InsertAuditEventParams

// DBTX is satisfied by pgx.Tx, *pgx.Conn and *pgxpool.Pool.
type DBTX = auditq.DBTX

// Build resolves an event into a row: the actor defaults to the principal in
// ctx, the impersonator, IP and request id come from ctx.
func Build(ctx context.Context, e Event) (Row, error) {
	diff := []byte("{}")
	if e.Diff != nil {
		var err error
		if diff, err = json.Marshal(e.Diff); err != nil {
			return Row{}, err
		}
	}
	actor := e.ActorID
	var imp *uuid.UUID
	if p, ok := principal.From(ctx); ok {
		if actor == nil {
			id := p.UserID
			actor = &id
		}
		imp = p.ImpersonatorID
	}
	meta := principal.MetaFrom(ctx)
	var ip *netip.Addr
	if a, err := netip.ParseAddr(meta.IP); err == nil {
		ip = &a
	}
	var rid *string
	if meta.RequestID != "" {
		r := meta.RequestID
		rid = &r
	}
	return Row{ActorID: actor, ImpersonatorID: imp, OrgID: e.OrgID, Entity: e.Entity, EntityID: e.EntityID,
		Action: e.Action, Diff: diff, Ip: ip, RequestID: rid}, nil
}

// Record inserts the event through db (usually the transaction of the change).
func Record(ctx context.Context, db DBTX, e Event) error {
	row, err := Build(ctx, e)
	if err != nil {
		return err
	}
	return auditq.New(db).InsertAuditEvent(ctx, row)
}

// Ptr is a helper for optional ids.
func Ptr(id uuid.UUID) *uuid.UUID { return &id }
