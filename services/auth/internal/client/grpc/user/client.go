package user

import (
	"context"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/alesplll/opens3-rebac/services/auth/internal/client/grpc"
	"github.com/alesplll/opens3-rebac/services/auth/internal/model"
	user_v1 "github.com/alesplll/opens3-rebac/shared/pkg/go/user/v1"
)

type client struct {
	client user_v1.UserV1Client
}

func NewClient(grpcClient user_v1.UserV1Client) grpc.UserClient {
	return &client{
		client: grpcClient,
	}
}

func (c *client) ValidateCredentials(ctx context.Context, email, password string) (model.ValidateCredentialsResult, error) {
	resp, err := c.client.ValidateCredentials(ctx, &user_v1.ValidateCredentialsRequest{
		Email:    email,
		Password: password,
	})
	if err != nil {
		return model.ValidateCredentialsResult{}, err
	}

	return model.ValidateCredentialsResult{
		Valid:  resp.GetValid(),
		UserID: resp.GetUserId(),
	}, nil
}

func (c *client) Exists(ctx context.Context, id string) (bool, error) {
	response, err := c.client.Get(ctx, &user_v1.GetRequest{Id: id})
	if status.Code(err) == codes.NotFound {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if response.GetUser().GetId() != id {
		return false, status.Error(codes.Internal, "unexpected user identity")
	}
	return true, nil
}
