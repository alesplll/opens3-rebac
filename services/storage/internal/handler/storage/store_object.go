package storage

import (
	"github.com/alesplll/grask/services/storage/internal/model"
	desc "github.com/alesplll/grask/shared/pkg/go/storage/v1"
)

func (h *handler) StoreObject(stream desc.DataStorageService_StoreObjectServer) error {
	payload, err := readStoreObjectStream(stream)
	if err != nil {
		return err
	}

	meta, err := h.service.StoreObject(
		stream.Context(),
		payload.reader,
		payload.size,
		payload.contentType,
	)
	if err != nil {
		return err
	}

	return sendStoreObjectResponse(stream, meta)
}

func sendStoreObjectResponse(stream desc.DataStorageService_StoreObjectServer, meta *model.BlobMeta) error {
	return stream.SendAndClose(&desc.StoreObjectResponse{
		BlobId:      meta.BlobID,
		ChecksumMd5: meta.ChecksumMD5,
	})
}

func (h *handler) StoreOwnedObject(stream desc.DataStorageService_StoreOwnedObjectServer) error {
	payload, err := readStoreObjectStream(stream)
	if err != nil {
		return err
	}

	meta, err := h.service.StoreOwnedObject(stream.Context(), payload.blobID, payload.reader, payload.size, payload.contentType)
	if err != nil {
		return err
	}

	return sendStoreObjectResponse(stream, meta)
}
