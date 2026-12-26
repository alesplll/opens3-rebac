package httpapi

import (
	"math"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseReadRange(t *testing.T) {
	tests := []struct {
		name           string
		value          string
		size           int64
		offset, length int64
		status         int
	}{
		{"absent", "", 10, 0, 10, http.StatusOK},
		{"empty object without range", "", 0, 0, 0, http.StatusOK},
		{"closed", "bytes=2-5", 10, 2, 4, http.StatusPartialContent},
		{"single byte", "bytes=0-0", 10, 0, 1, http.StatusPartialContent},
		{"open ended", "bytes=6-", 10, 6, 4, http.StatusPartialContent},
		{"suffix", "bytes=-3", 10, 7, 3, http.StatusPartialContent},
		{"large suffix", "bytes=-30", 10, 0, 10, http.StatusPartialContent},
		{"large end", "bytes=2-50", 10, 2, 8, http.StatusPartialContent},
		{"huge suffix", "bytes=-99999999999999999999", 10, 0, 10, http.StatusPartialContent},
		{"huge end", "bytes=2-99999999999999999999", 10, 2, 8, http.StatusPartialContent},
		{"huge start", "bytes=99999999999999999999-", 10, 0, 0, http.StatusRequestedRangeNotSatisfiable},
		{"int64 limit", "bytes=9223372036854775806-9223372036854775807", math.MaxInt64, math.MaxInt64 - 1, 1, http.StatusPartialContent},
		{"case and padding", " BYTES=02-005\t", 10, 2, 4, http.StatusPartialContent},
		{"starts after object", "bytes=10-", 10, 0, 0, http.StatusRequestedRangeNotSatisfiable},
		{"zero suffix", "bytes=-00", 10, 0, 0, http.StatusRequestedRangeNotSatisfiable},
		{"empty object", "bytes=0-0", 0, 0, 0, http.StatusRequestedRangeNotSatisfiable},
		{"reversed", "bytes=5-2", 10, 0, 0, http.StatusBadRequest},
		{"reversed large bounds", "bytes=99999999999999999999-99999999999999999998", 10, 0, 0, http.StatusBadRequest},
		{"multiple", "bytes=0-1,4-5", 10, 0, 0, http.StatusBadRequest},
		{"unknown unit", "items=0-1", 10, 0, 0, http.StatusBadRequest},
		{"missing dash", "bytes=0", 10, 0, 0, http.StatusBadRequest},
		{"missing bounds", "bytes=-", 10, 0, 0, http.StatusBadRequest},
		{"invalid number", "bytes=+1-3", 10, 0, 0, http.StatusBadRequest},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			offset, length, status := parseReadRange(test.value, test.size)
			require.Equal(t, test.status, status)
			require.Equal(t, test.offset, offset)
			require.Equal(t, test.length, length)
		})
	}
}
