package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"

	"github.com/alesplll/grask/services/gateway/internal/client"
	metadataclient "github.com/alesplll/grask/services/gateway/internal/client/metadata"
	storageclient "github.com/alesplll/grask/services/gateway/internal/client/storage"
	"github.com/alesplll/grask/services/gateway/internal/config"
	"github.com/alesplll/grask/services/gateway/internal/handler/httpapi"
	"github.com/alesplll/grask/services/gateway/internal/service"
	objectservice "github.com/alesplll/grask/services/gateway/internal/service/object"
	"github.com/alesplll/grask/shared/pkg/go-kit/tracing"
	authv1 "github.com/alesplll/grask/shared/pkg/go/auth/v1"
	authzv1 "github.com/alesplll/grask/shared/pkg/go/authz/v1"
	metadatav1 "github.com/alesplll/grask/shared/pkg/go/metadata/v1"
	quota "github.com/alesplll/grask/shared/pkg/go/quota/v1"
	storagev1 "github.com/alesplll/grask/shared/pkg/go/storage/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

type serviceProvider struct {
	config *config.Config

	quotaConn      *grpc.ClientConn
	authConn       *grpc.ClientConn
	authzConn      *grpc.ClientConn
	metadataConn   *grpc.ClientConn
	storageConn    *grpc.ClientConn
	metadataClient client.MetadataClient
	storageClient  client.StorageClient

	objectService service.ObjectService
	objectHandler http.Handler
	closeOnce     sync.Once
	closeErr      error
}

func newServiceProvider(cfg *config.Config) *serviceProvider {
	return &serviceProvider{config: cfg}
}

func (s *serviceProvider) MetadataClient() (client.MetadataClient, error) {
	if s.metadataClient == nil {
		conn, err := grpc.NewClient(
			s.config.Metadata.Address(),
			grpc.WithTransportCredentials(insecure.NewCredentials()),
			grpc.WithUnaryInterceptor(tracing.UnaryClientInterceptor("gateway.metadata")),
		)
		if err != nil {
			return nil, fmt.Errorf("create Metadata client: %w", err)
		}
		s.metadataConn = conn
		s.metadataClient = metadataclient.NewClient(metadatav1.NewMetadataServiceClient(conn), s.config.Metadata.Timeout())
	}
	return s.metadataClient, nil
}

func (s *serviceProvider) StorageClient() (client.StorageClient, error) {
	if s.storageClient == nil {
		conn, err := grpc.NewClient(
			s.config.Storage.Address(),
			grpc.WithTransportCredentials(insecure.NewCredentials()),
			grpc.WithStreamInterceptor(tracing.StreamClientInterceptor("gateway.storage")),
		)
		if err != nil {
			return nil, fmt.Errorf("create Storage client: %w", err)
		}
		s.storageConn = conn
		s.storageClient = storageclient.NewClient(
			storagev1.NewDataStorageServiceClient(conn),
			s.config.Storage.RetrieveChunkSizeBytes(),
		)
	}
	return s.storageClient, nil
}

func (s *serviceProvider) ObjectService() (service.ObjectService, error) {
	if s.objectService == nil {
		metadata, err := s.MetadataClient()
		if err != nil {
			return nil, err
		}
		storage, err := s.StorageClient()
		if err != nil {
			return nil, err
		}
		conn, err := grpc.NewClient(s.config.QuotaAddress, grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithUnaryInterceptor(tracing.UnaryClientInterceptor("gateway.quota")))
		if err != nil {
			return nil, fmt.Errorf("create Quota client: %w", err)
		}
		s.quotaConn = conn
		s.objectService = objectservice.NewGatewayService(metadata, storage, metadatav1.NewUploadServiceClient(s.metadataConn), quota.NewQuotaServiceClient(conn), s.config.Metadata.Timeout())
	}
	return s.objectService, nil
}

func (s *serviceProvider) ObjectHandler() (http.Handler, error) {
	if s.objectHandler == nil {
		objects, err := s.ObjectService()
		if err != nil {
			return nil, err
		}
		conn, err := grpc.NewClient(s.config.AuthZAddress, grpc.WithTransportCredentials(insecure.NewCredentials()),
			grpc.WithUnaryInterceptor(tracing.UnaryClientInterceptor("gateway.authz")))
		if err != nil {
			return nil, fmt.Errorf("create AuthZ client: %w", err)
		}
		s.authzConn = conn
		permissions := authzv1.NewPermissionServiceClient(conn)
		metadata := metadatav1.NewMetadataServiceClient(s.metadataConn)
		storage := storagev1.NewDataStorageServiceClient(s.storageConn)
		ready := func(ctx context.Context) bool {
			m, err := metadata.HealthCheck(ctx, &metadatav1.HealthCheckRequest{})
			if err != nil || m.GetStatus() != metadatav1.HealthCheckResponse_SERVING {
				return false
			}
			st, err := storage.HealthCheck(ctx, &storagev1.HealthCheckRequest{})
			if err != nil || st.GetStatus() != storagev1.HealthCheckResponse_SERVING {
				return false
			}
			q, err := quota.NewQuotaServiceClient(s.quotaConn).HealthCheck(ctx, &quota.HealthCheckRequest{})
			if err != nil || q.GetStatus() != quota.HealthCheckResponse_SERVING {
				return false
			}
			a, err := permissions.HealthCheck(ctx, &authzv1.HealthCheckRequest{})
			return err == nil && a.GetStatus() == authzv1.HealthCheckResponse_SERVING
		}
		authConn, err := grpc.NewClient(s.config.AuthAddress, grpc.WithTransportCredentials(insecure.NewCredentials()),
			grpc.WithUnaryInterceptor(tracing.UnaryClientInterceptor("gateway.auth")))
		if err != nil {
			return nil, fmt.Errorf("create Auth client: %w", err)
		}
		s.authConn = authConn
		s.objectHandler = httpapi.NewGateway(objects, metadata, s.config.Keys, authv1.NewAuthV1Client(authConn), permissions, ready, s.config.MaxObjectBytes, s.config.Metadata.Timeout())
	}
	return s.objectHandler, nil
}

func (s *serviceProvider) Close() error {
	s.closeOnce.Do(func() {
		var errs []error
		if s.quotaConn != nil {
			errs = append(errs, s.quotaConn.Close())
		}
		if s.authConn != nil {
			errs = append(errs, s.authConn.Close())
		}
		if s.authzConn != nil {
			errs = append(errs, s.authzConn.Close())
		}
		if s.storageConn != nil {
			if err := s.storageConn.Close(); err != nil {
				errs = append(errs, fmt.Errorf("close Storage client: %w", err))
			}
		}
		if s.metadataConn != nil {
			if err := s.metadataConn.Close(); err != nil {
				errs = append(errs, fmt.Errorf("close Metadata client: %w", err))
			}
		}
		s.closeErr = errors.Join(errs...)
	})
	return s.closeErr
}
