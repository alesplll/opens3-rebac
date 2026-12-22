package jwt

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type testConfig struct{}

func (testConfig) AccessTokenSecretKey() string          { return "access" }
func (testConfig) RefreshTokenSecretKey() string         { return "refresh" }
func (testConfig) AccessTokenExpiration() time.Duration  { return time.Minute }
func (testConfig) RefreshTokenExpiration() time.Duration { return time.Hour }

type testIdentity string

func (u testIdentity) GetSessionID() string { return string(u) }
func (testIdentity) GetUserID() string      { return "alice" }
func (testIdentity) GetEmail() string       { return "alice@example.org" }

func TestRefreshIdentity(t *testing.T) {
	ctx := context.Background()
	svc := NewJWTService(testConfig{})
	first, err := svc.GenerateRefreshToken(ctx, testIdentity(""))
	require.NoError(t, err)
	a, err := svc.VerifyRefreshToken(ctx, first)
	require.NoError(t, err)
	require.NotEmpty(t, a.ID)
	require.NotEmpty(t, a.SessionID)
	next, err := svc.GenerateRefreshToken(ctx, testIdentity(a.SessionID))
	require.NoError(t, err)
	b, err := svc.VerifyRefreshToken(ctx, next)
	require.NoError(t, err)
	require.Equal(t, a.SessionID, b.SessionID)
	require.NotEqual(t, a.ID, b.ID)
	access, err := svc.GenerateAccessToken(ctx, testIdentity(a.SessionID))
	require.NoError(t, err)
	c, err := svc.VerifyAccessToken(ctx, access)
	require.NoError(t, err)
	require.Empty(t, c.SessionID)
}
