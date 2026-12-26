package httpapi

import (
	"errors"
	"net/http"
	"net/url"

	domainerrors "github.com/alesplll/grask/services/gateway/internal/errors/domain_errors"
	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Never turn an invalid version selector into an unqualified deletion.
func versionParam(w http.ResponseWriter, r *http.Request) (string, bool) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	versions, present := q["versionId"]
	invalidVersion := present && (len(versions) != 1 || len(versions[0]) != 36 || uuid.Validate(versions[0]) != nil)
	unknownDeleteParam := r.Method == http.MethodDelete && len(q) > 0 && (!present || len(q) != 1)
	if err != nil || invalidVersion || unknownDeleteParam {
		fail(w, r, 400, "InvalidArgument")
		return "", false
	}
	return q.Get("versionId"), true
}

func writeObjectError(w http.ResponseWriter, r *http.Request, err error) {
	if status.Code(err) == codes.NotFound && !errors.Is(err, domainerrors.ErrBlobMissing) {
		code := "NoSuchKey"
		if r.URL.Query().Has("versionId") {
			code = "NoSuchVersion"
		} else if r.Method == http.MethodDelete {
			code = "NoSuchBucket"
		}
		w.Header().Set("X-Error-Code", code)
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		fail(w, r, 404, code)
		return
	}
	if status.Code(err) == codes.FailedPrecondition && r.Method == http.MethodDelete {
		fail(w, r, 409, "OperationAborted")
		return
	}
	writeServiceError(w, r, err)
}

// DeleteObject godoc
// @Summary Delete an object or permanently remove a selected version
// @Tags objects
// @Param bucket path string true "Bucket name"
// @Param key path string true "Object key"
// @Param versionId query string false "Version UUID (bucket owner only)"
// @Success 204
// @Failure 400
// @Failure 404
// @Failure 409
// @Failure 403
// @Router /{bucket}/{key} [delete]
// @Router /objects/{bucket}/{key} [delete]
func (h *Handler) DeleteObject(w http.ResponseWriter, r *http.Request) {
	bucket, key, ok := objectPath(r.URL.Path)
	if !ok {
		http.NotFound(w, r)
		return
	}
	version, valid := versionParam(w, r)
	if !valid {
		return
	}
	result, err := h.objects.Delete(r.Context(), bucket, key, version)
	if err != nil {
		writeObjectError(w, r, err)
		return
	}
	if result.VersionID != "" {
		w.Header().Set("X-Object-Version-Id", result.VersionID)
		w.Header().Set("X-Amz-Version-Id", result.VersionID)
	}
	if result.DeleteMarker {
		w.Header().Set("X-Amz-Delete-Marker", "true")
	}
	w.WriteHeader(http.StatusNoContent)
}
