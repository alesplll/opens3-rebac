package user

import (
	"context"

	"github.com/alesplll/grask/shared/pkg/go-kit/contextx/ipctx"
	desc "github.com/alesplll/grask/shared/pkg/go/user/v1"
	"google.golang.org/protobuf/types/known/emptypb"
)

func (h *handler) UpdatePassword(ctx context.Context, req *desc.UpdatePasswordRequest) (*emptypb.Empty, error) {
	ctx = ipctx.InjectIp(ctx)
	return &emptypb.Empty{}, h.service.UpdatePassword(ctx, req.GetUserId(), req.GetPassword(), req.GetPasswordConfirm())
}
