package httpapi

import (
	"bufio"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/alesplll/grask/shared/pkg/go-kit/logger"
	"go.uber.org/zap"
)

// GetObject godoc
// @Summary Read the current object version
// @Description SigV4 required. Streams object bytes; range is not supported.
// @Tags objects
// @Produce octet-stream
// @Param bucket path string true "Bucket name"
// @Param key path string true "Object key (may contain slashes)"
// @Param versionId query string false "Version UUID (bucket owner only)"
// @Success 200 {file} binary
// @Failure 400 {string} string
// @Failure 404 {string} string
// @Failure 502 {string} string
// @Failure 503 {string} string
// @Failure 504 {string} string
// @Failure 403
// @Router /{bucket}/{key} [get]
// @Router /objects/{bucket}/{key} [get]
func (h *Handler) GetObject(w http.ResponseWriter, r *http.Request) {
	bucket, key, ok := objectPath(r.URL.Path)
	if !ok {
		http.NotFound(w, r)
		return
	}
	version, valid := versionParam(w, r)
	if !valid {
		return
	}
	result, err := h.objects.Get(r.Context(), bucket, key, version)
	if err != nil {
		writeObjectError(w, r, err)
		return
	}
	defer result.Body.Close()
	if result.Size > h.limit {
		fail(w, r, 413, "EntityTooLarge")
		return
	}
	if result.Size < 0 {
		writeServiceError(w, r, errors.New("invalid object size"))
		return
	}
	// With Content-Length: 0, HTTP clients complete as soon as headers arrive.
	if result.Size == 0 {
		if err := verifyStreamEnd(result.Body); err != nil {
			writeServiceError(w, r, err)
			return
		}
	}
	writeHeaders(w, result.ContentType, result.Size, result.ETag, result.VersionID)
	if result.Size == 0 {
		w.WriteHeader(http.StatusOK)
		return
	}
	err = copyVerifiedObject(w, result.Body, result.Size)
	if err != nil {
		logger.Error(r.Context(), "object response interrupted", zap.String("bucket", bucket), zap.String("key", key), zap.Error(err))
		// Headers may already be on the wire; abort instead of completing a successful response.
		panic(http.ErrAbortHandler)
	}
}

// Keep the final byte off the wire until Storage confirms EOF. Otherwise a
// Content-Length response can look complete even if the stream ends in error.
func copyVerifiedObject(dst io.Writer, src io.Reader, size int64) error {
	if _, err := io.CopyN(dst, src, size-1); err != nil {
		return err
	}
	tail := bufio.NewReaderSize(src, 1)
	var last [1]byte
	if _, err := io.ReadFull(tail, last[:]); err != nil {
		return err
	}
	if err := verifyStreamEnd(tail); err != nil {
		return err
	}
	n, err := dst.Write(last[:])
	if err == nil && n != len(last) {
		return io.ErrShortWrite
	}
	return err
}

func verifyStreamEnd(src io.Reader) error {
	n, err := io.CopyN(io.Discard, src, 1)
	if n != 0 {
		return errors.New("storage returned more bytes than declared")
	}
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

func writeHeaders(w http.ResponseWriter, contentType string, size int64, etag, version string) {

	if contentType == "" {
		contentType = "application/octet-stream"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	w.Header().Set("ETag", strconv.Quote(etag))
	w.Header().Set("X-Object-Version-Id", version)
	w.Header().Set("X-Amz-Version-Id", version)

}

// HeadObject godoc
// @Summary Read object metadata without fetching the blob
// @Tags objects
// @Param bucket path string true "Bucket name"
// @Param key path string true "Object key"
// @Param versionId query string false "Version UUID (bucket owner only)"
// @Success 200
// @Failure 404
// @Failure 403
// @Router /{bucket}/{key} [head]
// @Router /objects/{bucket}/{key} [head]
func (h *Handler) HeadObject(w http.ResponseWriter, r *http.Request) {
	bucket, key, ok := objectPath(r.URL.Path)
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	version, valid := versionParam(w, r)
	if !valid {
		return
	}
	meta, err := h.objects.Head(r.Context(), bucket, key, version)
	if err != nil {
		writeObjectError(w, r, err)
		return
	}
	if meta.Size > h.limit {
		fail(w, r, 413, "EntityTooLarge")
		return
	}
	w.Header().Set("X-Grask-Object-Id", meta.ObjectID)
	writeHeaders(w, meta.ContentType, meta.Size, meta.ETag, meta.VersionID)
	w.WriteHeader(http.StatusOK)
}
