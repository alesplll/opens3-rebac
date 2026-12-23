FROM golang:1.24.1-alpine3.21 AS builder

WORKDIR /workspace/

COPY shared/go.mod shared/go.sum ./shared/
COPY services/auth/go.mod services/auth/go.sum ./services/auth/
RUN --mount=type=cache,target=/go/pkg/mod \
    cd services/auth && GOWORK=off go mod download

COPY . .
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    go build -o ./bin/auth-service ./services/auth/cmd/server/main.go

FROM alpine:3.21
WORKDIR /root/
COPY --from=builder /workspace/bin/auth-service .

CMD ["./auth-service"]
