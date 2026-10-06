#!/usr/bin/env bash
set -euo pipefail
umask 077

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
SOURCE_BIN="$ROOT_DIR/bin/remoutka"
TARGET_BIN="/usr/local/bin/remoutka"
PREVIOUS_BIN="/usr/local/bin/remoutka.previous"
UNIT_SOURCE="$ROOT_DIR/packaging/systemd/remoutka.service"
UNIT_TARGET="/etc/systemd/system/remoutka.service"
CONFIG_DIR="/etc/remoutka"
ENV_FILE="$CONFIG_DIR/remoutka.env"

if [[ $EUID -ne 0 ]]; then
  echo "install.sh must run as root" >&2
  exit 1
fi
if [[ ! -x "$SOURCE_BIN" ]]; then
  echo "missing built binary: $SOURCE_BIN" >&2
  exit 1
fi

new_version="$("$SOURCE_BIN" version)"
if [[ "$new_version" != remoutka* ]]; then
  echo "source binary failed version check" >&2
  exit 1
fi

mkdir -p "$CONFIG_DIR"
chmod 700 "$CONFIG_DIR"
if [[ ! -f "$ENV_FILE" ]]; then
  token="$(od -An -N32 -tx1 /dev/urandom | tr -d ' \n')"
  {
    printf 'REMOUTKA_HTTP_ADDR=127.0.0.1:8765\n'
    printf 'REMOUTKA_TOKEN=%s\n' "$token"
    printf 'REMOUTKA_STATE_DIR=/var/lib/remoutka/jobs\n'
    printf 'REMOUTKA_AUDIT_PATH=/var/lib/remoutka/audit.jsonl\n'
  } >"$ENV_FILE"
fi
chmod 600 "$ENV_FILE"

if [[ -x "$TARGET_BIN" ]]; then
  "$TARGET_BIN" version >/dev/null
  prev_tmp="$(mktemp /usr/local/bin/.remoutka.previous.XXXXXX)"
  cp -p "$TARGET_BIN" "$prev_tmp"
  chmod 755 "$prev_tmp"
  mv -f "$prev_tmp" "$PREVIOUS_BIN"
fi

new_tmp="$(mktemp /usr/local/bin/.remoutka.new.XXXXXX)"
install -m 0755 "$SOURCE_BIN" "$new_tmp"
"$new_tmp" version >/dev/null
mv -f "$new_tmp" "$TARGET_BIN"

systemd-analyze verify "$UNIT_SOURCE" >/dev/null
unit_tmp="$(mktemp /etc/systemd/system/.remoutka-unit.XXXXXX)"
install -m 0644 "$UNIT_SOURCE" "$unit_tmp"
mv -f "$unit_tmp" "$UNIT_TARGET"

systemctl daemon-reload
systemctl enable remoutka.service >/dev/null
systemctl restart remoutka.service
systemctl --quiet is-active remoutka.service

installed_version="$("$TARGET_BIN" version)"
printf 'installed: %s\n' "$installed_version"
printf 'listen: 127.0.0.1:8765\n'
printf 'token file: %s (0600)\n' "$ENV_FILE"
