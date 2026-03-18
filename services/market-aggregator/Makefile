.PHONY: run build test docker docker-run clean

# Run locally
run:
	go run ./cmd/server

# Build binary
build:
	go build -o bin/equinox ./cmd/server

# Run tests
test:
	go test ./... -v

# Run tests with coverage
test-cover:
	go test ./... -cover -coverprofile=coverage.out
	go tool cover -html=coverage.out -o coverage.html

# Build Docker image
docker:
	docker build -t equinox .

# Run Docker container
docker-run: docker
	docker run -p 8080:8080 equinox

# Clean build artifacts
clean:
	rm -rf bin/ coverage.out coverage.html
