#!/usr/bin/env bash
set -euo pipefail
umask 077

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
SOURCE_BIN="$ROOT_DIR/bin/mspshka"
TARGET_BIN="/usr/local/bin/mspshka"
PREVIOUS_BIN="/usr/local/bin/mspshka.previous"
UNIT_SOURCE="$ROOT_DIR/packaging/systemd/mspshka.service"
UNIT_TARGET="/etc/systemd/system/mspshka.service"
CONFIG_DIR="/etc/mspshka"
ENV_FILE="$CONFIG_DIR/mspshka.env"

if [[ $EUID -ne 0 ]]; then
  echo "install.sh must run as root" >&2
  exit 1
fi
if [[ ! -x "$SOURCE_BIN" ]]; then
  echo "missing built binary: $SOURCE_BIN" >&2
  exit 1
fi

new_version="$("$SOURCE_BIN" version)"
if [[ "$new_version" != mspshka* ]]; then
  echo "source binary failed version check" >&2
  exit 1
fi

mkdir -p "$CONFIG_DIR"
chmod 700 "$CONFIG_DIR"
if [[ ! -f "$ENV_FILE" ]]; then
  token="$(od -An -N32 -tx1 /dev/urandom | tr -d ' \n')"
  {
    printf 'MSPSHKA_HTTP_ADDR=127.0.0.1:8765\n'
    printf 'MSPSHKA_TOKEN=%s\n' "$token"
    printf 'MSPSHKA_STATE_DIR=/var/lib/mspshka/jobs\n'
    printf 'MSPSHKA_AUDIT_PATH=/var/lib/mspshka/audit.jsonl\n'
  } >"$ENV_FILE"
fi
chmod 600 "$ENV_FILE"

if [[ -x "$TARGET_BIN" ]]; then
  "$TARGET_BIN" version >/dev/null
  prev_tmp="$(mktemp /usr/local/bin/.mspshka.previous.XXXXXX)"
  cp -p "$TARGET_BIN" "$prev_tmp"
  chmod 755 "$prev_tmp"
  mv -f "$prev_tmp" "$PREVIOUS_BIN"
fi

new_tmp="$(mktemp /usr/local/bin/.mspshka.new.XXXXXX)"
install -m 0755 "$SOURCE_BIN" "$new_tmp"
"$new_tmp" version >/dev/null
mv -f "$new_tmp" "$TARGET_BIN"

systemd-analyze verify "$UNIT_SOURCE" >/dev/null
unit_tmp="$(mktemp /etc/systemd/system/.mspshka-unit.XXXXXX)"
install -m 0644 "$UNIT_SOURCE" "$unit_tmp"
mv -f "$unit_tmp" "$UNIT_TARGET"

systemctl daemon-reload
systemctl enable mspshka.service >/dev/null
systemctl restart mspshka.service
systemctl --quiet is-active mspshka.service

installed_version="$("$TARGET_BIN" version)"
printf 'installed: %s\n' "$installed_version"
printf 'listen: 127.0.0.1:8765\n'
printf 'token file: %s (0600)\n' "$ENV_FILE"
