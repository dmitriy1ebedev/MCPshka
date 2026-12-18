# MCPshka 0.27.9

## GitHub branch cleanup

- `git_provider_query action=prune_preview` checks exact branch tips, open pull requests, protected branches and a readable local archive. It makes no remote changes.
- `git_provider_change action=prune_branches` requires the reviewed plan digest, explicit branch names and SHAs, and an active Face ID session. It repeats preflight, uses Git's atomic compare-and-delete, and reads back the result. It never rewrites `main`, moves tags, or blindly replays an unknown effect.
- The Git operation uses the registered provider credential in an isolated Git environment. Tokens are not returned or logged.
