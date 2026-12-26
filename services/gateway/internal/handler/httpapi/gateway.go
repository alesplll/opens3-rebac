package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/xml"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/alesplll/grask/services/gateway/internal/model"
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
	catalog        metadatav1.MetadataServiceClient
	cursorKey      []byte
	auth           authv1.AuthV1Client
	sessions       *sigv4.Sessions
	objects        service.ObjectService
	routes         http.Handler
	keys           sigv4.Keys
	permissions    authz.PermissionServiceClient
	ready          func(context.Context) bool
	limit          int64
	catalogTimeout time.Duration
}

func NewGateway(objects service.ObjectService, catalog metadatav1.MetadataServiceClient, keys sigv4.Keys, auth authv1.AuthV1Client, permissions authz.PermissionServiceClient, ready func(context.Context) bool, limit int64, timeout time.Duration) http.Handler {
	return &Gateway{
		catalog: catalog, catalogTimeout: timeout, cursorKey: []byte(rand.Text()),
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
	_, bucketOnly := bucketPath(r.URL.Path)
	if hasReadHeaders(r) && ((r.Method != http.MethodGet && r.Method != http.MethodHead) || bucketOnly || r.URL.Query().Has("list-type")) {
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
	for param := range q {
		if param == "versionId" && r.Method != http.MethodPut {
			continue
		}
		if r.Method == http.MethodGet && strings.HasPrefix(param, "response-") && validReadOverrides(q) {
			continue
		}
		fail(w, r, 400, "InvalidArgument")
		return
	}
	r.URL.RawQuery = q.Encode()
	version, ok := versionParam(w, r)
	if !ok {
		return
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodPut, http.MethodDelete:
	default:
		w.Header().Set("Allow", "GET, HEAD, PUT, DELETE")
		fail(w, r, 405, "MethodNotAllowed")
		return
	}
	if !validID(key.User) {
		fail(w, r, 403, "AccessDenied")
		return
	}
	a := g.resolve(w, r, &metadatav1.ResolveObjectAccessRequest{BucketName: bucket, Key: name, VersionId: version})
	if a == nil {
		return
	}
	owner := a.OwnerId == key.User
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		if !owner && !g.allowRead(w, r, key.User, a) {
			return
		}
		if a.DeleteMarkerId != "" {
			w.Header().Set("X-Amz-Delete-Marker", "true")
			w.Header().Set("X-Amz-Version-Id", a.DeleteMarkerId)
			if version != "" {
				w.Header().Set("Last-Modified", time.UnixMilli(a.MarkerModifiedMs).UTC().Format(http.TimeFormat))
				fail(w, r, 405, "MethodNotAllowed")
				return
			}
		}
		if a.VersionId == "" {
			writeObjectError(w, r, status.Error(codes.NotFound, "version not found"))
			return
		}
		// Pin the exact version, including for owners. Never re-resolve the latest key after Check.
		q.Set("versionId", a.VersionId)
		r.URL.RawQuery = q.Encode()
	} else {
		if !owner {
			fail(w, r, 403, "AccessDenied")
			return
		}
		r = r.WithContext(model.WithWriteScope(r.Context(), model.WriteScope{BucketID: a.BucketId, OwnerID: key.User, ObjectID: a.ObjectId}))
	}
	if r.Method == http.MethodPut {
		if r.ContentLength > g.limit {
			fail(w, r, 413, "EntityTooLarge")
			return
		}
		scope := model.Scope(r.Context())
		scope.OperationID = id
		scope.BlobID = uuid.NewString()
		r = r.WithContext(model.WithWriteScope(r.Context(), scope))
		w.Header().Set("X-Grask-Operation-Id", id)
		r.Body = sigv4.VerifyBody(http.MaxBytesReader(w, r.Body, g.limit), r.Header.Get("X-Amz-Content-Sha256"))
		if values := r.Header.Values("Content-MD5"); len(values) > 0 {
			if len(values) != 1 {
				fail(w, r, 400, "InvalidDigest")
				return
			}
			checked, ok := verifyMD5(r.Body, values[0])
			if !ok {
				fail(w, r, 400, "InvalidDigest")
				return
			}
			r.Body = checked
		}
	}
	g.routes.ServeHTTP(w, r)
}

func emptyPayload(r *http.Request) bool {
	return r.ContentLength == 0 && r.Header.Get("X-Amz-Content-Sha256") == sigv4.EmptyHash
}

func (g *Gateway) resolve(w http.ResponseWriter, r *http.Request, req *metadatav1.ResolveObjectAccessRequest) *metadatav1.ResolveObjectAccessResponse {
	ctx, cancel := context.WithTimeout(r.Context(), g.catalogTimeout)
	defer cancel()
	a, err := g.catalog.ResolveObjectAccess(ctx, req)
	if err != nil {
		if status.Code(err) == codes.ResourceExhausted {
			fail(w, r, 503, "ServiceUnavailable")
			return nil
		}
		if req.ObjectId != "" && status.Code(err) == codes.NotFound {
			fail(w, r, 403, "AccessDenied")
		} else {
			writeServiceError(w, r, err)
		}
		return nil
	}
	selected := a.GetVersionId()
	if a.GetDeleteMarkerId() != "" {
		if selected != "" {
			fail(w, r, 502, "InternalError")
			return nil
		}
		selected = a.DeleteMarkerId
	}
	if !validID(a.GetOwnerId()) || !validID(a.GetBucketId()) || (a.ObjectId != "" && !validID(a.ObjectId)) ||
		(selected != "" && (!validID(selected) || a.ObjectId == "")) || (req.ObjectId != "" && req.ObjectId != a.ObjectId) ||
		(req.VersionId != "" && selected != "" && !strings.EqualFold(req.VersionId, selected)) {
		fail(w, r, 502, "InternalError")
		return nil
	}
	return a
}

func (g *Gateway) allowRead(w http.ResponseWriter, r *http.Request, user string, a *metadatav1.ResolveObjectAccessResponse) bool {
	if r.URL.Query().Has("versionId") || a.VersionId == "" {
		fail(w, r, 403, "AccessDenied")
		return false
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	result, err := g.permissions.Check(ctx, &authz.CheckRequest{Subject: "user:" + user, Object: "object:" + a.ObjectId, Action: authz.Action_ACTION_READ})
	if err != nil {
		fail(w, r, 503, "ServiceUnavailable")
		return false
	}
	if !result.GetAllowed() {
		fail(w, r, 403, "AccessDenied")
		return false
	}

	return true
}

func validID(s string) bool {
	id, err := uuid.Parse(s)
	return err == nil && id != uuid.Nil && id.String() == s
}

// The signed control route exposes a single relation and permission level.
// No caller-controlled actor, wildcard resource or arbitrary tuple is accepted.
func (g *Gateway) manage(w http.ResponseWriter, r *http.Request, k sigv4.Key) {
	if !validID(k.User) {
		fail(w, r, 403, "AccessDenied")
		return
	}
	path, ok := strings.CutPrefix(r.URL.Path, "/_grask/grants/")
	object, user, _ := strings.Cut(path, "/")
	if !ok || !validID(object) || !validID(user) || r.URL.RawQuery != "" || !emptyPayload(r) {
		fail(w, r, 400, "InvalidRequest")
		return
	}
	a := g.resolve(w, r, &metadatav1.ResolveObjectAccessRequest{ObjectId: object})
	if a == nil {
		return
	}
	if a.OwnerId != k.User || (r.Method == http.MethodPut && a.VersionId == "") {
		fail(w, r, 403, "AccessDenied")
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
