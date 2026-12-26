package storage

import (
	"context"
	"crypto/md5"
	"fmt"
	"io"
	"os"
	"path/filepath"

	domainerrors "github.com/alesplll/grask/services/storage/internal/errors/domain_errors"
)

type writeResult struct {
	checksumMD5 string
	sizeBytes   int64
}

func ensureDirReady(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create dir: %w", err)
	}

	if err := ensureWritableDiskSpace(dir); err != nil {
		return err
	}

	return nil
}

func writeAtomically(ctx context.Context, finalPath string, reader io.Reader, entity string) (*writeResult, error) {
	file, tempPath, err := createAtomicTempFile(finalPath, entity)
	if err != nil {
		return nil, err
	}

	result, err := writeAndSync(ctx, file, reader, entity)
	if err != nil {
		_ = file.Close()
		_ = os.Remove(tempPath)
		return nil, err
	}

	if err := file.Close(); err != nil {
		_ = os.Remove(tempPath)
		return nil, fmt.Errorf("close temp %s file: %w", entity, err)
	}

	if err := os.Rename(tempPath, finalPath); err != nil {
		_ = os.Remove(tempPath)
		return nil, fmt.Errorf("commit %s file: %w", entity, err)
	}

	return result, nil
}

func writeAndSync(ctx context.Context, file *os.File, reader io.Reader, entity string) (*writeResult, error) {
	hasher := md5.New()
	written, err := io.Copy(io.MultiWriter(file, hasher), newContextReader(ctx, reader))
	if err != nil {
		if isDiskFull(err) {
			return nil, domainDiskFull(err)
		}
		return nil, fmt.Errorf("write %s data: %w", entity, err)
	}

	if err := file.Sync(); err != nil {
		return nil, fmt.Errorf("sync temp %s file: %w", entity, err)
	}

	return &writeResult{
		checksumMD5: fmt.Sprintf("%x", hasher.Sum(nil)),
		sizeBytes:   written,
	}, nil
}

func createAtomicTempFile(finalPath string, entity string) (*os.File, string, error) {
	dir := filepath.Dir(finalPath)
	base := filepath.Base(finalPath)

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, "", fmt.Errorf("create dir for %s file: %w", entity, err)
	}

	file, err := os.CreateTemp(dir, base+".*.tmp")
	if err != nil {
		return nil, "", fmt.Errorf("create temp %s file: %w", entity, err)
	}

	if err := file.Chmod(0o644); err != nil {
		tempPath := file.Name()
		_ = file.Close()
		_ = os.Remove(tempPath)
		return nil, "", fmt.Errorf("chmod temp %s file: %w", entity, err)
	}

	return file, file.Name(), nil
}

func domainDiskFull(err error) error {
	if isDiskFull(err) {
		return domainerrors.ErrDiskFull
	}

	return err
}
