LOCAL_BIN=$(CURDIR)/bin
GO_PROTO_OUT=$(CURDIR)/shared/pkg/go
PY_PROTO_OUT=$(CURDIR)/shared/pkg/py
PYTHON?=python3
PY_PROTO_DEPS=$(LOCAL_BIN)/python

# ── Dependencies ───────────────────────────────────────────────────────────────

install-deps:
	mkdir -p $(LOCAL_BIN)
	GOBIN=$(LOCAL_BIN) go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.11
	GOBIN=$(LOCAL_BIN) go install -mod=mod google.golang.org/grpc/cmd/protoc-gen-go-grpc@v1.6.1
	$(PYTHON) -m pip install --upgrade --target "$(PY_PROTO_DEPS)" grpcio-tools==1.74.0

# ── Proto generation ───────────────────────────────────────────────────────────

generate: generate-go generate-py

generate-all: generate
generate-all-go: generate-go
generate-all-py: generate-py

generate-go: generate-user-go generate-auth-go generate-storage-go generate-metadata-go generate-authz-go generate-quota-go

generate-py: generate-user-py generate-auth-py generate-storage-py generate-metadata-py generate-authz-py generate-quota-py

generate-user-go:
	mkdir -p $(GO_PROTO_OUT)/user/v1
	protoc \
		--proto_path shared/api/user/v1 \
		--go_out=$(GO_PROTO_OUT)/user/v1 --go_opt=paths=source_relative \
		--plugin=protoc-gen-go=$(LOCAL_BIN)/protoc-gen-go \
		--go-grpc_out=$(GO_PROTO_OUT)/user/v1 --go-grpc_opt=paths=source_relative \
		--plugin=protoc-gen-go-grpc=$(LOCAL_BIN)/protoc-gen-go-grpc \
		shared/api/user/v1/user.proto

generate-auth-go:
	mkdir -p $(GO_PROTO_OUT)/auth/v1
	protoc \
		--proto_path shared/api/auth/v1 \
		--go_out=$(GO_PROTO_OUT)/auth/v1 --go_opt=paths=source_relative \
		--plugin=protoc-gen-go=$(LOCAL_BIN)/protoc-gen-go \
		--go-grpc_out=$(GO_PROTO_OUT)/auth/v1 --go-grpc_opt=paths=source_relative \
		--plugin=protoc-gen-go-grpc=$(LOCAL_BIN)/protoc-gen-go-grpc \
		shared/api/auth/v1/auth.proto

generate-storage-go:
	mkdir -p $(GO_PROTO_OUT)/storage/v1
	protoc \
		--proto_path shared/api/storage/v1 \
		--go_out=$(GO_PROTO_OUT)/storage/v1 --go_opt=paths=source_relative \
		--plugin=protoc-gen-go=$(LOCAL_BIN)/protoc-gen-go \
		--go-grpc_out=$(GO_PROTO_OUT)/storage/v1 --go-grpc_opt=paths=source_relative \
		--plugin=protoc-gen-go-grpc=$(LOCAL_BIN)/protoc-gen-go-grpc \
		shared/api/storage/v1/storage.proto

generate-authz-go:
	mkdir -p $(GO_PROTO_OUT)/authz/v1
	protoc \
		--proto_path shared/api/authz/v1 \
		--go_out=$(GO_PROTO_OUT)/authz/v1 --go_opt=paths=source_relative \
		--plugin=protoc-gen-go=$(LOCAL_BIN)/protoc-gen-go \
		--go-grpc_out=$(GO_PROTO_OUT)/authz/v1 --go-grpc_opt=paths=source_relative \
		--plugin=protoc-gen-go-grpc=$(LOCAL_BIN)/protoc-gen-go-grpc \
		shared/api/authz/v1/authz.proto

generate-metadata-go:
	mkdir -p $(GO_PROTO_OUT)/metadata/v1
	protoc \
		--proto_path shared/api/metadata/v1 \
		--go_out=$(GO_PROTO_OUT)/metadata/v1 --go_opt=paths=source_relative \
		--plugin=protoc-gen-go=$(LOCAL_BIN)/protoc-gen-go \
		--go-grpc_out=$(GO_PROTO_OUT)/metadata/v1 --go-grpc_opt=paths=source_relative \
		--plugin=protoc-gen-go-grpc=$(LOCAL_BIN)/protoc-gen-go-grpc \
		shared/api/metadata/v1/metadata.proto shared/api/metadata/v1/upload.proto

