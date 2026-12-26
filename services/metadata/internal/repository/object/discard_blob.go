package object

import (
	"context"

	"github.com/alesplll/grask/shared/pkg/go-kit/client/db"
)

// DiscardUnpublishedBlob permanently reserves the blob ID before scheduling GC.
// If a previous attempt already registered the blob (including a lost response),
// it owns the ID and this request must never delete its bytes. The discarded
// write gets private generation/version IDs solely for the immutable GC command.
// It never acquired permissions or a catalog row, so retire_object stays false.
func (r *repo) DiscardUnpublishedBlob(ctx context.Context, blobID string) error {
	_, err := r.db.DB().ExecContext(ctx, db.Query{Name: "object_repository:DiscardUnpublishedBlob", QueryRaw: `
 WITH abandoned AS (
     INSERT INTO registered_blobs(blob_id) VALUES ($1)
     ON CONFLICT DO NOTHING RETURNING blob_id
 )
 INSERT INTO object_delete_outbox (object_id, version_id, blob_id, retire_object)
 SELECT gen_random_uuid(), gen_random_uuid(), blob_id, false FROM abandoned`}, blobID)
	return err
}
