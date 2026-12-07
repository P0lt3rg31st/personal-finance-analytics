PROTOC_VERSION := 36.1
PROTOC_GEN_GO_VERSION := v1.36.11
PROTOC_GEN_GO_GRPC_VERSION := v1.6.0
MODULE := github.com/P0lt3rg31st/personal-finance-analytics

.PHONY: test test-integration test-e2e demo
test:
	go test -race -coverprofile=cover.out ./...

test-integration:
	CGO_ENABLED=1 go test -race -tags integration -count=1 -timeout=3m -v ./...

test-e2e:
	python3 -u scripts/e2e.py

demo:
	python3 -u scripts/e2e.py --demo

.PHONY: generate-proto
generate-proto:
	@test "$$(protoc --version)" = "libprotoc $(PROTOC_VERSION)" || { echo "protoc $(PROTOC_VERSION) is required"; exit 1; }
	@set -eu; \
		bin=$$(mktemp -d); \
		trap 'rm -rf "$$bin"' EXIT; \
		GOBIN="$$bin" go install google.golang.org/protobuf/cmd/protoc-gen-go@$(PROTOC_GEN_GO_VERSION); \
		GOBIN="$$bin" go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@$(PROTOC_GEN_GO_GRPC_VERSION); \
		PATH="$$bin:$$PATH" protoc -I api/proto \
			--go_out=. --go_opt=module=$(MODULE) \
			--go-grpc_out=. --go-grpc_opt=module=$(MODULE) \
			api/proto/auth/v1/auth.proto api/proto/ledger/v1/ledger.proto
