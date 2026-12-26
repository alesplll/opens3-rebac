package model

import "context"

type readRangeKey struct{}

type readRange struct {
	offset int64
	length int64
}

func WithReadRange(ctx context.Context, offset, length int64) context.Context {
	return context.WithValue(ctx, readRangeKey{}, readRange{offset: offset, length: length})
}

func ReadRangeFrom(ctx context.Context) (offset, length int64) {
	value, _ := ctx.Value(readRangeKey{}).(readRange)
	return value.offset, value.length
}
