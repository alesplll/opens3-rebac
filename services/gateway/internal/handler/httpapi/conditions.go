package httpapi

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// readConditionStatus evaluates preconditions for the object selected for GET or HEAD.
func readConditionStatus(r *http.Request, etag string, modified time.Time) int {
	tag := strconv.Quote(etag)
	// HTTP dates carry second precision.
	modified = modified.Truncate(time.Second)

	if values := r.Header.Values("If-Match"); len(values) > 0 {
		if !readETagMatches(strings.Join(values, ","), tag, false) {
			return http.StatusPreconditionFailed
		}
	} else if since, err := http.ParseTime(r.Header.Get("If-Unmodified-Since")); err == nil &&
		!modified.IsZero() && modified.After(since) {
		return http.StatusPreconditionFailed
	}

	if values := r.Header.Values("If-None-Match"); len(values) > 0 {
		if readETagMatches(strings.Join(values, ","), tag, true) {
			return http.StatusNotModified
		}
	} else if since, err := http.ParseTime(r.Header.Get("If-Modified-Since")); err == nil &&
		!modified.IsZero() && !modified.After(since) {
		return http.StatusNotModified
	}
	return 0
}

func readETagMatches(list, want string, weakComparison bool) bool {
	list = strings.Trim(list, " \t")
	if list == "*" {
		return true
	}

	matched := false
	for list != "" {
		list = strings.TrimLeft(list, ", \t")
		if list == "" {
			break
		}
		weak := strings.HasPrefix(list, "W/")
		if weak {
			list = list[2:]
		}
		if !strings.HasPrefix(list, "\"") {
			return false
		}
		// An opaque tag can contain commas. The closing quote ends the tag.
		end := strings.IndexByte(list[1:], '"')
		if end == -1 {
			return false
		}
		tag := list[:end+2]
		matched = matched || (tag == want && (weakComparison || !weak))
		list = strings.TrimLeft(list[end+2:], " \t")
		if list != "" && list[0] != ',' {
			return false
		}
	}
	return matched
}

var readOverrideHeaders = map[string]string{
	"response-cache-control":       "Cache-Control",
	"response-content-disposition": "Content-Disposition",
	"response-content-encoding":    "Content-Encoding",
	"response-content-language":    "Content-Language",
	"response-content-type":        "Content-Type",
	"response-expires":             "Expires",
}

func validReadOverrides(q url.Values) bool {
	for name, values := range q {
		if !strings.HasPrefix(name, "response-") {
			continue
		}
		if _, ok := readOverrideHeaders[name]; !ok || len(values) != 1 {
			return false
		}
		for _, b := range []byte(values[0]) {
			if (b < ' ' && b != '\t') || b == 0x7f {
				return false
			}
		}
	}
	return true
}

// applyReadOverrides expects validated query values from an authorized GET.
func applyReadOverrides(h http.Header, q url.Values) {
	for name, header := range readOverrideHeaders {
		if values := q[name]; len(values) == 1 {
			h.Set(header, values[0])
		}
	}
}
