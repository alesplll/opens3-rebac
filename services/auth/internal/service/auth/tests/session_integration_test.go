package tests

import (
	"context"
	"crypto/rand"
	"os"
	"sync"
	"testing"
	"time"

	cache "github.com/alesplll/opens3-rebac/services/auth/internal/client/cache/redis"
	"github.com/alesplll/opens3-rebac/services/auth/internal/config"
	domainerrors "github.com/alesplll/opens3-rebac/services/auth/internal/errors/domain"
	"github.com/alesplll/opens3-rebac/services/auth/internal/model"
	repo "github.com/alesplll/opens3-rebac/services/auth/internal/repository/auth"
	"github.com/alesplll/opens3-rebac/services/auth/internal/service"
	auth "github.com/alesplll/opens3-rebac/services/auth/internal/service/auth"
	"github.com/alesplll/opens3-rebac/services/auth/pkg/mocks"
	"github.com/alesplll/opens3-rebac/shared/pkg/go-kit/logger"
	"github.com/alesplll/opens3-rebac/shared/pkg/go-kit/tokens/jwt"
	"github.com/gojuno/minimock/v3"
	"github.com/gomodule/redigo/redis"
	"github.com/stretchr/testify/require"
)

type fixture struct {
	service.AuthService
	pool          *redis.Pool
	userID, email string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	address := os.Getenv("AUTH_TEST_REDIS_ADDR")
	if address == "" {
		t.Skip("set AUTH_TEST_REDIS_ADDR to run Redis 7.4 integration tests")
	}
	logger.SetNopLogger()
	loadTestConfig(t)
	pool := &redis.Pool{MaxIdle: 5, DialContext: func(ctx context.Context) (redis.Conn, error) {
		return redis.DialContext(ctx, "tcp", address)
	}}
	id := rand.Text()
	users := mocks.NewUserClientMock(minimock.NewController(t))
	users.ValidateCredentialsMock.Return(model.ValidateCredentialsResult{Valid: true, UserID: id}, nil)
	users.ExistsMock.Expect(context.Background(), id).Return(true, nil)
	svc := auth.NewService(users, jwt.NewJWTService(config.AppConfig().JWT), repo.NewRedisRepository(cache.NewClient(pool)))
	t.Cleanup(func() {
		defer pool.Close()
		conn, err := redis.Dial("tcp", address)
		require.NoError(t, err)
		defer conn.Close()
		_, err = conn.Do("DEL", "auth:refresh:v1:"+id)
		require.NoError(t, err)
	})
	return &fixture{svc, pool, id, id + "@example.org"}
}

func (f *fixture) login(t *testing.T) string {
	t.Helper()
	token, err := f.Login(context.Background(), f.email, "password")
	require.NoError(t, err)
	require.NotEmpty(t, token)
	return token
}

func TestRedisConcurrentRotation(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	original := f.login(t)
	independent := f.login(t)
	type result struct {
		token string
		err   error
	}
	const n = 16
	results := make(chan result, n)
	var ready sync.WaitGroup
	ready.Add(n)
	start := make(chan struct{})
	for range n {
		go func() {
			ready.Done()
			<-start
			token, err := f.GetRefreshToken(ctx, original)
			results <- result{token, err}
		}()
	}
	ready.Wait()
	close(start)
	var successes []string
	for range n {
		r := <-results
		if r.err != nil {
			require.ErrorIs(t, r.err, domainerrors.ErrInvalidRefreshToken)
			require.Empty(t, r.token)
		} else {
			successes = append(successes, r.token)
		}
	}
	require.Len(t, successes, 1)
	// Losing requests are replays and revoke the winner's family.
	_, err := f.GetAccessToken(ctx, successes[0])
	require.ErrorIs(t, err, domainerrors.ErrInvalidRefreshToken)
	_, err = f.GetAccessToken(ctx, independent)
	require.NoError(t, err)
}

func TestRedisRotationAndRevocation(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	old := f.login(t)
	other := f.login(t)
	access, err := f.GetAccessToken(ctx, old)
	require.NoError(t, err)
	next, err := f.GetRefreshToken(ctx, old)
	require.NoError(t, err)
	require.NotEqual(t, old, next)
	_, err = f.GetAccessToken(ctx, next)
	require.NoError(t, err)
	_, err = f.GetAccessToken(ctx, old)
	require.ErrorIs(t, err, domainerrors.ErrInvalidRefreshToken)
	_, err = f.GetRefreshToken(ctx, next)
	require.ErrorIs(t, err, domainerrors.ErrInvalidRefreshToken)
	third := f.login(t)
	require.NoError(t, f.Logout(ctx, third))
	_, err = f.GetAccessToken(ctx, third)
	require.ErrorIs(t, err, domainerrors.ErrInvalidRefreshToken)
	fourth := f.login(t)
	require.NoError(t, f.RevokeAll(ctx, other))
	for _, raw := range []string{other, fourth} {
		_, err = f.GetAccessToken(ctx, raw)
		require.ErrorIs(t, err, domainerrors.ErrInvalidRefreshToken)
	}
	require.NoError(t, f.ValidateToken(ctx, access))
}

func TestRedisRefreshDeadline(t *testing.T) {
	t.Setenv("REFRESH_TOKEN_TTL", "3s")
	f := newFixture(t)
	raw := f.login(t)
	_, err := f.GetAccessToken(context.Background(), raw)
	require.NoError(t, err)
	claims, err := jwt.NewJWTService(config.AppConfig().JWT).VerifyRefreshToken(context.Background(), raw)
	require.NoError(t, err)
	conn := f.pool.Get()
	defer conn.Close()
	key := "auth:refresh:v1:" + f.userID
	value, err := redis.String(conn.Do("HGET", key, claims.SessionID))
	require.NoError(t, err)
	require.Len(t, value, 64)
	require.NotContains(t, value, claims.ID)
	expiry, err := redis.Int64s(conn.Do("HEXPIRETIME", key, "FIELDS", 1, claims.SessionID))
	require.NoError(t, err)
	require.Equal(t, []int64{claims.ExpiresAt.Unix()}, expiry)
	require.Eventually(t, func() bool {
		count, err := redis.Int(conn.Do("EXISTS", key))
		return err == nil && count == 0
	}, 5*time.Second, 50*time.Millisecond)
}

func TestRedisOutage(t *testing.T) {
	f := newFixture(t)
	raw := f.login(t)
	require.NoError(t, f.pool.Close())
	ctx := context.Background()
	for _, exchange := range []func(context.Context, string) (string, error){f.GetRefreshToken, f.GetAccessToken} {
		token, err := exchange(ctx, raw)
		require.Empty(t, token)
		require.ErrorIs(t, err, domainerrors.ErrSessionUnavailable)
	}
	require.ErrorIs(t, f.Logout(ctx, raw), domainerrors.ErrSessionUnavailable)
	require.ErrorIs(t, f.RevokeAll(ctx, raw), domainerrors.ErrSessionUnavailable)
}
