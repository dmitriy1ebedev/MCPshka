#!/bin/sh
# One shard of the MCPshka release suite on a CI runner (GitVerse
# snapshot-contracts.yml, 0.9.8 «шардирование»): shard 0 is the heavy
# internal/mcpserver package (+ race test), shards 1 and 2 split the rest.
# Runs as root in the CI container: prepares Git 2.44+ and tini as on H96,
# then vets and tests unprivileged as user ci.
set -eu
shard=$1
# Debian 11 left deb.debian.org for archive.debian.org (2026): its security
# index still lists packages the pool no longer has (404). The only Go image
# in the Yandex mirror is bullseye, so read bullseye from the archive.
if grep -qs bullseye /etc/os-release; then
  sed -i 's#http://deb.debian.org/debian-security#http://archive.debian.org/debian-security#; s#http://deb.debian.org/debian#http://archive.debian.org/debian#' \
    /etc/apt/sources.list /etc/apt/sources.list.d/*.sources /etc/apt/sources.list.d/*.list 2>/dev/null || true
  echo 'Acquire::Check-Valid-Until "false";' > /etc/apt/apt.conf.d/99archive
fi
apt-get update -qq
apt-get install -y --no-install-recommends tini python3-venv python3-yaml sqlite3 unzip
# Tests run /usr/bin/sleep as on H96; bullseye without usrmerge has /bin/sleep.
[ -e /usr/bin/sleep ] || ln -s /bin/sleep /usr/bin/sleep
# statestore runs /usr/bin/sqlite3 -safe (3.37+) and memory needs 3.38+ SQL;
# bullseye ships 3.34 and the official binary needs glibc 2.34. Build the
# pinned amalgamation (same version as H96) when the image is older.
if ! /usr/bin/sqlite3 -safe :memory: 'select unixepoch(); create virtual table t using fts5(x);' >/dev/null 2>&1; then
  sq_tmp="$(mktemp -d)"
  curl --fail --silent --show-error --location --retry 3 --max-time 120 \
    -o "$sq_tmp/a.zip" https://www.sqlite.org/2024/sqlite-amalgamation-3460100.zip
  echo "77823cb110929c2bcb0f5d48e4833b5c59a8a6e40cdea3936b99e199dbbe5784  $sq_tmp/a.zip" | sha256sum -c -
  unzip -q "$sq_tmp/a.zip" -d "$sq_tmp"
  gcc -O2 -DSQLITE_ENABLE_FTS4 -DSQLITE_ENABLE_FTS5 -DSQLITE_ENABLE_RTREE -DSQLITE_ENABLE_MATH_FUNCTIONS \
    -o /usr/bin/sqlite3 "$sq_tmp/sqlite-amalgamation-3460100/shell.c" \
    "$sq_tmp/sqlite-amalgamation-3460100/sqlite3.c" -lpthread -ldl -lm
  rm -rf "$sq_tmp"
  /usr/bin/sqlite3 -safe :memory: 'select sqlite_version(); create virtual table t using fts5(x);'
fi
# GitVerse runner images currently vary between Git 2.43 and 2.56.
# The sandbox uses --no-lazy-fetch; install pinned upstream Git on older
# images without relying on the intermittently unavailable git-core PPA.
if ! git --no-lazy-fetch version >/dev/null 2>&1; then
  apt-get install -y --no-install-recommends build-essential ca-certificates curl \
    xz-utils zlib1g-dev libssl-dev libcurl4-openssl-dev libexpat1-dev
  git_tmp="$(mktemp -d)"
  trap 'rm -rf "$git_tmp"' EXIT HUP INT TERM
  curl --fail --silent --show-error --location --retry 3 \
    --connect-timeout 10 --max-time 150 \
    https://www.kernel.org/pub/software/scm/git/git-2.47.3.tar.xz \
    -o "$git_tmp/git-2.47.3.tar.xz"
  (cd "$git_tmp" && printf '%s  %s\n' \
    '9c2eb1250781b3e5bfef098572d07fdf132d67e6c065e4307332ade9819a1501' \
    git-2.47.3.tar.xz | sha256sum -c -)
  tar -xJf "$git_tmp/git-2.47.3.tar.xz" -C "$git_tmp"
  (cd "$git_tmp/git-2.47.3" && \
    make -j2 NO_GETTEXT=YesPlease NO_TCLTK=YesPlease NO_PERL=YesPlease \
      NO_PYTHON=YesPlease prefix=/usr all && \
    make NO_GETTEXT=YesPlease NO_TCLTK=YesPlease NO_PERL=YesPlease \
      NO_PYTHON=YesPlease prefix=/usr install)
fi
/usr/bin/git --no-lazy-fetch version >/dev/null || {
  echo "::error::Git 2.44+ unavailable after verified bootstrap"; exit 1; }
id ci >/dev/null 2>&1 || useradd --create-home --uid 10001 ci
chown -R ci:ci "$GITHUB_WORKSPACE"
# Newer runner images (Ubuntu 26.04) keep /home/runner 0750: user ci could
# not reach go.mod and Go reported "no modules specified". The VM is
# disposable, so open only traversal (o+x) on the workspace ancestors.
d="$GITHUB_WORKSPACE"
while [ "$d" != / ]; do d=$(dirname "$d"); chmod o+x "$d"; done
runuser -u ci -- test -r "$GITHUB_WORKSPACE/go.mod" || {
  echo "CI infrastructure: workspace not readable by user ci"; exit 2; }
gobin="$(dirname "$(command -v go)")"
as_ci() { runuser -u ci -- env -i PATH="$gobin:/usr/bin:/bin" HOME=/home/ci LANG=C \
  GOCACHE=/home/ci/.cache/go-build GOMODCACHE=/home/ci/go/pkg/mod GOFLAGS=-mod=readonly "$@"; }
[ "$shard" != prepare ] || exit 0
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
