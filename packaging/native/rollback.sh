#!/usr/bin/env bash
set -euo pipefail
umask 077

TARGET="/usr/local/bin/remoutka"
PREVIOUS="/usr/local/bin/remoutka.previous"

if [[ $EUID -ne 0 ]]; then
  echo "rollback.sh must run as root" >&2
  exit 1
fi
if [[ ! -x "$PREVIOUS" ]]; then
  echo "no rollback binary: $PREVIOUS" >&2
  exit 1
fi

"$PREVIOUS" version >/dev/null
current_tmp=""
if [[ -x "$TARGET" ]]; then
  "$TARGET" version >/dev/null
  current_tmp="$(mktemp /usr/local/bin/.remoutka.rollback.XXXXXX)"
  cp -p "$TARGET" "$current_tmp"
  chmod 755 "$current_tmp"
fi

restore_tmp="$(mktemp /usr/local/bin/.remoutka.restore.XXXXXX)"
cp -p "$PREVIOUS" "$restore_tmp"
chmod 755 "$restore_tmp"
"$restore_tmp" version >/dev/null
mv -f "$restore_tmp" "$TARGET"

if ! systemctl restart remoutka.service || ! systemctl --quiet is-active remoutka.service; then
  if [[ -n "$current_tmp" && -x "$current_tmp" ]]; then
    mv -f "$current_tmp" "$TARGET"
    systemctl restart remoutka.service || true
  fi
  echo "rollback target failed health/start check; restored former current binary" >&2
  exit 1
fi

if [[ -n "$current_tmp" && -x "$current_tmp" ]]; then
  mv -f "$current_tmp" "$PREVIOUS"
fi
printf 'rolled back to: %s\n' "$("$TARGET" version)"
