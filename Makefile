.PHONY: build build-no-oauth test vet clean

format:
	go fmt ./...

# Build with OAuth support (default, recommended)
build:
	go build -tags=mcp_go_client_oauth -o mcplexor .

# Build without OAuth support
build-no-oauth:
	go build -o mcplexor .

# Run tests
test:
	go test ./...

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

# Build for release (with OAuth)
release: vet test
	go build -tags=mcp_go_client_oauth -ldflags="-s -w" -o mcplexor .
