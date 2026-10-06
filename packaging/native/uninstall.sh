#!/usr/bin/env bash
set -euo pipefail

if [[ $EUID -ne 0 ]]; then
  echo "uninstall.sh must run as root" >&2
  exit 1
fi

systemctl disable --now remoutka.service >/dev/null 2>&1 || true
rm -f /etc/systemd/system/remoutka.service
systemctl daemon-reload
rm -f /usr/local/bin/remoutka

echo "Remoutka service and current binary removed."
echo "State/config and /usr/local/bin/remoutka.previous were preserved."
