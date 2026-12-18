# MCPshka 0.27.8

## GitHub releases through the connected token

- `git_provider_query` with `action=release` reads a stable tag and the published release without browser authentication. It returns an independently resolved tag commit and distinguishes an existing tag from a release.
- `git_provider_change` with `action=publish_release` requires Face ID, the repository, a stable version tag, and the full commit currently at remote main. Use normal GitHub Contents permission. It never force-pushes, moves a tag, edits an existing release or falls back to browser login.
- Success requires a release and tag read-back that match the approved commit and contents. An uncertain reply is reconciled by the original idempotency receipt, not blindly sent twice.
