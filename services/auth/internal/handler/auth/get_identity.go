package auth

import (
	"context"
	"strings"

	"github.com/alesplll/grask/shared/pkg/go-kit/sys"
	"github.com/alesplll/grask/shared/pkg/go-kit/sys/codes"
	desc "github.com/alesplll/grask/shared/pkg/go/auth/v1"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/types/known/emptypb"
)

func (h *authHandler) GetIdentity(ctx context.Context, _ *emptypb.Empty) (*desc.GetIdentityResponse, error) {
	authorization := metadata.ValueFromIncomingContext(ctx, "authorization")
	if len(authorization) != 1 {
		return nil, sys.NewCommonError("one Bearer authorization header is required", codes.Unauthenticated)
	}

	scheme, token, ok := strings.Cut(authorization[0], " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || token == "" {
		return nil, sys.NewCommonError("Bearer authorization required", codes.Unauthenticated)
	}

	identity, err := h.service.GetIdentity(ctx, token)
	if err != nil {
		return nil, sys.NewCommonError("invalid token", codes.Unauthenticated)
	}

	return &desc.GetIdentityResponse{UserId: identity.UserID, ExpiresAt: identity.ExpiresAt}, nil
}
