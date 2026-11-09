#!/bin/sh
# One shard of the MCPshka release suite on a CI runner (GitVerse
# snapshot-contracts.yml, 0.9.8 «шардирование»): shard 0 is the heavy
# internal/mcpserver package (+ race test), shards 1 and 2 split the rest.
# Runs as root in the CI container: prepares Git 2.44+ and tini as on H96,
# then vets and tests unprivileged as user ci.
set -eu
shard=$1
apt-get update -qq
apt-get install -y --no-install-recommends software-properties-common tini python3-venv
# Launchpad is flaky from the runner (SSL EOF, run 1927464): retry, then
# fail here by name instead of deep in the executor tests.
for i in 1 2 3; do
  timeout 120 add-apt-repository -y ppa:git-core/ppa && break
  echo "::warning::git-core PPA unreachable (attempt $i)"; sleep $((10 * i))
done
apt-get update -qq && apt-get install -y --no-install-recommends git
git --no-lazy-fetch version >/dev/null || {
  echo "::error::Git 2.44+ (--no-lazy-fetch) unavailable on this runner: CI environment, not a code failure; rerun"; exit 1; }
id ci >/dev/null 2>&1 || useradd --create-home --uid 10001 ci
chown -R ci:ci "$GITHUB_WORKSPACE"
gobin="$(dirname "$(command -v go)")"
as_ci() { runuser -u ci -- env -i PATH="$gobin:/usr/bin:/bin" HOME=/home/ci LANG=C \
  GOCACHE=/home/ci/.cache/go-build GOMODCACHE=/home/ci/go/pkg/mod GOFLAGS=-mod=readonly "$@"; }
all=$(as_ci go list ./...)
heavy=mcpshka/internal/mcpserver
case $shard in
  0) pkgs=$heavy ;;
  1|2) pkgs=$(printf '%s\n' "$all" | grep -vx "$heavy" | awk -v s="$shard" 'NR % 2 == s - 1') ;;
  *) echo "shard must be 0, 1 or 2"; exit 2 ;;
esac
# shellcheck disable=SC2086
as_ci go vet $pkgs
# shellcheck disable=SC2086
as_ci /usr/bin/tini -s -g -- go test -p 2 -count=1 $pkgs
if [ "$shard" = 0 ]; then
  as_ci /usr/bin/tini -s -g -- go test -race -p 1 -count=1 -run 'TestDynamic' ./internal/mcpserver
fi
