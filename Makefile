# lazymake build tasks. Requires Go (see go.mod).

BIN     := bin/lazymake
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: build run install dist release tap test check clean

##@ Build
build: ## Build bin/lazymake
	go build -ldflags "$(LDFLAGS)" -o $(BIN) ./cmd/lazymake

run: build ## Build and open lazymake on this Makefile
	./$(BIN)

install: ## Install lazymake into $(go env GOPATH)/bin
	go install -ldflags "$(LDFLAGS)" ./cmd/lazymake

dist: ## Build the release archives in dist/ (a pushed v* tag does this on GitHub)
	scripts/dist.sh $(VERSION)

release: ## Publish a release from this computer: make release VERSION=v0.1.0
	scripts/release.sh $(VERSION)

tap: ## Point the Homebrew tap at a published release: make tap VERSION=v0.1.0
	scripts/tap.sh $(VERSION)

clean: ## Remove build output
	rm -rf bin dist

##@ Quality
test: ## Run all tests with the race detector
	go test -race ./...

check: ## Formatting, vet and tests
	@test -z "$$(gofmt -l .)" || (echo "gofmt needed:"; gofmt -l .; exit 1)
	go vet ./...
	go test -race ./...
