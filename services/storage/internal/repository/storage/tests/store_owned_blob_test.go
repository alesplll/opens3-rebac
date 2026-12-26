package tests

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	domainerrors "github.com/alesplll/grask/services/storage/internal/errors/domain_errors"
	storageRepo "github.com/alesplll/grask/services/storage/internal/repository/storage"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestStoreOwnedBlob_PublishesOnlyOnce(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	repo := storageRepo.NewRepository(testStorageConfig{dataDir: dataDir, multipartDir: t.TempDir()})
	blobID := uuid.NewString()
	size := int64(5)

	results := make(chan error, 2)
	for _, content := range []string{"first", "other"} {
		go func() {
			meta, err := repo.StoreOwnedBlob(ctx, blobID, strings.NewReader(content), &size)
			if err == nil && (meta.BlobID != blobID || meta.SizeBytes != size || meta.ChecksumMD5 == "") {
				err = errors.New("incorrect blob metadata")
			}
			results <- err
		}()
	}

	first, second := <-results, <-results
	if first == nil {
		first, second = second, first
	}
	require.ErrorIs(t, first, domainerrors.ErrBlobAlreadyExists)
	require.NoError(t, second)

	path := blobFilePath(dataDir, blobID)
	stored, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Contains(t, []string{"first", "other"}, string(stored))

	_, err = repo.StoreOwnedBlob(ctx, blobID, strings.NewReader("later"), &size)
	require.ErrorIs(t, err, domainerrors.ErrBlobAlreadyExists)
	current, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, stored, current)

	entries, err := os.ReadDir(filepath.Dir(path))
	require.NoError(t, err)
	require.Len(t, entries, 1)
}

func TestStoreOwnedBlob_RejectsInvalidInput(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	repo := storageRepo.NewRepository(testStorageConfig{dataDir: dataDir, multipartDir: t.TempDir()})
	for _, blobID := range []string{"", uuid.Nil.String(), "../outside", "123E4567-E89B-12D3-A456-426614174000"} {
		_, err := repo.StoreOwnedBlob(ctx, blobID, strings.NewReader("data"), nil)
		require.ErrorIs(t, err, domainerrors.ErrInvalidBlobID, "blob ID %q", blobID)
	}
	entries, err := os.ReadDir(dataDir)
	require.NoError(t, err)
	require.Empty(t, entries)

	blobID := uuid.NewString()
	size := int64(10)
	_, err = repo.StoreOwnedBlob(ctx, blobID, strings.NewReader("data"), &size)
	require.ErrorIs(t, err, domainerrors.ErrInvalidBlobSize)
	entries, err = os.ReadDir(filepath.Dir(blobFilePath(dataDir, blobID)))
	require.NoError(t, err)
	require.Empty(t, entries)
}

func TestStoreOwnedBlob_DeleteRevokesActiveStaging(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	config := testStorageConfig{dataDir: dataDir, multipartDir: t.TempDir()}
	writer := storageRepo.NewRepository(config)
	cleanup := storageRepo.NewRepository(config)
	blobID := uuid.NewString()
	body, input := io.Pipe()
	defer body.Close()

	result := make(chan error, 1)
	go func() {
		_, err := writer.StoreOwnedBlob(ctx, blobID, body, nil)
		result <- err
	}()

	// The initial write returns once Storage opens and reads the staging stream.
	_, err := input.Write([]byte("first part"))
	require.NoError(t, err)
	require.NoError(t, cleanup.DeleteBlob(ctx, blobID))
	require.NoError(t, input.Close())
	require.ErrorIs(t, <-result, context.Canceled)

	entries, err := os.ReadDir(filepath.Dir(blobFilePath(dataDir, blobID)))
	require.NoError(t, err)
	require.Empty(t, entries)
}
