package httpapi

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

func TestReadConditionStatus(t *testing.T) {
	modified := time.Date(2026, 12, 26, 13, 30, 0, 900000000, time.UTC)
	sameSecond := modified.Format(http.TimeFormat)
	before := modified.Add(-time.Second).Format(http.TimeFormat)
	after := modified.Add(time.Second).Format(http.TimeFormat)
	tests := []struct {
		name   string
		header http.Header
		want   int
	}{
		{name: "unconditional"},
		{name: "strong match", header: http.Header{"If-Match": {`"abc"`}}},
		{name: "strong mismatch", header: http.Header{"If-Match": {`"other"`}}, want: http.StatusPreconditionFailed},
		{name: "weak tag fails strong comparison", header: http.Header{"If-Match": {`W/"abc"`}}, want: http.StatusPreconditionFailed},
		{name: "wildcard matches existing object", header: http.Header{"If-Match": {"*"}}},
		{name: "comma in opaque tag", header: http.Header{"If-Match": {`"odd,tag", "abc"`}}},
		{name: "weak comparison across header lines", header: http.Header{"If-None-Match": {`"other"`, `W/"abc"`}}, want: http.StatusNotModified},
		{name: "wildcard excludes existing object", header: http.Header{"If-None-Match": {"*"}}, want: http.StatusNotModified},
		{name: "match failure wins", header: http.Header{"If-Match": {`"other"`}, "If-None-Match": {`"abc"`}}, want: http.StatusPreconditionFailed},
		{name: "none-match still applies after match succeeds", header: http.Header{"If-Match": {`"abc"`}, "If-None-Match": {`"abc"`}}, want: http.StatusNotModified},
		{name: "modified since", header: http.Header{"If-Modified-Since": {before}}},
		{name: "not modified within same second", header: http.Header{"If-Modified-Since": {sameSecond}}, want: http.StatusNotModified},
		{name: "unmodified within same second", header: http.Header{"If-Unmodified-Since": {sameSecond}}},
		{name: "modified after limit", header: http.Header{"If-Unmodified-Since": {before}}, want: http.StatusPreconditionFailed},
		{name: "matching tag takes precedence over old date", header: http.Header{"If-Match": {`"abc"`}, "If-Unmodified-Since": {before}}},
		{name: "same tag takes precedence over old date", header: http.Header{"If-None-Match": {`"abc"`}, "If-Modified-Since": {before}}, want: http.StatusNotModified},
		{name: "different tag takes precedence over newer date", header: http.Header{"If-None-Match": {`"other"`}, "If-Modified-Since": {after}}},
		{name: "invalid dates ignored", header: http.Header{"If-Modified-Since": {"invalid"}, "If-Unmodified-Since": {"invalid"}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			for _, method := range []string{http.MethodGet, http.MethodHead} {
				r := httptest.NewRequest(method, "/bucket/key", nil)
				r.Header = tc.header
				if got := readConditionStatus(r, "abc", modified); got != tc.want {
					t.Errorf("%s status = %d, want %d", method, got, tc.want)
				}
			}
		})
	}
}

func TestValidReadOverrides(t *testing.T) {
	tests := []struct {
		name string
		q    url.Values
		want bool
	}{
		{name: "no overrides", q: url.Values{"versionId": {"v"}, "X-Amz-Date": {"date"}}, want: true},
		{name: "media type with parameters", q: url.Values{"response-content-type": {"text/plain; charset=UTF-8"}}, want: true},
		{name: "unknown override", q: url.Values{"response-content-length": {"1"}}},
		{name: "duplicate", q: url.Values{"response-content-type": {"text/plain", "text/html"}}},
		{name: "CRLF", q: url.Values{"response-content-disposition": {"attachment\r\nX-Bad: true"}}},
		{name: "NUL", q: url.Values{"response-expires": {"\x00"}}},
		{name: "DEL", q: url.Values{"response-content-language": {"en\x7f"}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := validReadOverrides(tc.q); got != tc.want {
				t.Errorf("validReadOverrides(%v) = %t, want %t", tc.q, got, tc.want)
			}
		})
	}
}

func TestApplyReadOverrides(t *testing.T) {
	q := url.Values{
		"response-cache-control":       {"private"},
		"response-content-disposition": {`attachment; filename="saved.txt"`},
		"response-content-encoding":    {"gzip"},
		"response-content-language":    {"en"},
		"response-content-type":        {"text/plain"},
		"response-expires":             {"Sat, 26 Dec 2026 13:30:01 GMT"},
		"versionId":                    {"1"},
	}
	h := http.Header{"Content-Type": {"application/octet-stream"}, "Content-Length": {"42"}}
	applyReadOverrides(h, q)
	want := map[string]string{
		"Cache-Control":       "private",
		"Content-Disposition": `attachment; filename="saved.txt"`,
		"Content-Encoding":    "gzip",
		"Content-Language":    "en",
		"Content-Type":        "text/plain",
		"Expires":             "Sat, 26 Dec 2026 13:30:01 GMT",
		"Content-Length":      "42",
	}
	if len(h) != len(want) {
		t.Errorf("unexpected response headers: %v", h)
	}
	for header, value := range want {
		if got := h.Get(header); got != value {
			t.Errorf("%s = %q, want %q", header, got, value)
		}
	}
}
