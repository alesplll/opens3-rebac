package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/xml"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/alesplll/grask/services/gateway/internal/service"
	"github.com/alesplll/grask/services/gateway/internal/sigv4"
	authv1 "github.com/alesplll/grask/shared/pkg/go/auth/v1"
	authz "github.com/alesplll/grask/shared/pkg/go/authz/v1"
	metadatav1 "github.com/alesplll/grask/shared/pkg/go/metadata/v1"
	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type Gateway struct {
	catalog     metadatav1.MetadataServiceClient
	cursorKey   []byte
	auth        authv1.AuthV1Client
	sessions    *sigv4.Sessions
	objects     service.ObjectService
	routes      http.Handler
	keys        sigv4.Keys
	permissions authz.PermissionServiceClient
	ready       func(context.Context) bool
	limit       int64
}

func NewGateway(objects service.ObjectService, catalog metadatav1.MetadataServiceClient, keys sigv4.Keys, auth authv1.AuthV1Client, permissions authz.PermissionServiceClient, ready func(context.Context) bool, limit int64) http.Handler {
	return &Gateway{
		catalog: catalog, cursorKey: []byte(rand.Text()),
		auth: auth, sessions: sigv4.NewSessions(), keys: keys, permissions: permissions,
		objects: objects, routes: newHandler(objects, limit), ready: ready, limit: limit,
	}
}

type errorResponse struct {
	XMLName   xml.Name `xml:"Error"`
	Code      string
	Message   string
	RequestID string `xml:"RequestId"`
}

func fail(w http.ResponseWriter, r *http.Request, statusCode int, code string) {
	w.Header().Set("X-Error-Code", code)
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(statusCode)
	if r.Method != http.MethodHead {
		_ = xml.NewEncoder(w).Encode(errorResponse{Code: code, Message: http.StatusText(statusCode), RequestID: w.Header().Get("X-Amz-Request-Id")})
	}
}

func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	id := uuid.NewString()
	w.Header().Set("X-Amz-Request-Id", id)
	w.Header().Set("X-Request-Id", id)
	if r.URL.Path == "/healthz" || strings.HasPrefix(r.URL.Path, "/swagger/") {
		g.routes.ServeHTTP(w, r)
		return
	}
	if r.URL.Path == "/readyz" {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		if r.Method != http.MethodGet {
			fail(w, r, 405, "MethodNotAllowed")
			return
		}
		if len(g.keys) == 0 || !g.ready(ctx) {
			fail(w, r, 503, "ServiceUnavailable")
			return
		}
		w.WriteHeader(200)
		return
	}
	if r.URL.Path == "/_grask/credentials" {
		g.credentials(w, r)
		return
	}
	key, problem := g.sessions.Authenticate(r, g.keys, time.Now())
	if problem != "" {
		code := 403
		if problem == "InvalidRequest" || problem == "InvalidArgument" || problem == "AuthorizationHeaderMalformed" {
			code = 400
		}
		fail(w, r, code, problem)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/_grask/") {
		g.manage(w, r, key)
		return
	}
	if r.Method != http.MethodPut && !emptyPayload(r) {
		fail(w, r, 400, "InvalidRequest")
		return
	}
	// Reject unsupported S3 operations such as CopyObject before a PUT
	// can accidentally replace an object with an empty body.
	for header := range r.Header {
		name := strings.ToLower(header)
		if strings.HasPrefix(name, "x-amz-") && name != "x-amz-date" && name != "x-amz-content-sha256" && name != "x-amz-checksum-mode" && name != "x-amz-user-agent" {
			fail(w, r, 501, "NotImplemented")
			return
		}
	}
	if r.Header.Get("Range") != "" || r.Header.Get("If-Match") != "" || r.Header.Get("If-None-Match") != "" || r.Header.Get("If-Modified-Since") != "" || r.Header.Get("If-Unmodified-Since") != "" {
		fail(w, r, 501, "NotImplemented")
		return
	}
	if r.Method == http.MethodGet && r.URL.Query().Has("list-type") {
		g.listObjects(w, r, key.User)
		return
	}
	if bucket, ok := bucketPath(r.URL.Path); ok {
		g.bucketRequest(w, r, key.User, bucket)
		return
	}
	// Verify the exact incoming path before translating to the internal route.
	// Neither dot segments nor repeated slashes in S3 keys may be cleaned.
	if !strings.HasPrefix(r.URL.Path, "/objects/") {
		r.URL.Path = "/objects" + r.URL.Path
	}
	bucket, name, valid := objectPath(r.URL.Path)
	if !valid || len(bucket) > 63 || len(name) > 1024 || !utf8.ValidString(r.URL.Path) || strings.ContainsRune(r.URL.Path, 0) {
		fail(w, r, 400, "InvalidURI")
		return
	}
	q := r.URL.Query()
	// AWS SDKs may add an operation ID as a query parameter.
	q.Del("x-id")
	if len(q) > 0 && (len(q) != 1 || !q.Has("versionId") || r.Method == http.MethodPut) {
		fail(w, r, 400, "InvalidArgument")
		return
	}
	r.URL.RawQuery = q.Encode()
	if _, ok := versionParam(w, r); !ok {
		return
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		if !key.Admin && !g.allowRead(w, r, key.User, bucket, name) {
			return
		}
	case http.MethodPut, http.MethodDelete:
		if !key.Admin {
			fail(w, r, 403, "AccessDenied")
			return
		}
	default:
		w.Header().Set("Allow", "GET, HEAD, PUT, DELETE")
		fail(w, r, 405, "MethodNotAllowed")
		return
	}
	if r.Method == http.MethodPut {
		if r.ContentLength > g.limit {
			fail(w, r, 413, "EntityTooLarge")
			return
		}
		r.Body = sigv4.VerifyBody(http.MaxBytesReader(w, r.Body, g.limit), r.Header.Get("X-Amz-Content-Sha256"))
	}
	g.routes.ServeHTTP(w, r)
}

