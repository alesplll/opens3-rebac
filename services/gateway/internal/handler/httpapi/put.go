package httpapi

import (
	"net/http"
	"strconv"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// PutObject godoc
// @Summary Store an object in an existing bucket
// @Description Reserves owner and bucket quota. A new HTTP PUT creates a separate upload. A 503 may indicate an unknown publication outcome.
// @Param Content-MD5 header string false "Base64 MD5 of the request body"
// @Header 200 {string} X-Grask-Operation-Id "Server-generated upload UUID"
// @Tags objects
// @Accept octet-stream
// @Param bucket path string true "Bucket name"
// @Param key path string true "Object key (may contain slashes)"
// @Param body body string true "Raw object bytes"
// @Param Content-Type header string false "MIME type"
// @Success 200
// @Failure 400 {string} string
// @Failure 404 {string} string
// @Failure 502 {string} string
// @Failure 503 {string} string
// @Failure 504 {string} string
// @Failure 507 {string} string
// @Failure 403
// @Failure 409
// @Router /{bucket}/{key} [put]
// @Router /objects/{bucket}/{key} [put]
func (h *Handler) PutObject(w http.ResponseWriter, r *http.Request) {
	bucket, key, ok := objectPath(r.URL.Path)
	if !ok {
		http.NotFound(w, r)
		return
	}
	contentType := r.Header.Get("Content-Type")
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	var size *int64
	if r.ContentLength >= 0 {
		length := r.ContentLength
		size = &length
	}
	result, err := h.objects.Put(r.Context(), bucket, key, r.Body, size, contentType)
	if err != nil {
		if status.Code(err) == codes.FailedPrecondition {
			fail(w, r, 409, "OperationAborted")
			return
		}
		writeServiceError(w, r, err)
		return
	}
	w.Header().Set("ETag", strconv.Quote(result.ETag))
	w.Header().Set("X-Object-Version-Id", result.VersionID)
	w.Header().Set("X-Amz-Version-Id", result.VersionID)
	w.WriteHeader(http.StatusOK)
}
