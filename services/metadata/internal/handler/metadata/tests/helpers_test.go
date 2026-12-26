package tests

import (
	metadatahandler "github.com/alesplll/grask/services/metadata/internal/handler/metadata"
	"github.com/alesplll/grask/services/metadata/internal/service"
	"github.com/alesplll/grask/services/metadata/internal/service/object"
	metadatav1 "github.com/alesplll/grask/shared/pkg/go/metadata/v1"
)

func newHandler(bucketService service.BucketService, objectService service.ObjectService) metadatav1.MetadataServiceServer {
	return metadatahandler.NewHandler(bucketService, objectService, object.AccessService{})
}
