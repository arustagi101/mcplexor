.PHONY: format build test vet clean deps release

format:
	go fmt ./...

# Build binary
build:
	go build -o mcplexor .

# Run tests with race detector
test:
	go test -race ./...

# Run go vet
vet:
	go vet ./...

# Clean build artifacts
clean:
	rm -f mcplexor

# Install dependencies
deps:
	go mod download
	go mod tidy

# Build for release
release: vet test
	go build -ldflags="-s -w" -o mcplexor .
