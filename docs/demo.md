# Six-minute reproducible demo (WW-18)

Walk through one verifiable synthetic AI write from scoped approval to independent readback, redacted timeline replay, and blinded verifier mutation grading — with **zero API keys**, **zero external model calls**, and **zero published database ports**.

> **Boundaries**: Tickets (`T-42`) are synthetic, the MCP agent is scripted, `ww18-live-approval` requires a real human decision in the Operator Console, and the five reference cases (`exact`, `public`, `masked-internal`, `dropped`, `before`) are seeded once on a fresh volume using a temporary scripted `review_a` login that closes before the operator API starts.

## Prerequisites

- macOS or Linux with **Docker** + **Docker Compose v2**, **Go** (1.25+, or `.local/toolchain` via `sh scripts/go-macos-arm64.sh`), **Node 24+ / npm**, and **OpenSSL**.
- Network access on the first run only to pull `postgres:17` and npm packages if not already cached.
- No Docker? Use the [offline replay fallback](#offline-replay-fallback-no-docker) below. Offline replay is **not** a live approval session.

## Quick start (cold start vs demo timing)

Cold start (image check, Go cross-compile, web builds, PostgreSQL init, role creation, 5 reference cases, mutation report) is separate from the 6-minute walkthrough timer.

```sh
make demo-lab
```

To run alongside another instance on a different port and project name:

```sh
WW_DEMO_PROJECT=ww-demo-alt WW_DEMO_PORT=18081 make demo-lab
```

When ready, the launcher prints loopback-only entrypoints (HTTP bound strictly to `127.0.0.1:<port>`, PostgreSQL stays internal with no host port `5432`):

- Overview hub: `http://127.0.0.1:18080/`
- Operator Console: `http://127.0.0.1:18080/operator.html#run=ww18-live-approval` (prefills run ID `ww18-live-approval`; non-demo `/operator.html` keeps its default `ww13-demo`)
- Offline Evidence Timeline: `http://127.0.0.1:18080/timeline.html` (`connect-src 'none'`)
- Offline 9-Case Report: `http://127.0.0.1:18080/report.html` (`connect-src 'none'`)
- One-time enrollment tokens (mode `0600`, never printed in logs, URLs, or browser storage):
  - `.local/demo-lab/ww-demo-lab/state/enroll-a.token` (`review_a`)
  - `.local/demo-lab/ww-demo-lab/state/enroll-b.token` (`review_b`, distinct `ww_reviewer` login)

## Six-minute script

| Time | Action | What to verify |
|---|---|---|
| `0:00–0:45` | Open `http://127.0.0.1:18080/` | Synthetic ticket `T-42`, scoped workspace `demo`, `External model calls: 0`. Explain why a tool reply of `accepted` cannot prove a write succeeded. |
| `0:45–1:45` | Open `/operator.html#run=ww18-live-approval`, paste token from `enroll-a.token` locally, inspect the card (`T-42`, `internal`, `"Reviewed"`, `8 bytes`), and click **Approve once**. To rehearse competing reviewers, open a **separate browser context** (incognito/private window — **not** a second normal tab sharing the same `ww_session` cookie, which intentionally triggers `403` CSRF protection), enroll `enroll-b.token`, load `v1` with **Live updates** paused, let A approve (`200`), then have B submit reject (`412`) and refresh to see `APPROVED v2`. | Card transitions `PENDING v1` → `APPROVED v2`. Refresh the overview hub to see the single-shot background dispatcher record `CONFIRMED / exact_change`, `calls: 1`, `effects: 1`, and export `live-approval.json`. |
| `1:45–3:00` | Compare `exact`, `public`, and `masked-internal` in the Overview table. | All three returned `accepted`, yet independent readback yielded `CONFIRMED / exact_change`, `CONFLICT / wrong_visibility`, and `UNKNOWN / missing_visibility`. |
| `3:00–4:15` | Inspect `dropped` (and `before` for contrast) in the Overview table. | `dropped` lost its target reply (`lost_reply`) yet closed readback confirmed 1 exact note (`calls: 1`, `effects: 1`, zero resend). Clearly note these are scripted synthetic cases seeded on volume creation. |
| `4:15–5:15` | Open `/timeline.html` (embedded links or paste `/demo/exports/masked-internal.json` / `live-approval.json`), navigate with keyboard (`Home`/`ArrowDown`/`End`), inspect `seq 6`, and run `bin/ww replay` offline on a saved export. | Structure status, evidence sufficiency, checksum status (`Structure only · checksum not verified` offline vs verified by `bin/ww replay`), and business verdict stay visibly separated. |
| `5:15–6:00` | Inspect the `ww mutate` table (or `/demo/exports/mutation-report.json`) on the Overview hub. | `reference` scores `28/28` with `0` false confirmations; `8/8` weak baselines and mutants are killed (`id-only`: `verdict=6/28, exact=0/28, fc=20`; `always-unknown`: `exact=0/28, abst=15`). State explicitly these are synthetic pure-verifier cases. |

To run `bin/ww replay` directly from a running demo:

```sh
curl -fsS http://127.0.0.1:18080/demo/exports/public.json | bin/ww replay
curl -fsS http://127.0.0.1:18080/demo/exports/dropped.json | bin/ww replay
curl -fsS http://127.0.0.1:18080/demo/exports/masked-internal.json | bin/ww replay
curl -fsS http://127.0.0.1:18080/demo/exports/before.json | bin/ww replay
```

## Stop, restart, and safe reset

- **Ordinary stop (preserves database volume and history)**:
  ```sh
  make demo-lab-stop
  ```
  After a completed operation, starting again with `make demo-lab` reports `mode: resumed`, keeps the exact same operation IDs, streams, versions, and grader counts without reseeding or resending any claimed write, and writes fresh one-time `enroll-a.token` / `enroll-b.token` files.
- **Explicit scoped reset (deletes only this labeled demo project, volume, and `.local/demo-lab/<project>/`)**:
  ```sh
  make demo-lab-reset
  ```
  `scripts/demo-lab.sh reset` checks `com.writewitness.demo=true` and `com.writewitness.project=<project>` on matching volumes and containers before removing anything. It never runs global `docker system prune` or `docker volume prune` and never touches `compose.yaml` or other projects.

## Offline replay fallback (no Docker)

Offline commands do **not** provide a live PostgreSQL approval session:

```sh
make web-build
bin/ww check < bench/visibility/inputs/input-04.json
bin/ww mutate
```

Open `web/dist-timeline/timeline.html` directly in a browser to inspect embedded fixtures (`masked-internal`, `public`, `dropped`, `before`).

## Reviewer checklist

- [ ] Overview hub displays `External model calls: 0` and exact synthetic/human-approval boundary.
- [ ] `WW_DEMO_PROJECT=ww-demo-lab sh scripts/demo-lab.sh inspect-ports` shows `postgres: {"5432/tcp":null}` (zero host DB ports) and `demo` bound solely to `127.0.0.1:18080`.
- [ ] `enroll-a.token` and `enroll-b.token` are mode `0600` and do not appear in URLs, logs, `/demo`, or `/demo/status`.
- [ ] `ww18-live-approval` starts `PENDING v1` and transitions only after explicit human approval in `/operator.html#run=ww18-live-approval`.
- [ ] Stopping and restarting after completion preserves volume state (`mode: resumed`) with unchanged operation IDs, heads, and effects. Note: after a restart, `calls` shows `cached` (from prior manifest) or `unknown` (if manifest missing/mismatched) rather than pretending to be an independent post-restart RPC counter; PostgreSQL remains authoritative for persisted effects.
- [ ] All 6 exported journals pass `bin/ww replay`.
- [ ] `timeline.html` and `report.html` serve with `Content-Security-Policy: ... connect-src 'none'`.

## Troubleshooting

| Symptom | Likely cause | Resolution |
|---|---|---|
| `Loopback port 127.0.0.1:18080 is already in use` | Another local process or demo instance holds port `18080` | Run `WW_DEMO_PORT=18081 make demo-lab` (and pass matching `WW_DEMO_PORT` or `WW_DEMO_PROJECT` on stop/reset). |
| `Docker daemon is not reachable` | Docker Desktop / `dockerd` is stopped | Start Docker and retry, or use the [offline replay fallback](#offline-replay-fallback-no-docker). |
| `Missing required tool(s)` | `docker`, `go`, `node`, `npm`, or `openssl` not on `PATH` | Install the missing tool (on Apple Silicon without Go, run `sh scripts/go-macos-arm64.sh`). |
| `401 unauthorized` on enrollment | Token already consumed or container restarted with new token | Re-read `.local/demo-lab/<project>/state/enroll-a.token` (or restart with `make demo-lab-stop && make demo-lab` to issue fresh tokens without resetting the volume). |
| `400 invalid host` | Opened `http://localhost:18080` instead of `http://127.0.0.1:18080` | Use `http://127.0.0.1:<port>/` to match the single allowed loopback origin. |
| `REFUSING RESET` | Existing volume/container lacks `com.writewitness.demo=true` ownership labels | Choose a fresh `WW_DEMO_PROJECT` name; do not delete unrelated Docker resources. |
| Interrupted during `make demo-lab` (`Ctrl+C`) | Setup aborted mid-launch; partial project kept safe | Run `make demo-lab-stop` to pause, `make demo-lab` to resume, or `make demo-lab-reset` to remove only this project. |

## Automated smoke verification

```sh
node scripts/demo-lab-smoke.mjs
```

Runs port-conflict refusal, foreign-volume reset refusal, fresh launch #1 (live approval, stale `412`, `6/6` `bin/ww replay`, CSP and token-leak checks), retained-volume restart (`mode: resumed`, zero duplicate seeds/resends), and fresh launch #2 on isolated temporary project names and ports.

Retained pending or approved work is quarantined on restart. Follow the [restore procedure](failures.md) before starting another project.

The [release rehearsal](release-review.md) covers keyboard navigation, evidence interpretation and the narrow-screen regression.

The standalone Chromium check waits up to 45 seconds for a complete loopback endpoint line from its own child. Startup failure is fatal when Chromium is required. Browser assertions still run in two isolated contexts.
