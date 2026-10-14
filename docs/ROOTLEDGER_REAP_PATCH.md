# RootLedger child reaping candidate

Status: HOLD; not applied to production.

Live 2026-10-08: Uvicorn host PID 3856 is PID 1 in its container and owns
42 zombie Python children. Container rootledger-app-1 is healthy. Active
source: /root/rootledger/releases/0.3.a.10. Compose has no init. Dockerfile
uses a shell healthcheck launching Python every 30 seconds with a 5 second
Docker deadline. No subprocess/fork calls were found in application Python.

The shell healthcheck can orphan its Python child when the shell is killed
on timeout. This is a plausible source, not yet a traced reproduction.
Use exec-form healthcheck and Compose init: true, which provides wait/reap
for orphaned children without a global SIGCHLD handler racing application
subprocess waits. Existing zombies remain until a guarded container recreate.

Before activation: reproduce healthcheck timeout and adopted-child reaping
in an isolated container; verify Compose merged configuration; preserve image,
configuration and data rollback; authorize a scoped guarded recreate capability;
verify API health and no zombie growth afterwards. Do not restart healthy
RootLedger using the current unapproved Docker mutation path.
