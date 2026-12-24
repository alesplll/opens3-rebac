// Package sigv4 verifies S3 Authorization headers with the AWS SDK signer.
package sigv4

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	"github.com/google/uuid"
)

const Region = "us-east-1"
const EmptyHash = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

type Key struct {
	ID     string `json:"id"`
	Secret string `json:"secret"`
	User   string `json:"user"`
	Admin  bool   `json:"admin"`
}
type Keys map[string]Key

var idPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{3,128}$`)

func ParseKeys(raw string) (Keys, error) {
	var entries []Key
	invalid := errors.New("invalid GATEWAY_KEYS: expected unique IDs, secrets of at least 32 bytes and canonical user UUIDs")
	if raw == "" {
		return Keys{}, nil
	}
	if json.Unmarshal([]byte(raw), &entries) != nil || len(entries) == 0 {
		return nil, invalid
	}
	keys := Keys{}
	secrets := map[string]bool{}
	for _, k := range entries {
		id, err := uuid.Parse(k.User)
		if secrets[k.Secret] || !idPattern.MatchString(k.ID) || len(k.Secret) < 32 || err != nil || id == uuid.Nil || id.String() != k.User || keys[k.ID].ID != "" {
			return nil, invalid
		}
		secrets[k.Secret] = true
		keys[k.ID] = k
	}
	return keys, nil
}

func (k Key) Sign(r *http.Request, digest string, now time.Time) error {
	r.Header.Set("X-Amz-Content-Sha256", digest)
	cred := aws.Credentials{AccessKeyID: k.ID, SecretAccessKey: k.Secret}
	return v4.NewSigner().SignHTTP(r.Context(), cred, r, digest, "s3", Region, now.UTC(), func(o *v4.SignerOptions) { o.DisableURIPathEscaping = true })
}

var authPattern = regexp.MustCompile(`^AWS4-HMAC-SHA256 Credential=([A-Za-z0-9_-]+)/([0-9]{8})/([^/ ]+)/s3/aws4_request, *SignedHeaders=([a-z0-9;-]+), *Signature=([a-f0-9]{64})$`)

// Authenticate reconstructs the signed request without unsigned transport headers.
// The SDK canonicalizes the escaped S3 path, query and scope. Check the header
// list too: the signer must not silently skip a header claimed by the caller.
func (keys Keys) Authenticate(r *http.Request, now time.Time) (Key, string) {
	return authenticate(r, now, func(id string) (Key, bool) { k, ok := keys[id]; return k, ok })
}

func authenticate(r *http.Request, now time.Time, lookup func(string) (Key, bool)) (Key, string) {
	if len(r.Header.Values("Authorization")) != 1 {
		return Key{}, "AccessDenied"
	}
	match := authPattern.FindStringSubmatch(r.Header.Get("Authorization"))
	if match == nil || match[3] != Region {
		return Key{}, "AuthorizationHeaderMalformed"
	}
	k, ok := lookup(match[1])
	if !ok {
		return Key{}, "InvalidAccessKeyId"
	}
	stamp := r.Header.Get("X-Amz-Date")
	at, err := time.Parse("20060102T150405Z", stamp)
	if err != nil || match[2] != stamp[:8] {
		return Key{}, "AuthorizationHeaderMalformed"
	}
	if delta := now.Sub(at); delta > 15*time.Minute || delta < -15*time.Minute {
		return Key{}, "RequestTimeTooSkewed"
	}
	digest := r.Header.Get("X-Amz-Content-Sha256")
	if len(digest) != 64 {
		return Key{}, "InvalidRequest"
	}
	if _, err := hex.DecodeString(digest); err != nil {
		return Key{}, "InvalidRequest"
	}
	if _, err := url.ParseQuery(r.URL.RawQuery); err != nil {
		return Key{}, "InvalidArgument"
	}
	clone := r.Clone(r.Context())
	clone.Header = make(http.Header)
	clone.ContentLength = 0
	signed := map[string]bool{}
	for _, name := range strings.Split(match[4], ";") {
		if signed[name] || name == "" {
			return Key{}, "SignatureDoesNotMatch"
		}
		signed[name] = true
		switch name {
		case "host":
		case "content-length":
			clone.ContentLength = r.ContentLength
		default:
			values := r.Header.Values(name)
			if len(values) != 1 {
				return Key{}, "SignatureDoesNotMatch"
			}
			clone.Header.Set(name, values[0])
		}
	}
	if !signed["host"] || !signed["x-amz-date"] || !signed["x-amz-content-sha256"] {
		return Key{}, "SignatureDoesNotMatch"
	}
	for name := range r.Header {
		lower := strings.ToLower(name)
		if (strings.HasPrefix(lower, "x-amz-") || lower == "content-type") && !signed[lower] {
			return Key{}, "SignatureDoesNotMatch"
		}
	}
	if k.Sign(clone, digest, at) != nil {
		return Key{}, "SignatureDoesNotMatch"
	}
	expected := authPattern.FindStringSubmatch(clone.Header.Get("Authorization"))
	if expected == nil || expected[4] != match[4] || !hmac.Equal([]byte(expected[5]), []byte(match[5])) {
		return Key{}, "SignatureDoesNotMatch"
	}
	return k, ""
}

var ErrDigest = errors.New("payload SHA-256 mismatch")

type checkedBody struct {
	io.ReadCloser
	digest hash.Hash
	want   string
}

func VerifyBody(body io.ReadCloser, want string) io.ReadCloser {
	return &checkedBody{body, sha256.New(), want}
}

// Storage closes its upload stream only on clean EOF. A mismatch cancels it
// before CloseAndRecv and before a Metadata version can be registered.
func (b *checkedBody) Read(buf []byte) (int, error) {
	n, err := b.ReadCloser.Read(buf)
	b.digest.Write(buf[:n])
	if err == io.EOF && hex.EncodeToString(b.digest.Sum(nil)) != b.want {
		return 0, ErrDigest
	}
	return n, err
}
