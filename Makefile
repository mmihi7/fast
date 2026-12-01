.PHONY: all build build-linux build-arm64 build-windows build-darwin test clean install test-tools docker docker-gateway docker-dev

BINARY_NAME=fast
VERSION=$(shell git describe --tags --always --dirty 2>/dev/null || echo "dev")
LDFLAGS=-ldflags "-X main.version=$(VERSION) -s -w"

all: build test-tools

build:
	go build $(LDFLAGS) -o bin/$(BINARY_NAME) ./cmd/fast

build-linux:
	GOOS=linux GOARCH=amd64 go build $(LDFLAGS) -o bin/$(BINARY_NAME)-linux-amd64 ./cmd/fast
	GOOS=linux GOARCH=arm GOARM=7 go build $(LDFLAGS) -o bin/$(BINARY_NAME)-linux-arm ./cmd/fast
	GOOS=linux GOARCH=arm64 go build $(LDFLAGS) -o bin/$(BINARY_NAME)-linux-arm64 ./cmd/fast

build-windows:
	GOOS=windows GOARCH=amd64 go build $(LDFLAGS) -o bin/$(BINARY_NAME)-windows-amd64.exe ./cmd/fast

build-darwin:
	GOOS=darwin GOARCH=arm64 go build $(LDFLAGS) -o bin/$(BINARY_NAME)-darwin-arm64 ./cmd/fast
	GOOS=darwin GOARCH=amd64 go build $(LDFLAGS) -o bin/$(BINARY_NAME)-darwin-amd64 ./cmd/fast

test-tools:
	go build -o bin/mock-printer ./cmd/mock-printer
	go build -o bin/test-sender ./cmd/test-sender
	go build -o bin/mock-cloud ./cmd/mock-cloud

test:
	go test -v ./...

clean:
	rm -rf bin/

install: build
	cp bin/$(BINARY_NAME) /usr/local/bin/
	cp fast.service /etc/systemd/system/
	mkdir -p /etc/fast
	mkdir -p /var/lib/fast
	useradd -r -s /bin/false fast 2>/dev/null || true
	chown -R fast:fast /var/lib/fast
	systemctl daemon-reload

# Containers. The venue path stays the native binary; these are the gateway and
# relay shapes (see README "Deployment shapes").
docker:
	docker build --build-arg VERSION=$(VERSION) -t docket:$(VERSION) .

docker-gateway:
	docker compose --profile gateway up -d --build

docker-dev:
	docker compose --profile dev up --build -d

docker-down:
	docker compose --profile dev --profile gateway --profile standalone down
