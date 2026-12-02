# Contributing to MCPlexor

Thanks for your interest in contributing to MCPlexor!

## Prerequisites

- Go 1.26+ (see `go.mod`)

## Local Development

```bash
# Build with OAuth support (recommended)
make build

# Build without OAuth support
make build-no-oauth

# Run vet and tests (both default and OAuth build tags)
go vet ./...
go vet -tags=mcp_go_client_oauth ./...
go test -v -race ./...
go test -v -race -tags=mcp_go_client_oauth ./...
```

## Pull Request Process

1. Fork the repository and create a feature branch from `main`.
2. Make your changes and add/update tests where applicable.
3. Ensure `go fmt ./...`, `go vet`, `go test`, and `go build` pass for both default and `-tags=mcp_go_client_oauth` builds.
4. Open a pull request against `main` describing the motivation and changes.
5. All pull requests require passing CI checks and approval from a maintainer before merging.
