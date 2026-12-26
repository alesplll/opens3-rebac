package httpapi

import (
	"cmp"
	"net/http"
	"strconv"
	"strings"
)

// parseReadRange resolves a single byte range against the object size.
func parseReadRange(value string, size int64) (offset, length int64, status int) {
	if value == "" {
		return 0, size, http.StatusOK
	}

	unit, bounds, ok := strings.Cut(strings.Trim(value, " \t"), "=")
	if !ok || !strings.EqualFold(unit, "bytes") {
		return 0, 0, http.StatusBadRequest
	}
	start, end, ok := strings.Cut(bounds, "-")
	if !ok || (start == "" && end == "") || !decimalDigits(start) || !decimalDigits(end) {
		return 0, 0, http.StatusBadRequest
	}
	if start != "" && end != "" && compareDecimals(start, end) > 0 {
		return 0, 0, http.StatusBadRequest
	}

	if size == 0 {
		return 0, 0, http.StatusRequestedRangeNotSatisfiable
	}
	if start == "" {
		switch {
		case compareDecimals(end, "0") == 0:
			return 0, 0, http.StatusRequestedRangeNotSatisfiable
		case compareDecimals(end, strconv.FormatInt(size, 10)) >= 0:
			return 0, size, http.StatusPartialContent
		default:
			length, _ = strconv.ParseInt(end, 10, 64)
			return size - length, length, http.StatusPartialContent
		}
	}

	if compareDecimals(start, strconv.FormatInt(size, 10)) >= 0 {
		return 0, 0, http.StatusRequestedRangeNotSatisfiable
	}
	offset, _ = strconv.ParseInt(start, 10, 64)
	last := size - 1
	if end != "" && compareDecimals(end, strconv.FormatInt(last, 10)) < 0 {
		last, _ = strconv.ParseInt(end, 10, 64)
	}
	return offset, last - offset + 1, http.StatusPartialContent
}

func decimalDigits(value string) bool {
	for _, digit := range value {
		if digit < '0' || digit > '9' {
			return false
		}
	}
	return true
}

// Comparing decimal strings before conversion handles values larger than int64.
func compareDecimals(a, b string) int {
	a = strings.TrimLeft(a, "0")
	b = strings.TrimLeft(b, "0")
	if result := cmp.Compare(len(a), len(b)); result != 0 {
		return result
	}
	return strings.Compare(a, b)
}
