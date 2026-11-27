// Package principal carries the caller of a request and request facts in a
// context. The application's auth middleware stores them; kit packages such
// as audit read them.
package principal

import (
	"context"

	"github.com/google/uuid"
)

// Principal is the authenticated caller.
type Principal struct {
	UserID         uuid.UUID
	SessionID      uuid.UUID
	ImpersonatorID *uuid.UUID // a staff member acting as UserID
}

// Meta carries request facts recorded in audit events.
type Meta struct {
	IP        string
	UserAgent string
	RequestID string
}

type principalKey struct{}
type metaKey struct{}

// With stores p in ctx.
func With(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, p)
}

// From returns the principal; ok is false for anonymous contexts.
func From(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(principalKey{}).(Principal)
	return p, ok
}

// WithMeta stores request facts in ctx.
func WithMeta(ctx context.Context, m Meta) context.Context {
	return context.WithValue(ctx, metaKey{}, m)
}

// MetaFrom returns request facts (zero value outside requests).
func MetaFrom(ctx context.Context) Meta {
	m, _ := ctx.Value(metaKey{}).(Meta)
	return m
}