func emptyPayload(r *http.Request) bool {
	return r.ContentLength == 0 && r.Header.Get("X-Amz-Content-Sha256") == sigv4.EmptyHash
}

// Readers may access only the current object. Pin the version selected before
// Check, so a concurrent delete and re-create cannot redirect the read.
func (g *Gateway) allowRead(w http.ResponseWriter, r *http.Request, user, bucket, name string) bool {
	if r.URL.Query().Has("versionId") {
		fail(w, r, 403, "AccessDenied")
		return false
	}
	meta, err := g.objects.Head(r.Context(), bucket, name, "")
	if status.Code(err) == codes.NotFound {
		fail(w, r, 403, "AccessDenied")
		return false
	}
	if err != nil {
		writeServiceError(w, r, err)
		return false
	}
	if !validID(meta.ObjectID) || !validID(meta.VersionID) {
		fail(w, r, 502, "InternalError")
		return false
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	result, err := g.permissions.Check(ctx, &authz.CheckRequest{Subject: "user:" + user, Object: "object:" + meta.ObjectID, Action: authz.Action_ACTION_READ})
	if err != nil {
		fail(w, r, 503, "ServiceUnavailable")
		return false
	}
	if !result.GetAllowed() {
		fail(w, r, 403, "AccessDenied")
		return false
	}
	r.URL.RawQuery = url.Values{"versionId": {meta.VersionID}}.Encode()
	return true
}

func validID(s string) bool {
	id, err := uuid.Parse(s)
	return err == nil && id != uuid.Nil && id.String() == s
}

// The signed control route exposes a single relation and permission level.
// No caller-controlled actor, wildcard resource or arbitrary tuple is accepted.
func (g *Gateway) manage(w http.ResponseWriter, r *http.Request, k sigv4.Key) {
	if !k.Admin {
		fail(w, r, 403, "AccessDenied")
		return
	}
	path, ok := strings.CutPrefix(r.URL.Path, "/_grask/grants/")
	object, user, _ := strings.Cut(path, "/")
	if !ok || !validID(object) || !validID(user) || r.URL.RawQuery != "" || !emptyPayload(r) {
		fail(w, r, 400, "InvalidRequest")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	const relation = authz.Relation_RELATION_HAS_PERMISSION
	var err error
	var success bool
	switch r.Method {
	case http.MethodPut:
		var result *authz.WriteTupleResponse
		result, err = g.permissions.WriteTuple(ctx, &authz.WriteTupleRequest{Actor: "user:" + k.User, Subject: "user:" + user, Object: "object:" + object, Relation: relation, Level: authz.PermissionLevel_PERMISSION_LEVEL_READ})
		success = result.GetSuccess()
	case http.MethodDelete:
		var result *authz.DeleteTupleResponse
		result, err = g.permissions.DeleteTuple(ctx, &authz.DeleteTupleRequest{Actor: "user:" + k.User, Subject: "user:" + user, Object: "object:" + object, Relation: relation})
		success = result.GetSuccess()
	default:
		fail(w, r, 405, "MethodNotAllowed")
		return
	}
	if err != nil {
		fail(w, r, 503, "ServiceUnavailable")
		return
	}
	if !success {
		fail(w, r, 409, "OperationAborted")
		return
	}
	w.WriteHeader(204)
}
