FROM golang:1.24.1-alpine3.21 AS builder

WORKDIR /workspace/

COPY shared/go.mod shared/go.sum ./shared/
COPY services/users/go.mod services/users/go.sum ./services/users/
RUN --mount=type=cache,target=/go/pkg/mod \
    cd services/users && GOWORK=off go mod download

COPY . .
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    go build -o ./bin/users-service ./services/users/cmd/server/main.go

FROM alpine:3.21
WORKDIR /root/
COPY --from=builder /workspace/bin/users-service .

CMD ["./users-service"]
