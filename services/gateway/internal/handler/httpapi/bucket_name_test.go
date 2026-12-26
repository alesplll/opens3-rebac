package httpapi

import (
	"strings"
	"testing"
)

func TestBucketNames(t *testing.T) {
	for _, tc := range []struct {
		name  string
		valid bool
	}{
		{"abc", true},
		{"0-1.s3", true},
		{"port.0.example", true},
		{strings.Repeat("a", 63), true},
		{"ab", false},
		{strings.Repeat("a", 64), false},
		{"Bucket", false},
		{"a_b", false},
		{"a/b", false},
		{"a b", false},
		{"aéz", false},
		{"-abc", false},
		{"abc-", false},
		{".abc", false},
		{"abc.", false},
		{"ab..cd", false},
		{"192.168.5.4", false},
		{"010.000.000.001", false},
		{"xn--example", false},
		{"sthree-example", false},
		{"amzn-s3-demo-example", false},
		{"example-s3alias", false},
		{"example--ol-s3", false},
		{"example.mrap", false},
		{"example--x-s3", false},
		{"example--table-s3", false},
		{"example-an", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := validBucketName(tc.name); got != tc.valid {
				t.Fatalf("validBucketName(%q) = %t, want %t", tc.name, got, tc.valid)
			}
		})
	}
}

func TestReservedBucketRoutes(t *testing.T) {
	for _, name := range []string{"healthz", "readyz", "swagger", "objects", "_grask"} {
		if !reservedBucketRoute(name) {
			t.Errorf("reservedBucketRoute(%q) = false", name)
		}
	}
	for _, name := range []string{"healthz-data", "readiness", "swagger-backups", "objects.example", "grask"} {
		if reservedBucketRoute(name) {
			t.Errorf("reservedBucketRoute(%q) = true", name)
		}
	}
}
