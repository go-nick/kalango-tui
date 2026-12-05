BIN     := bin/kalango
VERSION ?= dev
MODULE  := github.com/go-nick/kalango-tui
LDFLAGS := -X $(MODULE)/internal/version.version=$(VERSION)

.DEFAULT_GOAL := help
.PHONY: help build release-build test-release test vet fmt fmt-check clean

help: ## Show this help
	@awk 'BEGIN {FS = ":.*## "} /^[a-zA-Z0-9_-]+:.*## / {printf "  %-14s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

build: ## Build bin/kalango for this machine
	go build -ldflags "$(LDFLAGS)" -o $(BIN) ./cmd/kalango

# No cgo, so the binary doesn't depend on the machine it was built on; no VCS
# stamp and a trimmed build path, so its bytes depend on the source only.
release-build: ## Build bin/kalango_linux_amd64 as released (VERSION=v1.2.3)
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -buildvcs=false \
		-ldflags "-s -w $(LDFLAGS)" -o bin/kalango_linux_amd64 ./cmd/kalango

test-release: release-build ## Check the release binary reports VERSION
	@got=$$(bin/kalango_linux_amd64 --version); \
	if [ "$$got" != "$(VERSION)" ]; then echo "release binary says '$$got', expected '$(VERSION)'"; exit 1; fi; \
	echo "bin/kalango_linux_amd64 reports $(VERSION)"

test: ## Run the tests with the race detector
	go test -race ./...

vet: ## Run go vet
	go vet ./...

fmt: ## Format the code
	gofmt -w .

fmt-check: ## Fail if any file isn't formatted
	@out=$$(gofmt -l .); if [ -n "$$out" ]; then echo "not formatted:"; echo "$$out"; exit 1; fi

clean: ## Remove build output
	rm -rf bin
