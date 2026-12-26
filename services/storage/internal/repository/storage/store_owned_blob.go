package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"

	domainerrors "github.com/alesplll/grask/services/storage/internal/errors/domain_errors"
	"github.com/alesplll/grask/services/storage/internal/model"
	"github.com/google/uuid"
)

func (r *repo) StoreOwnedBlob(ctx context.Context, blobID string, reader io.Reader, size *int64) (*model.BlobMeta, error) {
	if !isCanonicalBlobID(blobID) {
		return nil, domainerrors.ErrInvalidBlobID
	}
	if size != nil && *size < 0 {
		return nil, domainerrors.ErrInvalidBlobSize
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	blobPath := r.blobPath(blobID)
	shard := filepath.Dir(blobPath)
	if err := ensureDirReady(shard); err != nil {
		return nil, err
	}

	stagingPath := ownedBlobStagingPath(blobPath)
	file, err := os.OpenFile(stagingPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if errors.Is(err, os.ErrExist) {
		return nil, domainerrors.ErrBlobAlreadyExists
	}
	if err != nil {
		return nil, fmt.Errorf("create owned blob staging file: %w", domainDiskFull(err))
	}
	defer file.Close()

	staged, err := file.Stat()
	if err != nil {
		return nil, fmt.Errorf("stat owned blob staging file: %w", err)
	}
	defer discardOwnedStaging(shard, stagingPath, staged)

	result, err := writeAndSync(ctx, file, reader, "owned blob")
	if err != nil {
		return nil, err
	}
	if size != nil && result.sizeBytes != *size {
		return nil, domainerrors.ErrInvalidBlobSize
	}

	dir, err := lockBlobShard(shard)
	if err != nil {
		return nil, err
	}
	defer dir.Close()

	if !ownsStagingFile(stagingPath, staged) {
		return nil, fmt.Errorf("owned blob staging was removed: %w", context.Canceled)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := os.Link(stagingPath, blobPath); errors.Is(err, os.ErrExist) {
		return nil, domainerrors.ErrBlobAlreadyExists
	} else if err != nil {
		return nil, fmt.Errorf("publish owned blob: %w", domainDiskFull(err))
	}
	if err := os.Remove(stagingPath); err != nil {
		return nil, fmt.Errorf("remove published blob staging file: %w", err)
	}
	if err := dir.Sync(); err != nil {
		return nil, fmt.Errorf("sync blob shard: %w", err)
	}
	if err := syncDirectory(r.blobsRootPath()); err != nil {
		return nil, fmt.Errorf("sync blob root: %w", err)
	}

	return &model.BlobMeta{
		BlobID:      blobID,
		ChecksumMD5: result.checksumMD5,
		SizeBytes:   result.sizeBytes,
	}, nil
}

func isCanonicalBlobID(blobID string) bool {
	id, err := uuid.Parse(blobID)
	return err == nil && id != uuid.Nil && id.String() == blobID
}

func ownedBlobStagingPath(blobPath string) string {
	return blobPath + ".owned.tmp"
}

// A shard lock serializes publication with deletion across Storage processes.
func lockBlobShard(path string) (*os.File, error) {
	dir, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open blob shard: %w", err)
	}
	for {
		err = syscall.Flock(int(dir.Fd()), syscall.LOCK_EX)
		if !errors.Is(err, syscall.EINTR) {
			break
		}
	}
	if err != nil {
		_ = dir.Close()
		return nil, fmt.Errorf("lock blob shard: %w", err)
	}
	return dir, nil
}

func ownsStagingFile(path string, staged os.FileInfo) bool {
	current, err := os.Stat(path)
	return err == nil && os.SameFile(staged, current)
}

func discardOwnedStaging(shard, path string, staged os.FileInfo) {
	dir, err := lockBlobShard(shard)
	if err != nil {
		return
	}
	defer dir.Close()

	if ownsStagingFile(path, staged) {
		_ = os.Remove(path)
	}
}

func syncDirectory(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
