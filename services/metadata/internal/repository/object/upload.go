package object

import (
	"context"

	"github.com/alesplll/grask/shared/pkg/go-kit/client/db"
)

type UploadJournal struct{ DB db.DB }

type UploadOperation struct {
	BlobID        string
	BeginRequest  []byte
	CommitRequest []byte
	VersionResult []byte
	Aborted       bool
}

func (j UploadJournal) Begin(ctx context.Context, id, blobID string, request []byte) error {
	_, err := j.DB.ExecContext(ctx, db.Query{Name: "upload_journal:Begin", QueryRaw: `
INSERT INTO upload_operations (operation_id, blob_id, begin_request)
VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`}, id, blobID, request)
	return err
}

func (j UploadJournal) Lock(ctx context.Context, id string) (UploadOperation, error) {
	var operation UploadOperation
	err := j.DB.QueryRowContext(ctx, db.Query{Name: "upload_journal:Lock", QueryRaw: `
SELECT blob_id::text, begin_request, commit_request, version_result, aborted
FROM upload_operations WHERE operation_id = $1 FOR UPDATE`}, id).Scan(
		&operation.BlobID, &operation.BeginRequest, &operation.CommitRequest, &operation.VersionResult, &operation.Aborted,
	)
	return operation, err
}

func (j UploadJournal) Commit(ctx context.Context, id string, request, result []byte) error {
	_, err := j.DB.ExecContext(ctx, db.Query{Name: "upload_journal:Commit", QueryRaw: `
UPDATE upload_operations SET commit_request = $2, version_result = $3 WHERE operation_id = $1`}, id, request, result)
	return err
}

func (j UploadJournal) Abort(ctx context.Context, id string) error {
	_, err := j.DB.ExecContext(ctx, db.Query{Name: "upload_journal:Abort", QueryRaw: `
UPDATE upload_operations SET aborted = true WHERE operation_id = $1`}, id)
	return err
}

// ExpirePending fences abandoned uploads under the same row lock as CommitUpload.
// The terminal state and blob cleanup command must survive a crash together.
func (j UploadJournal) ExpirePending(ctx context.Context) error {
	_, err := j.DB.ExecContext(ctx, db.Query{Name: "upload_journal:ExpirePending", QueryRaw: `
 WITH stale AS (
   SELECT operation_id FROM upload_operations
   WHERE NOT aborted AND version_result IS NULL
     AND created_at < now() - interval '24 hours'
   ORDER BY created_at LIMIT 100 FOR UPDATE SKIP LOCKED
 ), expired AS (
   UPDATE upload_operations u SET aborted = true FROM stale
   WHERE u.operation_id=stale.operation_id RETURNING u.blob_id
 ), discarded AS (
   INSERT INTO registered_blobs(blob_id) SELECT blob_id FROM expired
   ON CONFLICT DO NOTHING RETURNING blob_id
 )
 INSERT INTO object_delete_outbox (object_id, version_id, blob_id, retire_object)
 SELECT gen_random_uuid(), gen_random_uuid(), blob_id, false FROM discarded`})
	return err
}
