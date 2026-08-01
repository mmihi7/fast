# Build stage
FROM golang:1.22-alpine AS builder
RUN apk add --no-cache gcc musl-dev sqlite-dev
WORKDIR /build
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN go build -ldflags "-s -w" -o fast ./cmd/fast

# Runtime stage
FROM alpine:latest
RUN apk add --no-cache ca-certificates
WORKDIR /app
COPY --from=builder /build/fast /usr/local/bin/fast
RUN mkdir -p /var/lib/fast /etc/fast

# Default config (override with volume mount)
COPY config.json /etc/fast/config.json

EXPOSE 9100 8080
ENTRYPOINT ["fast"]
CMD ["-config", "/etc/fast/config.json"]
