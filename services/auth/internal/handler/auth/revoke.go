package auth

import (
	"context"

	authv1 "github.com/alesplll/opens3-rebac/shared/pkg/go/auth/v1"
	"google.golang.org/protobuf/types/known/emptypb"
)

func (h *authHandler) Logout(ctx context.Context, req *authv1.RevokeSessionRequest) (*emptypb.Empty, error) {
	if err := h.service.Logout(ctx, req.GetRefreshToken()); err != nil {
		return nil, err
	}
	return &emptypb.Empty{}, nil
}

func (h *authHandler) RevokeAll(ctx context.Context, req *authv1.RevokeSessionRequest) (*emptypb.Empty, error) {
	if err := h.service.RevokeAll(ctx, req.GetRefreshToken()); err != nil {
		return nil, err
	}
	return &emptypb.Empty{}, nil
}
