package tests

import (
	"context"
	"testing"

	domainerrors "github.com/alesplll/opens3-rebac/services/metadata/internal/errors/domain_errors"
	"github.com/alesplll/opens3-rebac/services/metadata/internal/model"
	object "github.com/alesplll/opens3-rebac/services/metadata/internal/service/object"
	"github.com/alesplll/opens3-rebac/services/metadata/pkg/mocks"
	"github.com/gojuno/minimock/v3"
	"github.com/stretchr/testify/require"
)

func TestDeleteObjectMeta(t *testing.T) {
	ctx := context.Background()
	for _, tt := range []struct {
		name, version string
		want          model.Deletion
		wantErr       error
	}{
		{"marker", "", model.Deletion{DeleteMarker: true, VersionID: "marker"}, nil},
		{"missing version", "bd8003a9-e05a-4aeb-93aa-23eb0d525eee", model.Deletion{}, domainerrors.ErrObjectNotFound},
	} {
		t.Run(tt.name, func(t *testing.T) {
			repo := mocks.NewObjectRepositoryMock(minimock.NewController(t))
			repo.DeleteMock.Expect(ctx, "bucket", "key", tt.version).Return(tt.want, tt.wantErr)
			got, err := object.NewService(repo, nil, nil, nil).DeleteObjectMeta(ctx, "bucket", "key", tt.version)
			require.ErrorIs(t, err, tt.wantErr)
			require.Equal(t, tt.want, got)
		})
	}
	t.Run("invalid version", func(t *testing.T) {
		repo := mocks.NewObjectRepositoryMock(minimock.NewController(t))
		_, err := object.NewService(repo, nil, nil, nil).DeleteObjectMeta(ctx, "bucket", "key", "invalid")
		require.Error(t, err)
		require.Zero(t, repo.DeleteBeforeCounter())
	})
}
