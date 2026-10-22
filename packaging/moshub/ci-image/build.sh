#!/bin/bash
# Build the offline MosHub CI image for amd64 and arm64 and push it to the
# project registry; prints the digest to pin in .gitlab-ci.yml.
set -euo pipefail
cd "$(dirname "$0")/../../.."
IMAGE=registry-hub.mos.ru/lda6994/mcpshka/ci
TAG=go1.26-$(sha256sum go.sum | cut -c1-12)
ctx=$(mktemp -d); trap 'rm -rf "$ctx"' EXIT
cp go.mod go.sum packaging/moshub/ci-image/Dockerfile "$ctx/"
docker buildx build --platform linux/amd64,linux/arm64 -t "$IMAGE:$TAG" --push "$ctx"
docker buildx imagetools inspect "$IMAGE:$TAG" --format '{{.Manifest.Digest}}' | sed "s|^|$IMAGE@|"
