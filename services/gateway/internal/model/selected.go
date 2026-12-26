package model

import "context"

// SelectedObject carries the metadata already checked by a conditional/range GET.
// Scope it to the exact key and version so a nested lookup cannot reuse another blob.
type selectedObject struct {
	bucket, key, version string
	meta                 ObjectMeta
}
type selectedKey struct{}

func WithSelectedObject(ctx context.Context, bucket, key, version string, m ObjectMeta) context.Context {
	return context.WithValue(ctx, selectedKey{}, selectedObject{bucket, key, version, m})
}
func SelectedObject(ctx context.Context, bucket, key, version string) (ObjectMeta, bool) {
	s, ok := ctx.Value(selectedKey{}).(selectedObject)
	return s.meta, ok && s.bucket == bucket && s.key == key && s.version == version
}