generate-user-py:
	mkdir -p $(PY_PROTO_OUT)/user/v1
	PYTHONPATH="$(PY_PROTO_DEPS)" $(PYTHON) -m grpc_tools.protoc \
		--proto_path=shared/api/user/v1 \
		--python_out=$(PY_PROTO_OUT)/user/v1 \
		--grpc_python_out=$(PY_PROTO_OUT)/user/v1 \
		shared/api/user/v1/user.proto
	touch shared/__init__.py shared/pkg/__init__.py $(PY_PROTO_OUT)/__init__.py $(PY_PROTO_OUT)/user/__init__.py $(PY_PROTO_OUT)/user/v1/__init__.py
	perl -0pi -e 's/^import user_pb2 as user__pb2/from . import user_pb2 as user__pb2/m' $(PY_PROTO_OUT)/user/v1/user_pb2_grpc.py

generate-auth-py:
	mkdir -p $(PY_PROTO_OUT)/auth/v1
	PYTHONPATH="$(PY_PROTO_DEPS)" $(PYTHON) -m grpc_tools.protoc \
		--proto_path=shared/api/auth/v1 \
		--python_out=$(PY_PROTO_OUT)/auth/v1 \
		--grpc_python_out=$(PY_PROTO_OUT)/auth/v1 \
		shared/api/auth/v1/auth.proto
	touch shared/__init__.py shared/pkg/__init__.py $(PY_PROTO_OUT)/__init__.py $(PY_PROTO_OUT)/auth/__init__.py $(PY_PROTO_OUT)/auth/v1/__init__.py
	perl -0pi -e 's/^import auth_pb2 as auth__pb2/from . import auth_pb2 as auth__pb2/m' $(PY_PROTO_OUT)/auth/v1/auth_pb2_grpc.py

generate-storage-py:
	mkdir -p $(PY_PROTO_OUT)/storage/v1
	PYTHONPATH="$(PY_PROTO_DEPS)" $(PYTHON) -m grpc_tools.protoc \
		--proto_path=shared/api/storage/v1 \
		--python_out=$(PY_PROTO_OUT)/storage/v1 \
		--grpc_python_out=$(PY_PROTO_OUT)/storage/v1 \
		shared/api/storage/v1/storage.proto
	touch shared/__init__.py shared/pkg/__init__.py $(PY_PROTO_OUT)/__init__.py $(PY_PROTO_OUT)/storage/__init__.py $(PY_PROTO_OUT)/storage/v1/__init__.py
	perl -0pi -e 's/^import storage_pb2 as storage__pb2/from . import storage_pb2 as storage__pb2/m' $(PY_PROTO_OUT)/storage/v1/storage_pb2_grpc.py

generate-metadata-py:
	mkdir -p $(PY_PROTO_OUT)/metadata/v1
	PYTHONPATH="$(PY_PROTO_DEPS)" $(PYTHON) -m grpc_tools.protoc \
		--proto_path=shared/api/metadata/v1 \
		--python_out=$(PY_PROTO_OUT)/metadata/v1 \
		--grpc_python_out=$(PY_PROTO_OUT)/metadata/v1 \
		shared/api/metadata/v1/metadata.proto shared/api/metadata/v1/upload.proto
	touch shared/__init__.py shared/pkg/__init__.py $(PY_PROTO_OUT)/__init__.py $(PY_PROTO_OUT)/metadata/__init__.py $(PY_PROTO_OUT)/metadata/v1/__init__.py
	perl -0pi -e 's/^import metadata_pb2 as metadata__pb2/from . import metadata_pb2 as metadata__pb2/m' $(PY_PROTO_OUT)/metadata/v1/metadata_pb2_grpc.py
	perl -0pi -e 's/^import upload_pb2 as upload__pb2/from . import upload_pb2 as upload__pb2/m' $(PY_PROTO_OUT)/metadata/v1/upload_pb2_grpc.py

