# MCPshka 0.27.11

## Fixed

- MCP-351: GitHub pushes can use an existing `origin` if there is no explicit `github` remote. Both the effective fetch and push URLs must uniquely match the approved GitHub repository. An explicit provider remote still takes precedence; a misconfigured explicit remote is rejected, not bypassed.
- Remote configuration errors now identify the failed check without printing remote URLs or credentials. Existing approval, lease, history scanning and non-force push safeguards are unchanged.

Candidate 0.27.10 did not ship: CI rejected inconsistent release version metadata. The VERSION file, controller and broker now declare the same version.
