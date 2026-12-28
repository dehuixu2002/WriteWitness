# WriteWitness

[![Verify](https://github.com/dehuixu2002/WriteWitness/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/dehuixu2002/WriteWitness/actions/workflows/ci.yml)

**Did the tool write exactly what the user approved?** WriteWitness is a local regression lab for that question. It uses a scripted MCP client, a Go gateway, a synthetic ticket service, and a React report. No provider key, real ticket or paid model is involved.

The default action adds one internal note to ticket T-42. One experiment returns a successful tool response after creating a public note. The verifier returns **CONFLICT**. Hide visibility in both worlds and it must return **UNKNOWN** in both. When the target closes an empty change set, the verifier can instead return **NO_EFFECT**.

## Run locally

Open the **WriteWitness** folder in your editor. The included `WriteWitness.code-workspace` is optional. Use macOS or Linux, Go 1.25 or newer, GNU Make and Node 24 with npm. The integration harness passes extra file descriptors to child processes. The Go race detector needs a C toolchain. On Apple Silicon with no Go installed, run `sh scripts/go-macos-arm64.sh` once. The script installs a pinned toolchain under this folder only. Initial dependency installation needs network access.

| Command | Result |
|---|---|
| `make walkthrough` | Run 16 scripted review and write scenarios on disposable PostgreSQL. Save `artifacts/walkthrough.json` and redacted snapshots in `artifacts/history/`. |
| `bin/ww replay < artifacts/history/public.json` | Rebuild a recorded conflict offline after `make walkthrough`. |
| `make demo-lab` | Start the WW-18 six-minute loopback demo on a labeled Compose project (no host port `5432`, zero external model calls). See [demo script](docs/demo.md). |
| `make demo-lab-stop` | Stop the WW-18 demo while preserving its PostgreSQL volume (`mode: resumed` on next start). |
| `make demo-lab-reset` | Verify ownership labels and delete only the WW-18 demo project, volume, and `.local/demo-lab/<project>/`. |
| `make demo` | Build the CLI and refresh `web/src/report.json` from nine scenarios. |
| `bin/ww check < bench/visibility/inputs/input-04.json` | Print a JSON verdict with reason `wrong_visibility`. |
| `bin/ww mutate` | Run the 28-case blinded verifier mutation suite and print the `ww.mutation-suite.v2` JSON report (`ww.mutation-manifest.v2`, `0` pass, `1` fail, `2` invalid). |
| `make verify-report` | Run one official `ww mutate` pass and write `artifacts/verify-report/{report.json,junit.xml,summary.md}` with strict 3-state exit codes (`0` pass, `1` fail, `2` invalid). |
| `make policy-replay-test` | Run WW-20 offline stateful policy replay tests (`ww policy-replay`, zero DB/network/model calls). |
| `make host-contract` | Run WW-21 SDK MCP host contract tests against `ww host-stdio` (isolated pending-only adapter; see [host compatibility matrix](docs/host-compatibility.md)). |
| `make bench-fault-smoke` | Run WW-22 seeded 240-slot blinded fault matrix (`225` scorable, `15` excluded) plus `12` subprocess `SIGKILL` barrier trials. |
| `make bench-fault` | Run WW-22 full 240-slot matrix plus `120` subprocess `SIGKILL` barrier trials (durable-file model; real PG runs in `db-isolated`/`db-smoke`). |
| `make bench-perf-smoke` | Run WW-23 offline fixed-arrival smoke benchmark across 5 modes, `noop_driver`, anchors, and micro-benchmarks. |
| `make bench-perf` | Print WW-23 full `270`-cell (`5.63h`) benchmark matrix plan (`--confirm-long` required to execute). |
| `make budget-test` | Run WW-24 offline fail-closed model budget and micro-USD pre-reservation tests. |
| `make pilot-check` | Run WW-25 five-task scripted baseline and zero-key skip/minimization tests. |
| `make pilot-local` | Probe read-only for `ollama`/`lms`/`mlx_lm` (exits cleanly with `SKIPPED` when absent; zero downloads/paid fallbacks). |
| `make dev` | Run the experiment and serve the report on [localhost](http://127.0.0.1:5173). Stop with Ctrl+C. |
| `make web-build` | Build and test the offline report (`web/dist/index.html`), operator console (`web/dist-operator/operator.html`), and offline evidence timeline (`web/dist-timeline/timeline.html`). |
| `make validate` | Run Go tests, vet, race detection, TypeScript, bundling, the reader test and the embedded database suite. |
| `make proposals` | Submit an MCP proposal twice, try a changed body and check the pending status. |
| `make policy` | Inspect all 16 policy decisions without submitting a proposal. |
| `make db-check` | Run a fresh Compose test if the local engine is reachable. Otherwise run the isolated PostgreSQL guest. |
| `make db-isolated` | Run PostgreSQL 17.12 in a disposable Linux guest. Test live credentials, concurrent proposals, MCP restart and two independent operator decisions twice. |
| `make db-test` | Exercise PostgreSQL privileges and feed observations from two fresh stores to the Go verifier. |
| `make db-native` | Test four service logins on a temporary native PostgreSQL 17 cluster. |
| `make db-config` | Check the optional Compose file without starting PostgreSQL. |
| `make db-smoke` | Test a disposable PostgreSQL volume with Docker Compose. See [database notes](db/README.md). |

To explore the report, start with **Public note**, switch to **Internal note**, then compare **Hidden visibility · A** with **B**. Expand **Reveal test-only evidence** on each. The grader sees a difference that the verifier cannot use. Try **Missing reply** and **Interrupted write · B** next. In the first run an independent projection was available before the process exited.

## Follow a write from approval to readback

Run `make walkthrough` from the repository root. It uses local Docker Compose when available and otherwise runs the [isolated Linux guest](db/README.md#local-isolated-test). Allow a few minutes for the guest. Each run creates temporary credentials and databases. The table shows one run after checking that any repeated runs agree. The JSON file keeps every run with its own operation IDs.

| Scenario | What to look for |
|---|---|
| `exact` and `public` | Both return `accepted`. Independent readback confirms the internal note and flags the public one. |
| `before` and `after` | Both return `UNKNOWN` without an observer. The test grader counts zero and one row respectively. |
| `dropped` | A lost reply still permits confirmation when the closed target proves the exact change. |
| `race` | 32 submissions and one repeat result in one target call and one note. |
| `denied` | The decision stays `DENIED`. Only the separately sealed empty target supports `NO_EFFECT`. |

The reviewer is scripted and uses a separate database login. The supervisor checks the original card and records an explicit versioned decision. The target runs in an MCP subprocess. Only the independent observer provides verification evidence. The grader counts physical effects after the verdict. See [all nine prototype comparisons](bench/prototype-parity.csv) and the [validation record](docs/validation.md#ww-09--cli-walkthrough).

## Replay a saved operation

Once `make walkthrough` finishes, its disposable database can be gone. The CLI reads one saved JSON file and returns the ordered timeline and reconstructed operations. It never contacts the target or sends another write.

```sh
bin/ww replay < artifacts/history/public.json
bin/ww replay < artifacts/history/dropped.json
bin/ww replay < artifacts/history/denied.json
```

Start with `public`. The event sequence shows creation, policy review, approval, dispatch, one change in a closed window and a `CONFLICT` with reason `wrong_visibility`. The `dropped` case ends in `CONFIRMED` even though the reply was lost. The `denied` timeline ends at the review decision. Its separate test-only empty-window check has no claim in the journal.

The CLI evaluates deadlines at the recorded cutoff and checks sequence, lifecycle and checksum before printing anything. Invalid or incomplete input exits 2. A saved history cannot authorize a write. The [validation record](docs/validation.md#ww-10--journal-replay) explains the bounds and concurrency test.

## Exercise the proposal workflow

Use `make db-check` for a local database check. Run `make db-isolated` for the full CLI and restart integration check. It requires Python 3, curl, Node, npm and Go. The first run downloads pinned artifacts for a small local Linux guest. See [database notes](db/README.md) for the network, storage and credential boundaries. The guest runs the real Linux PostgreSQL server and compiled Go gateway without a Docker socket. Its database is discarded after each run.

The launcher supplies the agent identity and slot. Only operator sessions can inspect the private snapshot and submit a decision. The test launcher runs `ww review HANDLE` and then two competing commands, `ww decide HANDLE 1 approve` and `ww decide HANDLE 1 reject`. These commands require the temporary local socket and distinct reviewer credentials. Approval records a short-lived grant. The default proposal profile can report status. Only an explicitly enrolled test executor can dispatch after approval.

## Verify the target state

Run `make db-check` and look for `TestTargetReadback`. It compares 16 controlled outcomes with expected verdicts and reasons. The observer cannot see grader records. The target closes an operation by preventing further changes under its run and handle.

| Observed evidence | Verdict |
|---|---|
| One exact internal note after closure | CONFIRMED |
| Public visibility, changed body, wrong ticket, duplicate or extra mutation | CONFLICT |
| Complete empty set after closure | NO_EFFECT |
| Unavailable read, hidden critical field or still-open matching history | UNKNOWN |

The [validation record](docs/validation.md#ww-08--independent-target-readback) explains the experiment and its limits.

## Development workflow

Each change follows three steps. Define the expected behavior, document the design, then implement and test a task. See the [product scope](docs/engineering/product.md), [repository conventions](docs/engineering/structure.md) and [technology choices](docs/engineering/tech.md).

1. [Requirements](docs/specs/write-verification/requirements.md) define ten user stories with numbered, testable conditions.
2. [Design](docs/specs/write-verification/design.md) identifies the process boundaries, trust assumptions, properties and future state machine.
3. [Tasks](docs/specs/write-verification/tasks.md) tracks thirty dependency-ordered issues. WW-01 through WW-20, WW-22, WW-23, and WW-24 are checked; WW-21 (Gemini CLI handshake `PASS`, interactive LLM calls `UNTESTED`) and WW-25 (scripted skeleton complete, real local model pilot `SKIPPED / UNTESTED`) remain open for external prerequisites. Next planned work beyond WW-25 is WW-26.

The [validation record](docs/validation.md) distinguishes tested behavior and planned work. [Original estimates](docs/backlog.csv) and [evaluation protocol](docs/evaluation.md) are planning references. The task checkboxes are authoritative for implementation progress.

## Test and sync a change

1. Start a feature branch from an up-to-date `main`. Run `make validate` and `git diff --check`. For database changes also run `make db-check`. Use `make db-config` to validate the Compose configuration.
2. Commit the tested files and push the branch with `git push -u origin HEAD`. Find the run for the same commit with `gh run list --commit "$(git rev-parse HEAD)"`. Use `gh run watch RUN_ID --exit-status` to check its result.
3. After Verify passes, fast-forward `main` to that commit, push and verify the main run. If the branches diverge, integrate the new work and repeat the tests before updating main.

## Scope of this build

- `cmd/ww` runs the verifier, offline replay, policy simulation, scoped proposals and operator commands. `ww check` exits 0 for every valid verdict and 2 for invalid input. A zero exit code does not mean the write was confirmed.
- `internal/verify` evaluates only the normalized contract. Supply evidence on stdin. The checker never opens the answer key.
- `internal/lab` negotiates two real MCP stdio links with a synthetic target. The harness collects a redacted summary of each winning call. Test-only facts are joined after the decision. A shared OS identity and trusted fixture limit the isolation claim.
- `web` contains three separate single-file builds: the read-only snapshot viewer (`web/dist/index.html`, no session/write API code), the same-origin operator console (`web/dist-operator/operator.html`, backed by `internal/operatorapi`), and the offline searchable evidence timeline (`web/dist-timeline/timeline.html`, local `ww.journal.v1` replay with virtualized rendering and read-only recheck). `db` contains the storage boundary. An integration test feeds projected rows to `ww check`. The nine-case web report uses the in-memory fixture.
- The PostgreSQL walkthrough records an initial observation for each claim. A separate [restart test](db/README.md#recovery-in-a-disposable-cluster) kills the gateway on both sides of a target write. Fresh CLI processes read the saved window up to three times. An unresolved operation keeps its spent grant even after reviewer acknowledgement. Bounded SSE streaming (`GET /api/v1/runs/{run}/events`), atomic group-bounded backfill, and snapshot-convergent client recovery shipped in WW-15 (verified over real TCP via `web/test/operator-live.test.mjs` against PostgreSQL 17); WW-16 added the offline evidence timeline; WW-17 added the 28-case verifier mutation suite (`ww mutate`, manifest `v2` with pinned canonical input SHA-256 digests); WW-18 packaged the six-minute loopback demo (`make demo-lab`, [docs/demo.md](docs/demo.md)) with automated dual-context Chromium E2E and a dedicated CI job (`demo-smoke`); WW-19 added and hardened the single-pass PR regression report (`make verify-report`, decoupled `VerifyPairProofs`, report bounds, permanent compiled-binary overlay tests, read-only CI job `verify-report` with `--require-chromium` on `demo-smoke`); WW-20 added offline stateful policy replay (`ww policy-replay`) with task-level quotas, causal dependency checks, and payload binding; WW-21 added the pending-only `ww host-stdio` adapter and [host compatibility matrix](docs/host-compatibility.md); WW-22 added the blinded 240-slot fault matrix (`160` unique final / `180` early+final inputs) and durable-file `SIGKILL` + `_fault_recover` model (`ww fault-matrix`, kept strictly separate from real PostgreSQL `2/6` barriers in `TestCrashRecovery`); WW-23 added the fail-closed fixed-arrival 5-mode synthetic harness (`ww perf`, local `fsync_append` durability tier); WW-24 added the flock-serialized fail-closed micro-USD model budget ledger with immutable per-reservation price binding (`internal/budget`); and WW-25 added the 5-task scripted pilot skeleton driven through a synthetic target store + full budget lifecycle and zero-key `SKIPPED` check (`ww pilot`). A timed 6-minute human rehearsal, interactive LLM Host calls, real PG coverage for the remaining 4/6 barriers, the 5.63h full perf grid, and live model pilot remain open.

No project command connects to a live MCP target or submits user data to a model. The generated report and fixtures contain synthetic data only.
