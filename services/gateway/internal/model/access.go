package model

import "context"

// WriteScope is the catalog snapshot authorized before consuming the request body.
type WriteScope struct{ BucketID, OwnerID, ObjectID, OperationID, BlobID string }
type scopeKey struct{}

func WithWriteScope(ctx context.Context, s WriteScope) context.Context {
	return context.WithValue(ctx, scopeKey{}, s)
}
func Scope(ctx context.Context) WriteScope {
	s, _ := ctx.Value(scopeKey{}).(WriteScope)
	return s
}
