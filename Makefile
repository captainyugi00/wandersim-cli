# wandersim-cli build entry points. Recipes only call Go/Python tooling so
# they behave the same in bash, zsh and Git Bash on Windows.

MODULE   := github.com/captainyugi00/wandersim-cli
BIN_DIR  := bin
BINARY   := wandersim
VERSION  ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT   ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
DATE     ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ 2>/dev/null || echo unknown)
LDFLAGS  := -s -w \
	-X $(MODULE)/internal/buildinfo.version=$(VERSION) \
	-X $(MODULE)/internal/buildinfo.commit=$(COMMIT) \
	-X $(MODULE)/internal/buildinfo.date=$(DATE)
PYTHON   ?= python

.PHONY: all build run test race cover bench lint fmt tidy sidecar-test check clean

all: check build

build: ## Build the binary into ./bin
	go build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN_DIR)/$(BINARY)$(shell go env GOEXE) ./cmd/wandersim

run: build ## Build and start the CLI
	./$(BIN_DIR)/$(BINARY)$(shell go env GOEXE)

test: ## Unit tests
	go test ./...

race: ## Unit tests with the race detector
	go test -race ./...

cover: ## Coverage report
	go test -coverprofile=coverage.out ./... && go tool cover -func=coverage.out

bench: ## Resource-budget benchmarks
	go test -run '^$$' -bench . -benchmem ./...

lint: ## Static analysis
	golangci-lint run ./...

fmt: ## Format sources
	golangci-lint fmt ./...

tidy: ## Tidy module files
	go mod tidy

sidecar-test: ## Python sidecar tests
	$(PYTHON) -m pytest -q sidecar

check: lint race ## Everything CI runs for Go

clean:
	go clean ./... && rm -rf $(BIN_DIR) coverage.out
