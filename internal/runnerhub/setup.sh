#!/bin/sh
# First registration: curl -fsSL @ORIGIN@/runner/setup | sh -s TOKEN
# Rerun without TOKEN to use the existing credential.
set -eu
umask 077
U='@ORIGIN@'
D=$HOME
for d in /workspaces "$HOME/workspace"; do
  if [ -d "$d" ] && [ -w "$d" ]; then D=$d; break; fi
done
D=$D/.mcpshka-runner
mkdir -p "$D" "$D/keeper"
echo '*' >"$D/.gitignore"
[ -f "$D/key.json" ] || [ ! -f "$HOME/.mcpshka-runner.json" ] || cp "$HOME/.mcpshka-runner.json" "$D/key.json"
printf '%s\n' "$U" >"$D/origin"
start=$(mktemp "$D/.start.XXXXXX")
trap 'rm -f "$start"' EXIT
cat >"$start" <<'START'
#!/bin/sh
set -eu
umask 077
D=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
# Workspaces saved before 29.11 open keeper/ and run ../start from it: keep
# the folder so their auto task still finds its cwd (GigaIDE 02.12).
mkdir -p "$D/keeper"
U=$(cat "$D/origin")
case "$(uname -s):$(uname -m)" in
  Linux:x86_64|Linux:amd64) arch=amd64 ;;
  Linux:aarch64|Linux:arm64) arch=arm64 ;;
  *) echo "MCPshka runner requires Linux amd64 or arm64" >&2; exit 1 ;;
esac
tmp=$(mktemp "$D/.runner.XXXXXX")
trap 'rm -f "$tmp"' EXIT
etag=
attempt=1
while :; do
    if headers=$(curl -fsSL --connect-timeout 10 --speed-limit 1024 --speed-time 30 \
        -C - -H "If-Range: $etag" -D - -o "$tmp" "$U/runner/download/linux-$arch"); then
        break
    else
        status=$?
    fi
    [ "$attempt" -lt 5 ] || exit "$status"
    attempt=$((attempt + 1))
    # A full response to If-Range means the executable changed or ranges are unsupported.
    case "$status" in
        33) : >"$tmp"; etag= ;;
        18|28|56)
            response_etag=$(printf '%s\n' "$headers" | awk 'tolower($1) == "etag:" { gsub(/\r/, "", $2); value=$2 } END { print value }')
            if [ -z "$etag" ]; then etag=$response_etag; fi
            ;;
    esac
    sleep 1
done
chmod 700 "$tmp"
mv "$tmp" "$D/runner"
# Cloud IDE images ship git < 2.44 (GigaIDE: 2.34): protected-git tests need
# a newer one. It installs in the background with a time limit and is used from
# the next start: a slow mirror must never keep the runner offline (07.12).
gitok() { "$1" version 2>/dev/null | awk '{ split($3, v, "."); ok = v[1] > 2 || (v[1] == 2 && v[2] >= 44) } END { exit !ok }'; }
if gitok "$D/git/bin/git"; then
    PATH="$D/git/bin:$PATH"; export PATH
elif ! gitok git; then
    m=linux-64; [ "$arch" = arm64 ] && m=linux-aarch64
    (
        curl -fsSL --connect-timeout 10 --max-time 120 -o "$D/micromamba" "https://github.com/mamba-org/micromamba-releases/releases/latest/download/micromamba-$m" &&
            chmod 700 "$D/micromamba" &&
            timeout 600 "$D/micromamba" create -y -q -r "$D/mamba" -p "$D/git.new" -c conda-forge git &&
            gitok "$D/git.new/bin/git" && mv "$D/git.new" "$D/git"
    ) >>"$D/log" 2>&1 </dev/null &
fi
nohup "$D/runner" --url "$U" --conf "$D/key.json" "$@" >>"$D/log" 2>&1 &
START
chmod 700 "$start"
mv "$start" "$D/start"
if [ "${1:-}" = --start ]; then
  exec sh "$D/start"
fi
rc=$HOME/.bashrc
grep -qs '.mcpshka-runner/start' "$rc" || echo "sh '$D/start' >/dev/null 2>&1" >>"$rc"
if [ -n "${1:-}" ]; then sh "$D/start" --token "$1"; else sh "$D/start"; fi

# The folder-open task starts the runner when no terminal is restored.
# The workspace folder is the runner directory itself: an empty keeper/
# folder did not survive a GigaIDE restart and the task had no cwd (29.11).
cat >"$D/keeper.code-workspace" <<'WORKSPACE'
{
  "folders": [{"path": "."}],
  "settings": {"task.allowAutomaticTasks": "on"},
  "tasks": {"version": "2.0.0", "tasks": [{
    "label": "MCPshka pull runner",
    "type": "process",
    "command": "/bin/sh",
    "args": ["${workspaceFolder}/start"],
    "problemMatcher": [],
    "runOptions": {"runOn": "folderOpen"},
    "presentation": {"reveal": "silent", "panel": "dedicated"}
  }]}
}
WORKSPACE
# The space opens its default folder, not the keeper workspace: put the same
# folder-open task there, so opening the space is enough (0.27.0 R-9). Files
# of the owner's own are never overwritten.
W=$(dirname "$D")
mkdir -p "$W/.vscode"
if [ ! -f "$W/.vscode/tasks.json" ] || grep -qs 'MCPshka pull runner' "$W/.vscode/tasks.json"; then
  cat >"$W/.vscode/tasks.json" <<TASKS
{"version": "2.0.0", "tasks": [{
  "label": "MCPshka pull runner",
  "type": "process",
  "command": "/bin/sh",
  "args": ["$D/start"],
  "problemMatcher": [],
  "runOptions": {"runOn": "folderOpen"},
  "presentation": {"reveal": "silent", "panel": "dedicated"}
}]}
TASKS
  auto=$W
fi
[ -f "$W/.vscode/settings.json" ] || echo '{"task.allowAutomaticTasks": "on"}' >"$W/.vscode/settings.json"
for u in "$HOME/.local/share/code-server/User" "$HOME/.vscode-server/data/Machine"; do
  if [ -d "$(dirname "$u")" ] && [ ! -f "$u/settings.json" ]; then
    mkdir -p "$u" && echo '{"task.allowAutomaticTasks": "on"}' >"$u/settings.json"
  fi
done
if [ -n "${auto:-}" ]; then
  echo "Автозапуск: раннер стартует при открытии пространства ($W)"
else
  echo "Автозапуск IDE: откройте $D/keeper.code-workspace и разрешите автоматические задачи"
fi
echo "Журнал раннера: $D/log"
