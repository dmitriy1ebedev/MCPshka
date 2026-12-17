#!/bin/sh
# A disposable pull runner must not execute jobs with the provider's root UID.
set -eu
set +x
umask 077

if [ "${1:-}" = --worker ]; then
  shift
  [ "$(id -u)" -ne 0 ] || { echo "Refusing to start a privileged pull runner" >&2; exit 1; }
  cd "$1"
  name="$2"
  # Do not inherit cache locations owned by the CI bootstrap user.
  export GOCACHE="$PWD/go-cache" GOMODCACHE="$PWD/go-mod"
  go env GOVERSION >/dev/null
  echo "::add-mask::$MCPSHKA_RUNNER_TOKEN"
  curl -fsSL "$MCPSHKA_RUNNER_URL/runner/download/linux-$(go env GOARCH)" -o "$PWD/mcpshka-runner"
  chmod 700 "$PWD/mcpshka-runner"
  exec "$PWD/mcpshka-runner" --url "$MCPSHKA_RUNNER_URL" --name "$name-$RUN_ID" \
    --conf "$PWD/key.json" --idle-exit 3
fi

scratch="$(mktemp -d /tmp/mcpshka-pull.XXXXXX)"
trap 'rm -rf -- "$scratch"' EXIT
cp "$0" "$scratch/bootstrap.sh"
if [ "$(id -u)" -eq 0 ]; then
  user=mcpshka-ci
  id "$user" >/dev/null 2>&1 || useradd --create-home --shell /bin/sh "$user"
  chown "$user" "$scratch" "$scratch/bootstrap.sh"
  runuser -u "$user" -- /bin/sh "$scratch/bootstrap.sh" --worker "$scratch" "$1"
else
  /bin/sh "$scratch/bootstrap.sh" --worker "$scratch" "$1"
fi
