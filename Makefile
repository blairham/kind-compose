BINARY_NAME := kind-compose
ALIAS_NAME := kcompose
BUILD_DIR := build
VERSION := $(shell git describe --tags --always --dirty 2>/dev/null || echo "dev")
# Where `make install` puts the binary. Set explicitly: under asdf, `go` runs with GOBIN pointing at the
# Go version's own folder, which is not on PATH and disappears on the next Go upgrade.
INSTALL_DIR ?= $(shell go env GOPATH)/bin
LDFLAGS := -ldflags "-X github.com/blairham/kind-compose/command.Version=$(VERSION)"

.PHONY: all build install test fmt vet tidy clean check docs

all: build

build:
	@mkdir -p $(BUILD_DIR)
	go build $(LDFLAGS) -o $(BUILD_DIR)/$(BINARY_NAME) ./cmd/kind-compose
	ln -sf $(BINARY_NAME) $(BUILD_DIR)/$(ALIAS_NAME)

# kcompose is a link to kind-compose; the help names whichever was typed.
install:
	GOBIN=$(INSTALL_DIR) go install $(LDFLAGS) ./cmd/kind-compose
	ln -sf $(BINARY_NAME) $(INSTALL_DIR)/$(ALIAS_NAME)
	@echo "installed $(INSTALL_DIR)/$(BINARY_NAME) and $(INSTALL_DIR)/$(ALIAS_NAME)"

test:
	go test -race ./...

fmt:
	go tool gofumpt -w . 2>/dev/null || gofmt -w .

vet:
	go vet ./...

tidy:
	go mod tidy

# docs/cli.md is the commands' own help; regenerate it after changing a command.
docs:
	UPDATE_CLI_REFERENCE=1 go test ./command -run TestCLIReferenceIsCurrent -count=1

clean:
	rm -rf $(BUILD_DIR) coverage.out coverage.html

# There is no lint target: golangci-lint runs as a pre-commit hook and in CI.
check: vet test
