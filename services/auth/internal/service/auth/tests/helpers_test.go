package tests

import (
	"testing"
	"time"

	"github.com/alesplll/opens3-rebac/services/auth/internal/model"
	"github.com/alesplll/opens3-rebac/shared/pkg/go-kit/tokens"
	"github.com/golang-jwt/jwt/v5"

	"github.com/alesplll/opens3-rebac/shared/pkg/go-kit/sys/validate"
	"github.com/stretchr/testify/require"
)

func requireValidationError(t *testing.T, err error) {
	t.Helper()

	require.Error(t, err)
	require.True(t, validate.IsValidationError(err))
}

func refreshClaims(uid, email, id string) *tokens.UserClaims {
	return &tokens.UserClaims{RegisteredClaims: jwt.RegisteredClaims{ID: id, ExpiresAt: jwt.NewNumericDate(time.Unix(2000000000, 0))}, UserId: uid, Email: email, SessionID: "family"}
}

func expectedSession(uid, id string) model.Session {
	return model.Session{UserID: uid, Family: "family", TokenID: id, ExpiresAt: 2000000000}
}
