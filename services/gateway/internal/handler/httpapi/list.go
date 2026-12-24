package httpapi

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/xml"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	meta "github.com/alesplll/grask/shared/pkg/go/metadata/v1"
)

type listResult struct {
	XMLName               xml.Name `xml:"http://s3.amazonaws.com/doc/2006-03-01/ ListBucketResult"`
	Name                  string
	Prefix                string
	MaxKeys               int
	KeyCount              int
	EncodingType          string `xml:",omitempty"`
	IsTruncated           bool
	ContinuationToken     string `xml:",omitempty"`
	NextContinuationToken string `xml:",omitempty"`
	Contents              []listedObject
}

type listedObject struct {
	Key          string
	LastModified string
	ETag         string
	Size         int64
	StorageClass string
}

func parseList(r *http.Request) (listResult, bool) {
	bucket := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/"), "/")
	q := r.URL.Query()
	if bucket == "" || len(bucket) > 63 || strings.ContainsAny(bucket, "/\x00") || !utf8.ValidString(bucket) || q.Get("list-type") != "2" {
		return listResult{}, false
	}
	out := listResult{
		Name: bucket, MaxKeys: 1000, Prefix: q.Get("prefix"),
		EncodingType: q.Get("encoding-type"), ContinuationToken: q.Get("continuation-token"),
	}
	for name, values := range q {
		if len(values) != 1 {
			return listResult{}, false
		}
		switch name {
		case "list-type", "x-id":
		case "prefix":
			if len(out.Prefix) > 1024 || !utf8.ValidString(out.Prefix) || strings.ContainsRune(out.Prefix, 0) {
				return listResult{}, false
			}
		case "max-keys":
			n, err := strconv.ParseUint(values[0], 10, 32)
			if err != nil || n > 1000 {
				return listResult{}, false
			}
			out.MaxKeys = int(n)
		case "encoding-type":
			if out.EncodingType != "url" {
				return listResult{}, false
			}
		case "continuation-token":
			if out.ContinuationToken == "" || len(out.ContinuationToken) > 1500 || strings.ContainsAny(out.ContinuationToken, "\r\n") {
				return listResult{}, false
			}
		default:
			return listResult{}, false
		}
	}
	return out, true
}

// The last key alone is not a public cursor. Bind it to the authorized
// bucket generation and literal prefix. Keys and prefixes cannot contain NUL.
func (g *Gateway) cursorMAC(req *meta.ListObjectsRequest, last string) []byte {
	mac := hmac.New(sha256.New, g.cursorKey)
	mac.Write([]byte(strings.Join([]string{req.BucketName, req.BucketId, req.OwnerId, req.Prefix, last}, "\x00")))
	return mac.Sum(nil)
}

// ListObjectsV2 godoc
// @Summary List current objects in a bucket owned by the SigV4 user
// @Tags objects
// @Produce xml
// @Param bucket path string true "Bucket name"
// @Param list-type query int true "ListObjectsV2" Enums(2)
// @Param prefix query string false "Literal key prefix"
// @Param max-keys query int false "Maximum number of keys" minimum(0) maximum(1000) default(1000)
// @Param continuation-token query string false "NextContinuationToken from the preceding page"
// @Param encoding-type query string false "Encode keys and prefix" Enums(url)
// @Success 200 {string} string "ListBucketResult XML"
// @Failure 400 {string} string "InvalidArgument"
// @Failure 403 {string} string "AccessDenied"
// @Failure 404 {string} string "NoSuchBucket"
// @Router /{bucket} [get]
func (g *Gateway) listObjects(w http.ResponseWriter, r *http.Request, user string) {
	out, ok := parseList(r)
	if !ok {
		fail(w, r, 400, "InvalidArgument")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	bucket, err := g.catalog.HeadBucket(ctx, &meta.HeadBucketRequest{BucketName: out.Name})
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	if !bucket.GetExists() {
		fail(w, r, 404, "NoSuchBucket")
		return
	}
	if !validID(user) || bucket.OwnerId != user {
		fail(w, r, 403, "AccessDenied")
		return
	}
	if !validID(bucket.BucketId) {
		fail(w, r, 502, "InternalError")
		return
	}
	req := &meta.ListObjectsRequest{
		BucketName: out.Name, BucketId: bucket.BucketId, OwnerId: user,
		Prefix: out.Prefix, MaxKeys: int32(out.MaxKeys),
	}
	if out.ContinuationToken != "" {
		raw, err := base64.RawURLEncoding.Strict().DecodeString(out.ContinuationToken)
		if err != nil || len(raw) <= sha256.Size || !hmac.Equal(raw[:sha256.Size], g.cursorMAC(req, string(raw[sha256.Size:]))) {
			fail(w, r, 400, "InvalidArgument")
			return
		}
		req.ContinuationToken = string(raw[sha256.Size:])
	}
	if out.MaxKeys > 0 {
		page, err := g.catalog.ListObjects(ctx, req)
		if err != nil {
			writeServiceError(w, r, err)
			return
		}
		// Older Metadata servers ignore the owner/generation fields. Fail closed.
		if page.GetBucketId() != req.BucketId || len(page.Objects) > out.MaxKeys || page.IsTruncated != (page.NextContinuationToken != "") {
			fail(w, r, 502, "InternalError")
			return
		}
		out.IsTruncated = page.IsTruncated
		if page.IsTruncated {
			last := page.NextContinuationToken
			out.NextContinuationToken = base64.RawURLEncoding.EncodeToString(append(g.cursorMAC(req, last), last...))
		}
		for _, o := range page.Objects {
			out.Contents = append(out.Contents, listedObject{
				Key:          out.encode(o.GetKey()),
				LastModified: time.UnixMilli(o.GetLastModified()).UTC().Format("2006-01-02T15:04:05.000Z"),
				ETag:         strconv.Quote(o.GetEtag()), Size: o.GetSizeBytes(), StorageClass: "STANDARD",
			})
		}
	}
	out.KeyCount = len(out.Contents)
	out.Prefix = out.encode(out.Prefix)
	w.Header().Set("Content-Type", "application/xml")
	_ = xml.NewEncoder(w).Encode(out)
}

func (l *listResult) encode(value string) string {
	if l.EncodingType == "url" {
		return strings.ReplaceAll(url.QueryEscape(value), "+", "%20")
	}
	return value
}