generate-authz-py:
	mkdir -p $(PY_PROTO_OUT)/authz/v1
	PYTHONPATH="$(PY_PROTO_DEPS)" $(PYTHON) -m grpc_tools.protoc \
		--proto_path=shared/api/authz/v1 \
		--python_out=$(PY_PROTO_OUT)/authz/v1 \
		--grpc_python_out=$(PY_PROTO_OUT)/authz/v1 \
		shared/api/authz/v1/authz.proto
	touch shared/__init__.py shared/pkg/__init__.py $(PY_PROTO_OUT)/__init__.py $(PY_PROTO_OUT)/authz/__init__.py $(PY_PROTO_OUT)/authz/v1/__init__.py
	perl -0pi -e 's/^import authz_pb2 as authz__pb2/from . import authz_pb2 as authz__pb2/m' $(PY_PROTO_OUT)/authz/v1/authz_pb2_grpc.py

generate-quota-go:
	mkdir -p $(GO_PROTO_OUT)/quota/v1
	protoc \
		--proto_path shared/api/quota/v1 \
		--go_out=$(GO_PROTO_OUT)/quota/v1 --go_opt=paths=source_relative \
		--plugin=protoc-gen-go=$(LOCAL_BIN)/protoc-gen-go \
		--go-grpc_out=$(GO_PROTO_OUT)/quota/v1 --go-grpc_opt=paths=source_relative \
		--plugin=protoc-gen-go-grpc=$(LOCAL_BIN)/protoc-gen-go-grpc \
		shared/api/quota/v1/quota.proto

generate-quota-py:
	mkdir -p $(PY_PROTO_OUT)/quota/v1
	PYTHONPATH="$(PY_PROTO_DEPS)" $(PYTHON) -m grpc_tools.protoc \
		--proto_path=shared/api/quota/v1 \
		--python_out=$(PY_PROTO_OUT)/quota/v1 \
		--grpc_python_out=$(PY_PROTO_OUT)/quota/v1 \
		shared/api/quota/v1/quota.proto
	touch shared/__init__.py shared/pkg/__init__.py $(PY_PROTO_OUT)/__init__.py $(PY_PROTO_OUT)/quota/__init__.py $(PY_PROTO_OUT)/quota/v1/__init__.py
	perl -0pi -e 's/^import quota_pb2 as quota__pb2/from . import quota_pb2 as quota__pb2/m' $(PY_PROTO_OUT)/quota/v1/quota_pb2_grpc.py

# ── Tests ──────────────────────────────────────────────────────────────────────

test-users:
	go test ./services/users/... -count=1

test-storage:
	go test ./services/storage/... -count=1

# Requires the running Gateway MVP stack; creates a unique smoke bucket.
.PHONY: test-gateway smoke-gateway smoke-gateway-local
smoke-gateway:
	go run ./services/gateway/cmd/smoke

smoke-gateway-local: up-gateway
	$(MAKE) smoke-gateway

test-gateway:
	cd services/gateway && go test ./... -count=1

test-users-service:
	go test ./services/users/internal/service/user/tests -count=1

test-metadata-integration:
	cd services/metadata && go test -p 1 -tags=integration ./internal/repository/bucket/tests ./internal/repository/object/tests -count=1

test-metadata-integration-local: up-e2e
	cd services/metadata && go test -p 1 -tags=integration ./internal/repository/bucket/tests ./internal/repository/object/tests -count=1

# ── Docker ─────────────────────────────────────────────────────────────────────

# Operator credentials are generated once and never printed.
.PHONY: gateway-keys
gateway-keys: .gateway.env .auth.local.env

.gateway.env .auth.local.env:
	$(PYTHON) services/gateway/local_keys.py $@

up-services: gateway-keys
	docker compose --profile services up -d

up-gateway: gateway-keys
	docker compose --profile services up --build -d gateway metadata storage quota authz storage-cleanup authz-cleanup authz-invalidator

up-e2e:
	docker compose --env-file e2e/.env --profile e2e up -d --wait --force-recreate postgres-metadata-e2e

down-e2e:
	docker compose --env-file e2e/.env --profile e2e stop postgres-metadata-e2e
	docker compose --env-file e2e/.env --profile e2e rm -f postgres-metadata-e2e

up-observability:
	docker compose --profile observability up -d

up-all: gateway-keys
	docker compose --profile services --profile observability up -d

down:
	docker compose --profile "*" down

down-volumes:
	docker compose --profile "*" down -v

rebuild:
	docker compose --profile services build --no-cache
	docker compose --profile services up -d
