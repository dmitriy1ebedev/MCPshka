#!/bin/bash
# Build the offline MosHub CI image and push it to the project registry;
# prints the digest to set as the MosHub CI variable MOSHUB_CI_IMAGE.
# Runs in GitVerse CI (.gitverse/workflows/moshub-ci-image.yml); MosHub
# runners are x86, so PLATFORMS defaults to linux/amd64.
set -euo pipefail
cd "$(dirname "$0")/../../.."
IMAGE=registry-hub.mos.ru/lda6994/mcpshka/ci
TAG=go1.26-$(sha256sum go.sum | cut -c1-12)
ctx=$(mktemp -d); trap 'rm -rf "$ctx"' EXIT
cp go.mod go.sum packaging/moshub/ci-image/Dockerfile "$ctx/"
docker buildx build --platform "${PLATFORMS:-linux/amd64}" -t "$IMAGE:$TAG" --push "$ctx"
docker buildx imagetools inspect "$IMAGE:$TAG" --format '{{.Manifest.Digest}}' | sed "s|^|$IMAGE@|"
