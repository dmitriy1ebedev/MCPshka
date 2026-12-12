.PHONY: verify build-matrix

verify:
	@/usr/local/bin/mcpshka verify-production

build-matrix:
	@go run ./cmd/ci-shard build-matrix
