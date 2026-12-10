package domain

import "context"

type userKey struct{}

// WithUser returns a context that carries the owner of the data.
// Auth/Gateway authenticate the user; Ledger only partitions data by this id.
func WithUser(ctx context.Context, id int64) context.Context {
	return context.WithValue(ctx, userKey{}, id)
}

// UserFromContext returns the owner id; 0 is the shared "no user" partition
// (legacy rows and internal tools).
func UserFromContext(ctx context.Context) int64 {
	id, _ := ctx.Value(userKey{}).(int64)
	return id
}
