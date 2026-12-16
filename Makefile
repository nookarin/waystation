.PHONY: web build test vet fuzz integration docker release clean

VERSION ?= dev
LDFLAGS := -s -w -X main.version=$(VERSION)

# The Departures Board is embedded into waystationd, so build it first.
web:
	cd web/app && npm ci --no-audit --no-fund && npm test && npm run build

build: web
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/waystationd ./cmd/waystationd
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/way ./cmd/way

vet:
	go vet ./...

test:
	go test -count=1 ./...

# Short fuzzing pass over everything that parses untrusted input.
fuzz:
	go test ./internal/tickets -run '^$$' -fuzz FuzzDecode -fuzztime 20s
	go test ./internal/control -run '^$$' -fuzz FuzzEnvelope -fuzztime 20s
	go test ./internal/devices -run '^$$' -fuzz FuzzValidateEndpoints -fuzztime 20s

# Needs root: network namespaces and TUN devices. Runs the Phase 1 acceptance test.
integration:
	sudo -E env "PATH=$$PATH" go test -tags integration -count=1 -v -timeout 300s ./test/integration/

docker:
	docker build -f deploy/Dockerfile --build-arg VERSION=$(VERSION) -t ghcr.io/nookarin/waystation:$(VERSION) .

# Publish the image from this machine (no CI needed). One-time: docker login ghcr.io
# (user: your GitHub name, password: a token with write:packages).
#   make release VERSION=1.0.0
# Pushes ghcr.io/nookarin/waystation:1.0.0 and :latest for amd64 and arm64.
# Set PLATFORMS=linux/amd64 to build only for Intel/AMD NAS models.
REGISTRY ?= ghcr.io/nookarin/waystation
PLATFORMS ?= linux/amd64,linux/arm64
release: vet test
	@test "$(VERSION)" != "dev" || { echo "usage: make release VERSION=1.0.0"; exit 1; }
	docker buildx build -f deploy/Dockerfile --platform $(PLATFORMS) --build-arg VERSION=$(VERSION) \
		-t $(REGISTRY):$(VERSION) -t $(REGISTRY):latest --push .

clean:
	rm -rf bin
