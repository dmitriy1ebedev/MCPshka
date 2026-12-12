# MCP-214: owner artifact delivery and interrupted calls

Scope: C-12 and C-14. Keep MCP-214 open until the owner actually downloads the audit artifacts using ChatGPT on iPhone and Safari. No OTA, physical device writes, or unrelated service changes.

## Verified split

- The existing artifact_get and /artifacts/<id> endpoint are a short-lived principal-bound MCP handoff, not a Safari link. Do not change their contract.
- C-12 now has an isolated candidate for staged, durable delivery in internal/artifacts. The state STAGED means the files and receipt were stored with exact hashes. It is not a successful HTTPS probe, a user-delivered link, or user acceptance.
- C-14 has an independent UI candidate in fix/mcp-214-card-status (35cfc1a): it bounds the prepare wait and reconciles the original approval ID via get_tool_result, without repeating the mutation. Do not infer the cause of the OpenAI block from an iOS screenshot or replay the interrupted incident.
- MCP-215 is the duplicate; MCP-243 records the separate Face ID portal recovery.

## Transport and authorization contract before enabling on H96

1. Reuse the project policy and the exact verified pipeline export resolver. The tool must derive project scope, principal, owner audience and authenticating context on the server. Validate each relpath, pinned SHA and size and verify the current caller's writer lease and Face ID under the normal contract. Do not let an agent supply a filesystem root, serve route, external URL, or user identity. Agree an explicit allowlist for non-pipeline imports before adding that path.
2. Use a service-owned persistent root outside shared scratch/Git and outside every static-served tree. Stage only validated regular files; stream exact bytes and check SHA/size before committing the batch. Optional ZIP is created in the same private staging directory, with verified inputs, bounded bytes and a safe unique filename per entry.
3. Keep the existing UG2 / 8448 route intact. First inventory exact Serve config, ACL, Funnel bits and proxy reachability read-only. Add only a dedicated private route after verifying a trustworthy ingress boundary and receipt/rollback. Tailscale Serve strips and sets identity headers for tailnet peers, but a process that can directly reach a backend can forge headers; loopback alone is not proof of the caller. The handler must receive identity from an independently trusted ingress context; do not install it in the public MCP mux or behind a shared proxy listener. Require the exact owner identity, not merely tailnet membership or the operation ID. Verify an anonymous client, a different tailnet identity, and a forged identity on a different ingress all fail.
4. Compose the full HTTPS URL from a registered origin (no MCP bearer/secret in URL). Admit one high-level publish call only after store, auth and ingress checks are wired. Same scope/key observes the original operation, including cancellation, expired or revoked states; conflicting fingerprint is rejected. An interrupted or uncertain mutation is reconciled, not blindly replayed. Keep raw inputs and secrets out of status shapes.
5. Produce verified HTTPS status only after testing HEAD, GET, Range and a complete downloaded digest with trusted owner access; a loopback handler test is not tailnet acceptance. Separate server-observed publication from the owner confirming the actual download. Include revocation, TTL, capacity cleanup, restart and interrupted transfer. CLI/HTTP tools may diagnose but are not the requested user delivery path.

## Validation status

The isolated Go 1.26.0 suite exercises restart, same-key recovery, conflict, expiry and revoke, authorization and spoofed header rejection, HEAD/full TXT and Range for ELF and 101 MiB synthetic data, input digest mismatch, failed batch, cancellation before commit, ZIP hashes and real entry readback, ZIP overhead quota and detection of same-size disk drift at restart. Test handler has no actual tailnet or HTTP sockets. Hardware reboot, a native tool/approval binding, service cleanup scheduling, transport and actual device download are still unverified. Keep both roadmap gates open.
