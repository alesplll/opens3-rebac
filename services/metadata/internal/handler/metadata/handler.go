package metadata

import (
	"github.com/alesplll/grask/services/metadata/internal/service"
	"github.com/alesplll/grask/services/metadata/internal/service/object"
	metadatav1 "github.com/alesplll/grask/shared/pkg/go/metadata/v1"
)

type handler struct {
	metadatav1.UnimplementedMetadataServiceServer
	bucketService service.BucketService
	objectService service.ObjectService
	access        object.AccessService
}

func NewHandler(bucketService service.BucketService, objectService service.ObjectService, access object.AccessService) metadatav1.MetadataServiceServer {
	return &handler{
		bucketService: bucketService,
		objectService: objectService,
		access:        access,
	}
}
