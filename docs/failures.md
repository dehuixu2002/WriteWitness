# Failure rehearsal and recovery

Run `make rehearse-failures` with Docker, an unused loopback port and disposable project storage. The driver chooses isolated project names. Never use the smoke harness on an existing database. No automated procedure can distinguish an arbitrary consistent rollback of all stores from their original state.

| Starting state and injection | Required and observed outcome | Response and residual risk |
|---|---|---|
| Missing DB settings or invalid saved replay | CLI refuses and does not echo the marker | Restore connectivity, validate the history before display |
| Approved, then gateway connection closed or tool revision changed | No target call in TestDispatchRace | Inspect the current binding, request a new review for changed scope |
| Decision committed but HTTP response lost | 503 then read APPROVED v2, stale retry 412 in the simulated reviewer test | Refresh snapshot before acting |
| Reviewer expires, loses assignment or epoch changes | SQL claim refused, reviewer visibility revoked | Re-enroll an authorized reviewer, never renew an old grant by retry |
| Logged-out or disconnected SSE session | 401 or bounded backfill and snapshot reset | Reconnect with current cursor and reload on expiry |
| Private material missing, malformed history or failed observer | Contract or replay rejected, insufficient observation stays UNKNOWN | Quarantine corrupt exports. For a spent claim, recover by reading only |
| App stopped mid-initialization (simulated partial rows) | Startup refuses reseeding | Inspect, preserve evidence, start an isolated new project |
| Live approval consumed, then only the journal restored from a pre-decision pg_dump | Restored PENDING handle quarantined before HTTP starts. Target remains at one change | Follow the procedure below |

## Restore procedure

1. Stop the original demo with `WW_DEMO_PROJECT=<project> make demo-lab-stop`. Isolate old volumes from every executor. Discard sessions and tokens. Preserve the original volumes for reconciliation.
2. Inspect snapshots offline under read-only access. Compare the original operation and intended scope against independent target evidence. Record UNKNOWN if closure is missing. Never reuse an old grant, even if the restored journal says APPROVED.
3. The demo refuses retained unconsumed authority, including an ordinary stop while pending. Retained completed operations can be inspected, with no live dispatcher on resume. After reconciliation start a new namespace with `WW_DEMO_PROJECT=ww-review-new make demo-lab` using a previously unused name. Require a new decision. Do not point a new instance at restored storage.
4. Stop the new demo with the same project name. Only use reset on a verified disposable project. Rollback of all external evidence, privileged database manipulation and a rollback under a running process are outside this local guarantee.

## Privacy

The authorized detail view needs the exact synthetic note. Snapshots, SSE, exported histories, JUnit, CSV, Markdown, static bundles and audit logs have separate redaction checks. Demo smoke checks generated tokens and the six replay exports. `python3 scripts/privacy.py` scans generated surfaces after build. Pass a downloaded verification log as an argument for an additional marker check. Marker scanning is a regression check, not proof of absence of every secret. Recordings are disabled.

Demo CI failures disclose only the failure class and script position where available. Raw child errors can include command arguments, assertion values or captured database output. The partial-initialization rehearsal takes its database password from the disposable container environment. Inspect failures locally with synthetic data and keep unfiltered traces private.
