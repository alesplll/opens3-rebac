package storage

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

func (r *repo) DeleteBlob(ctx context.Context, blobID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	blobPath := r.blobPath(blobID)
	if isCanonicalBlobID(blobID) {
		if err := deleteOwnedBlobFiles(blobPath); err != nil {
			return err
		}
	} else if err := os.Remove(blobPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove blob file: %w", err)
	}

	return r.removeCompletedMultipartMeta(blobID)
}

func deleteOwnedBlobFiles(blobPath string) error {
	dir, err := lockBlobShard(filepath.Dir(blobPath))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer dir.Close()

	// Unlink the staging file first so the writer cannot publish after cleanup.
	if err := os.Remove(ownedBlobStagingPath(blobPath)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove owned blob staging file: %w", err)
	}
	if err := os.Remove(blobPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove blob file: %w", err)
	}
	if err := dir.Sync(); err != nil {
		return fmt.Errorf("sync blob shard after deletion: %w", err)
	}
	return nil
}
