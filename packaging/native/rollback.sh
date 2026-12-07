#!/usr/bin/env bash
set -euo pipefail

if [[ $# -ne 1 || $EUID -ne 0 ]]; then
  echo "run as root: rollback.sh INSTALLED_VERSION" >&2
  exit 1
fi
exec /usr/local/libexec/mcpshka-broker coordinated-upgrade --version "$1" --rollback
