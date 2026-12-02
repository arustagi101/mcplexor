# Contributing to MCPlexor

Thanks for your interest in contributing to MCPlexor!

## Prerequisites

- Go 1.26+ (see `go.mod`)

## Local Development

```bash
# Build
make build

# Check formatting, vet, and tests
go fmt ./...
go vet ./...
go test -v -race ./...
```

## Pull Request Process

1. Fork the repository and create a feature branch from `main`.
2. Make your changes and add/update tests where applicable.
3. Ensure `gofmt`, `go vet ./...`, `go test -race ./...`, and `go build ./...` pass.
4. Open a pull request against `main` describing the motivation and changes.
5. All pull requests require passing CI checks and approval from a maintainer before merging.
