package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alesplll/grask/services/gateway/internal/sigv4"
	"github.com/alesplll/grask/services/gateway/internal/testkit"
	"github.com/stretchr/testify/require"
)

// METADATA_RPC_TIMEOUT must bound every Metadata call made for an ordinary request that has no deadline.
func TestMetadataTimeoutThroughHTTP(t *testing.T) {
	tests := []struct{ name, operation, method string }{
		{name: "ResolveObjectAccess", operation: "ResolveObjectAccess", method: http.MethodPut},
		{name: "CreateObjectVersion", operation: testkit.OpCreateObjectVersion, method: http.MethodPut},
		{name: "GetObjectMeta", operation: testkit.OpGetObjectMeta, method: http.MethodGet},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			upstream := testkit.New()
			upstream.OwnerID = "88fee56a-11de-4e31-b528-2ac5d13c8603"
			upstream.Seed("key", []byte("existing"))
			released := make(chan struct{})
			upstream.OnMetadata = func(ctx context.Context, operation string) error {
				if operation != tt.operation {
					return nil
				}
				<-ctx.Done()
				close(released)
				return ctx.Err()
			}
			address := upstream.ListenTCP(t)
			key := sigv4.Key{ID: "test", Secret: strings.Repeat("x", 32), Admin: true, User: "88fee56a-11de-4e31-b528-2ac5d13c8603"}
			raw, err := json.Marshal([]sigv4.Key{key})
			require.NoError(t, err)
			a := newTestApp(t, map[string]string{
				"GATEWAY_KEYS":         string(raw),
				"METADATA_GRPC_ADDR":   address,
				"STORAGE_GRPC_ADDR":    address,
				"METADATA_RPC_TIMEOUT": "200ms",
			})
			server := httptest.NewServer(a.httpServer.Handler)
			t.Cleanup(server.Close)
			client := server.Client()
			client.Timeout = 3 * time.Second

			data := ""
			if tt.method == http.MethodPut {
				data = "data"
			}
			request, err := http.NewRequest(tt.method, server.URL+"/objects/"+testkit.Bucket+"/key", strings.NewReader(data))
			require.NoError(t, err)
			require.NoError(t, key.Sign(request, fmt.Sprintf("%x", sha256.Sum256([]byte(data))), time.Now()))
			start := time.Now()
			response, err := client.Do(request)
			require.NoError(t, err)
			defer response.Body.Close()
			require.Equal(t, http.StatusGatewayTimeout, response.StatusCode)
			require.Less(t, time.Since(start), 2*time.Second)
			select {
			case <-released:
			case <-time.After(time.Second):
				t.Fatal("Metadata handler survived its RPC deadline")
			}
		})
	}
}
