# MCPshka 0.27.4

The rest of the 07.12 audit: an agent delivers a project file and moves
binaries without base64 through the chat or a shell outside MCPshka.

- **storage_upload file=** takes a file from the allowed roots, for example
  a built `.shortcut` in a project. The server seals it into the owner's
  inbox (SHA-256, in chunks, retried by key) and uploads it through the
  broker. Give exactly one of file, artifact_id or document (MCP-280, A-4).
- **fs_copy** copies one regular file, binary too, up to 4 MiB, inside the
  allowed roots: between worktrees or into a project. It returns the
  SHA-256 and follows the fs_write rules: lease, idle project,
  expected_sha256 to replace, no symlinks.
- **project_test packages=** in a project without go.mod takes Python test
  files (`tests/test_export.py`). It uses pytest when the project has
  pytest markers, otherwise unittest; `run` is the -k filter (A-11).
- **memory_recall** works with `query` alone; `text` is optional.
- Storage source resolution moved from mcpserver to
  `internal/tools/storagetools`; the archlint cap of mcpserver is 7264.

## Rollback to 0.27.3

```sh
/usr/local/libexec/mcpshka-broker coordinated-upgrade --version 0.27.4 --rollback --expected-previous 0.27.3
```
