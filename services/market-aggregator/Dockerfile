# Build stage
FROM golang:1.22-alpine AS builder

WORKDIR /app

# Copy go mod files first for layer caching
COPY go.mod go.sum ./
RUN go mod download

# Copy source code
COPY . .

# Build the binary
RUN CGO_ENABLED=0 GOOS=linux go build -o /equinox ./cmd/server

# Runtime stage — minimal image
FROM alpine:3.19

RUN apk --no-cache add ca-certificates

WORKDIR /app

# Copy binary and data
COPY --from=builder /equinox .
COPY --from=builder /app/data ./data

EXPOSE 8080

ENV PORT=8080

ENTRYPOINT ["./equinox"]
