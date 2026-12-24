package sigv4

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestSessionLifetime(t *testing.T) {
	now := time.Unix(1800000000, 0)
	sessions := NewSessions()
	authenticate := func(s Session, at time.Time) string {
		r := httptest.NewRequest("GET", "/test/key", nil)
		require.NoError(t, s.Sign(r, EmptyHash, at))
		key, problem := sessions.Authenticate(r, nil, at)
		if problem == "" {
			require.Equal(t, s.Key, key)
			require.False(t, key.Admin)
		}
		return problem
	}
	const rejected = "InvalidAccessKeyId"
	_, ok := sessions.Issue(vectorUser, now.Unix(), now)
	require.False(t, ok)
	first, ok := sessions.Issue(vectorUser, now.Unix()+60, now)
	require.True(t, ok)
	require.Empty(t, authenticate(first, now))
	second, ok := sessions.Issue(vectorUser, now.Unix()+60, now)
	require.True(t, ok)
	require.Equal(t, rejected, authenticate(first, now))
	other, ok := sessions.Issue("other", now.Unix()+60, now)
	require.True(t, ok)
	sessions.Revoke(vectorUser)
	require.Equal(t, rejected, authenticate(second, now))
	require.Empty(t, authenticate(other, now))
	require.Equal(t, rejected, authenticate(other, now.Add(time.Minute)))
}
