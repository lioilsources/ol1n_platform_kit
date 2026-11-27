package audit

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/lioilsources/ol1n_platform_kit/principal"
)

func TestBuildUsesPrincipalAndMeta(t *testing.T) {
	user, imp := uuid.New(), uuid.New()
	ctx := principal.With(context.Background(), principal.Principal{UserID: user, ImpersonatorID: &imp})
	ctx = principal.WithMeta(ctx, principal.Meta{IP: "192.0.2.7", RequestID: "req-1"})
	row, err := Build(ctx, Event{Entity: "shift", Action: "shift.accept", Diff: map[string]any{"a": 1}})
	if err != nil {
		t.Fatal(err)
	}
	if row.ActorID == nil || *row.ActorID != user {
		t.Errorf("actor = %v, want %v", row.ActorID, user)
	}
	if row.ImpersonatorID == nil || *row.ImpersonatorID != imp {
		t.Errorf("impersonator = %v", row.ImpersonatorID)
	}
	if row.Ip == nil || row.Ip.String() != "192.0.2.7" {
		t.Errorf("ip = %v", row.Ip)
	}
	if row.RequestID == nil || *row.RequestID != "req-1" {
		t.Errorf("request id = %v", row.RequestID)
	}
	if string(row.Diff) != `{"a":1}` {
		t.Errorf("diff = %s", row.Diff)
	}
}

func TestBuildExplicitActorAndEmptyContext(t *testing.T) {
	job := uuid.New()
	row, err := Build(context.Background(), Event{Entity: "x", Action: "x.y", ActorID: &job})
	if err != nil {
		t.Fatal(err)
	}
	if *row.ActorID != job || row.ImpersonatorID != nil || row.Ip != nil || row.RequestID != nil {
		t.Errorf("unexpected row %+v", row)
	}
	if string(row.Diff) != "{}" {
		t.Errorf("diff = %s, want {}", row.Diff)
	}
}
