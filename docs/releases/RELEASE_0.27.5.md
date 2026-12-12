# MCPshka 0.27.5

Live check of 0.27.4: `storage_upload file=` got QUOTA_EXHAUSTED.
32 completed artifacts from October and November held the whole inbox,
and completed artifacts were never freed.

- **Artifact inbox**: when a new upload begins, completed artifacts of any
  owner older than 7 days are freed (ReadyRetention), along with the
  owner's expired unfinished uploads (MCP-280).
- **next_safe_action** takes the step that the error text itself names
  (`wait for it with storage_transfer_status id=…`). Before, it gave the
  class default `tool_resolve project_lease_status` (A-6).

## Rollback to 0.27.4

```sh
/usr/local/libexec/mcpshka-broker coordinated-upgrade --version 0.27.5 --rollback --expected-previous 0.27.4
```
