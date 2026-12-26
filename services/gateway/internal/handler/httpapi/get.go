package httpapi

import (
	"bufio"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/alesplll/grask/services/gateway/internal/model"
	"io"
	"net/http"
	"strconv"

	"github.com/alesplll/grask/shared/pkg/go-kit/logger"
	"go.uber.org/zap"
)

// GetObject godoc
// @Summary Read the current object version
// @Description SigV4 required. Streams the selected version or a single byte range.
// @Tags objects
// @Produce octet-stream
// @Param bucket path string true "Bucket name"
// @Param key path string true "Object key (may contain slashes)"
// @Param Range header string false "Single bytes range"
// @Param If-Match header string false "ETag precondition"
// @Param If-None-Match header string false "ETag cache validator"
// @Param If-Modified-Since header string false "HTTP date"
// @Param If-Unmodified-Since header string false "HTTP date"
// @Success 206
// @Success 304
// @Failure 405
// @Failure 412
// @Failure 416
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
	var selection readSelection
	if hasReadHeaders(r) {
		meta, err := h.objects.Head(r.Context(), bucket, key, version)
		if err != nil {
			writeObjectError(w, r, err)
			return
		}
		var proceed bool
		selection, proceed = h.selectRead(w, r, meta)
		if !proceed {
			return
		}
		ctx := model.WithSelectedObject(r.Context(), bucket, key, version, meta)
		if selection.partial {
			ctx = model.WithReadRange(ctx, selection.offset, selection.length)
		}
		r = r.WithContext(ctx)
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
	if !selection.partial {
		applyReadOverrides(w.Header(), r.URL.Query())
	}
	selection.finish(w, result.LastModified)
	if result.Size == 0 {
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
// @Param Range header string false "Single bytes range"
// @Param If-Match header string false "ETag precondition"
// @Param If-None-Match header string false "ETag cache validator"
// @Param If-Modified-Since header string false "HTTP date"
// @Param If-Unmodified-Since header string false "HTTP date"
// @Success 206
// @Success 304
// @Failure 405
// @Failure 412
// @Failure 416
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
	selection, proceed := h.selectRead(w, r, meta)
	if !proceed {
		return
	}
	w.Header().Set("X-Grask-Object-Id", meta.ObjectID)
	writeHeaders(w, meta.ContentType, selection.length, meta.ETag, meta.VersionID)
	selection.finish(w, meta.LastModified)
}

func hasReadHeaders(r *http.Request) bool {
	for _, name := range []string{"Range", "If-Match", "If-None-Match", "If-Modified-Since", "If-Unmodified-Since"} {
		if len(r.Header.Values(name)) > 0 {
			return true
		}
	}
	return false
}

type readSelection struct {
	offset, length, total int64
	partial               bool
}

func (h *Handler) selectRead(w http.ResponseWriter, r *http.Request, m model.ObjectMeta) (readSelection, bool) {
	var sel readSelection
	if m.Size < 0 {
		writeServiceError(w, r, errors.New("invalid object size"))
		return sel, false
	}
	if m.Size > h.limit {
		fail(w, r, 413, "EntityTooLarge")
		return sel, false
	}
	switch readConditionStatus(r, m.ETag, m.LastModified) {
	case http.StatusNotModified:
		w.Header().Set("ETag", strconv.Quote(m.ETag))
		w.Header().Set("X-Amz-Version-Id", m.VersionID)
		setModified(w, m.LastModified)
		w.WriteHeader(http.StatusNotModified)
		return sel, false
	case http.StatusPreconditionFailed:
		fail(w, r, 412, "PreconditionFailed")
		return sel, false
	}
	ranges := r.Header.Values("Range")
	off, length, code := parseReadRange(strings.Join(ranges, ","), m.Size)
	if len(ranges) > 0 && code == 200 {
		code = 400
	}
	switch code {
	case 400:
		fail(w, r, 400, "InvalidArgument")
		return sel, false
	case 416:
		w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", m.Size))
		fail(w, r, 416, "InvalidRange")
		return sel, false
	}
	return readSelection{off, length, m.Size, code == 206}, true
}

func setModified(w http.ResponseWriter, t time.Time) {
	if !t.IsZero() {
		w.Header().Set("Last-Modified", t.UTC().Format(http.TimeFormat))
	}
}
func (s readSelection) finish(w http.ResponseWriter, modified time.Time) {
	setModified(w, modified)
	w.Header().Set("Accept-Ranges", "bytes")
	if s.partial {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", s.offset, s.offset+s.length-1, s.total))
		w.WriteHeader(http.StatusPartialContent)
	} else {
		w.WriteHeader(http.StatusOK)
	}
}
