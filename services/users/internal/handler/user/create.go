package user

import (
	"context"

	conventer "github.com/alesplll/grask/services/users/internal/conventer/user"
	desc "github.com/alesplll/grask/shared/pkg/go/user/v1"
)

func (h *handler) Create(ctx context.Context, req *desc.CreateRequest) (*desc.CreateResponse, error) {
	userID, err := h.service.Create(ctx, conventer.FromProtoToModelUserInfo(req.GetUserInfo()), req.GetPassword(), req.GetPasswordConfirm())
	if err != nil {
		return nil, err
	}

	return &desc.CreateResponse{
		Id: userID,
	}, nil
}
