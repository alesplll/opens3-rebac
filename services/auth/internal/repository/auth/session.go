package auth

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"fmt"

	"github.com/alesplll/opens3-rebac/services/auth/internal/model"
	"github.com/alesplll/opens3-rebac/shared/pkg/go-kit/logger"
)

//go:embed session.lua
var sessionScript string

func sessionKey(userID string) string { return "auth:refresh:v1:" + userID }

func (r *redisRepository) ApplySession(ctx context.Context, change model.SessionChange) (bool, error) {
	cur, next := change.Current, change.Next
	if cur.UserID == "" || cur.Family == "" || cur.TokenID == "" {
		return false, nil
	}
	if change.Action == model.Rotate && (next.UserID != cur.UserID || next.Family != cur.Family || next.TokenID == "" || next.TokenID == cur.TokenID) {
		return false, nil
	}
	result, err := r.client.Eval(ctx, sessionScript, sessionKey(cur.UserID), string(change.Action), cur.Family,
		fmt.Sprintf("%x", sha256.Sum256([]byte(cur.TokenID))), cur.ExpiresAt,
		fmt.Sprintf("%x", sha256.Sum256([]byte(next.TokenID))), next.ExpiresAt)
	if err != nil {
		return false, err
	}
	if result == -1 {
		logger.Warn(ctx, "refresh replay detected, session revoked")
	}
	return result == 1, nil
}

func (r *redisRepository) RevokeUser(ctx context.Context, userID string) error {
	return r.client.Del(ctx, sessionKey(userID))
}
