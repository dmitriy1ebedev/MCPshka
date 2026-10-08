# Reconciled 0.1.56 deployment

Deployment 1791431861864-d838b915264a did not pass acceptance. The SQLite
candidate was installed and its local health endpoint worked. Explicitly
stopping MCPshka for quiescent migration stopped its bound tunnel unit;
the helper restarted MCPshka but omitted the tunnel. Runtime verification
therefore failed. The helper restored 0.1.55 and exported current SQLite
records to legacy JSON; the transient timed out before final reporting.

Reality was reconciled instead of repeating deployment: installed 0.1.55
and rollback hash match the accepted candidate; state.mode is absent;
service is healthy; the stopped tunnel was started; readyz and a real MCP
connector call passed. All 11 containers kept their previous status.
Deployment status was corrected to rolled_back after those observations.

Correction: guarded helper explicitly starts the bound tunnel after both
forward restart and rollback restart. Future deployment transients allow a
bounded 300-second window for quiescent export/recovery. A 120-second legacy
caller remains accepted. PID-bound broker/auth/NoNewPrivileges are unchanged.
New privileged capabilities use only fixed helpers in bounded transient
units; the broker's ProtectHome, PrivateTmp and read-only filesystem stay
intact. No broad home/state write permission is added to the broker.
