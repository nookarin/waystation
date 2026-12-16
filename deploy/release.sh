#!/usr/bin/env bash
# Build the Waystation image on this machine and push it to ghcr.io (no CI needed).
#
#   bash deploy/release.sh 1.0.0
#
# One-time setup:  docker login ghcr.io
#   user: your GitHub name; password: a personal access token with write:packages.
# Afterwards make the package public in GitHub (Packages > waystation > settings),
# or log the NAS in to ghcr.io.
#
# It runs vet and the Go tests first, then pushes :VERSION and :latest for amd64 and
# arm64. Set PLATFORMS=linux/amd64 to build only for Intel/AMD NAS models.
set -euo pipefail

VERSION="${1:-}"
if [[ ! "$VERSION" =~ ^[0-9]+\.[0-9]+\.[0-9]+([-.][0-9A-Za-z.]+)?$ ]]; then
  echo "usage: bash deploy/release.sh <version>   e.g. 1.0.0" >&2
  exit 1
fi
REGISTRY="${REGISTRY:-ghcr.io/nookarin/waystation}"
PLATFORMS="${PLATFORMS:-linux/amd64,linux/arm64}"

cd "$(dirname "$0")/.."

echo "==> vet and tests"
go vet ./...
go test -count=1 ./...

echo "==> build and push $REGISTRY:$VERSION and :latest ($PLATFORMS)"
docker buildx build -f deploy/Dockerfile \
  --platform "$PLATFORMS" \
  --build-arg "VERSION=$VERSION" \
  -t "$REGISTRY:$VERSION" -t "$REGISTRY:latest" \
  --push .

echo "==> done. On the NAS: pull $REGISTRY:$VERSION (or :latest) in Container Manager."
