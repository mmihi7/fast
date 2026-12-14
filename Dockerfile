# syntax=docker/dockerfile:1
#
# Docket — capture agent image.
#
# Two deployment shapes use this one image:
#   * store gateway (supermarket, many tills): capture-only TCP listener
#   * single-venue agent on Linux
#
# Venue Windows tills use the native binary, not this image: Docker Desktop needs
# WSL2/Hyper-V and cannot pass through USB/serial devices. See README.

FROM golang:1.22-alpine AS builder
RUN apk add --no-cache tzdata ca-certificates
WORKDIR /build
COPY go.mod go.sum ./
RUN go mod download
COPY . .

ARG VERSION=dev
# CGO off is the whole point: modernc.org/sqlite is pure Go, so the binary is
# static and the image needs no libc.
RUN CGO_ENABLED=0 go build -trimpath \
      -ldflags "-s -w -X main.version=${VERSION}" \
      -o /out/docket ./cmd/fast \
 && mkdir -p /out/data

FROM gcr.io/distroless/static-debian12:nonroot

COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=builder /usr/share/zoneinfo /usr/share/zoneinfo
COPY --from=builder --chown=nonroot:nonroot /out/docket /usr/local/bin/docket
# Pre-create /data owned by the runtime user so named volumes inherit the owner.
COPY --from=builder --chown=nonroot:nonroot /out/data /data

WORKDIR /data
USER nonroot:nonroot

# Config comes from the environment (DOCKET_*). A config file is optional and is
# only used when one is mounted at /data/config.json.
ENV DOCKET_CONFIG=/data/config.json \
    DOCKET_DB_PATH=/data/docket.db

EXPOSE 9100 8080 3000
VOLUME ["/data"]

# Distroless has no shell or curl, so the binary probes itself.
HEALTHCHECK --interval=30s --timeout=5s --start-period=15s --retries=3 \
  CMD ["/usr/local/bin/docket", "-healthcheck", "-admin", "127.0.0.1:8080"]

ENTRYPOINT ["/usr/local/bin/docket"]
CMD ["-config", "/data/config.json", "-admin", "0.0.0.0:8080", "-gui", "0.0.0.0:3000"]
