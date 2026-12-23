package sigv4

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const (
	vectorSecret = "0123456789abcdef0123456789abcdef"
	vectorDigest = "3b9c358f36f0a31b6ad3e14f309c7cf198ac9246e8316f9ce543d5b19ac02b80"
	vectorUser   = "0c225afc-c4b7-4ebe-9f06-3d5fc65d223f"
	vectorAuth   = "AWS4-HMAC-SHA256 Credential=example/20250101/us-east-1/s3/aws4_request, SignedHeaders=content-type;host;x-amz-content-sha256;x-amz-date, Signature=3e00605d46ccb5c65685bb07bd8476312f54b63d9167fc7de39dc560261886d4"
)

func TestAuthenticate(t *testing.T) {
	signedAt := time.Date(2025, time.January, 1, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name   string
		change func(*http.Request)
		secret string
		skew   time.Duration
		want   string
	}{
		{name: "botocore S3 signature"},
		{name: "changed path", change: func(r *http.Request) { r.URL.Path += "a" }, want: "SignatureDoesNotMatch"},
		{name: "changed host", change: func(r *http.Request) { r.Host = "localhost:8081" }, want: "SignatureDoesNotMatch"},
		{name: "changed date", change: func(r *http.Request) { r.Header.Set("X-Amz-Date", "20250101T000100Z") }, want: "SignatureDoesNotMatch"},
		{name: "date outside skew", skew: 15*time.Minute + time.Second, want: "RequestTimeTooSkewed"},
		{name: "changed query", change: func(r *http.Request) { r.URL.RawQuery = "versionId=other" }, want: "SignatureDoesNotMatch"},
		{name: "changed content type", change: func(r *http.Request) { r.Header.Set("Content-Type", "application/json") }, want: "SignatureDoesNotMatch"},
		{name: "different secret", secret: strings.Repeat("a", 32), want: "SignatureDoesNotMatch"},
		{name: "duplicate signed header", change: func(r *http.Request) { r.Header.Add("Content-Type", "text/plain") }, want: "SignatureDoesNotMatch"},
		{name: "duplicate authorization", change: func(r *http.Request) { r.Header.Add("Authorization", vectorAuth) }, want: "AccessDenied"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPut, "http://localhost:8080/photos/a%20b%2Bc?versionId=test", strings.NewReader("file"))
			r.Header.Set("Content-Type", "text/plain")
			r.Header.Set("X-Amz-Date", "20250101T000000Z")
			r.Header.Set("X-Amz-Content-Sha256", vectorDigest)
			r.Header.Set("Authorization", vectorAuth)
			if tc.change != nil {
				tc.change(r)
			}
			key := Key{ID: "example", Secret: vectorSecret, User: vectorUser}
			if tc.secret != "" {
				key.Secret = tc.secret
			}
			gotKey, gotCode := (Keys{key.ID: key}).Authenticate(r, signedAt.Add(tc.skew))
			if gotCode != tc.want {
				t.Fatalf("Authenticate error code = %q, want %q", gotCode, tc.want)
			}
			if gotCode == "" && gotKey != key {
				t.Fatal("Authenticate returned the wrong key")
			}
		})
	}
}

func TestVerifyBody(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		want error
	}{
		{name: "matching digest", body: "file"},
		{name: "digest mismatch", body: "fill", want: ErrDigest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := VerifyBody(io.NopCloser(strings.NewReader(tc.body)), vectorDigest)
			defer body.Close()
			got, err := io.ReadAll(body)
			if !errors.Is(err, tc.want) {
				t.Fatalf("ReadAll error = %v, want %v", err, tc.want)
			}
			if err == nil && string(got) != tc.body {
				t.Fatalf("ReadAll body = %q, want %q", got, tc.body)
			}
		})
	}
}

func TestParseKeys(t *testing.T) {
	entry := `{"id":"example","secret":"` + vectorSecret + `","user":"` + vectorUser + `","admin":true}`
	for _, tc := range []struct {
		name  string
		raw   string
		valid bool
	}{
		{name: "unset", valid: true},
		{name: "valid key", raw: "[" + entry + "]", valid: true},
		{name: "invalid JSON", raw: "["},
		{name: "duplicate ID", raw: "[" + entry + "," + entry + "]"},
		{name: "duplicate secret", raw: "[" + entry + "," + strings.Replace(entry, "example", "other", 1) + "]"},
		{name: "invalid ID", raw: "[" + strings.Replace(entry, "example", "bad/id", 1) + "]"},
		{name: "short secret", raw: "[" + strings.Replace(entry, vectorSecret, "short", 1) + "]"},
		{name: "invalid user", raw: "[" + strings.Replace(entry, vectorUser, "invalid", 1) + "]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			keys, err := ParseKeys(tc.raw)
			if (err == nil) != tc.valid {
				t.Fatalf("ParseKeys error = %v, want success %t", err, tc.valid)
			}
			if tc.valid && tc.raw != "" {
				want := Key{ID: "example", Secret: vectorSecret, User: vectorUser, Admin: true}
				if len(keys) != 1 || keys[want.ID] != want {
					t.Fatal("ParseKeys returned unexpected keys")
				}
			}
		})
	}
}
