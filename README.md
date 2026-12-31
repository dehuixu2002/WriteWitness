# WriteWitness

**Did the agent write exactly what the reviewer approved?** WriteWitness is a local regression lab for MCP tool maintainers. It checks a synthetic ticket change against the approved operation, even if the reply is lost. The default suite requires no API key.

A reviewer approves one internal note on T-42. Two tools both return `accepted`. Independent readback shows that one made the note public.

| Evidence after execution | Verdict |
|---|---|
| Exactly one approved change, complete and final | **CONFIRMED** |
| Public note, wrong content, duplicate or extra attributable change | **CONFLICT** |
| Visibility hidden or finality missing, with no proven violation | **UNKNOWN** |
| Authoritatively closed observation proves no change | **NO_EFFECT** |

## Quick start

On macOS arm64 or Linux x86-64, install Go (tested with 1.27.5), Make, Python 3.10+, Node 24+ and npm. First setup downloads dependencies. Run from the repository root.

```sh
make verify-report
make evaluate
cat artifacts/evaluation/summary.md
```

For the live local demo add Docker with Compose v2 and OpenSSL. Run `make demo-lab`, then open [the demo](http://127.0.0.1:18080/). Review the exact proposal in **Operator Console**, inspect the exported journal in **Evidence Timeline**, and compare masked worlds in the **offline report**. Follow the [guided walkthrough](docs/demo.md) for enrollment and two-session review. Stop with `make demo-lab-stop`. Pending work is quarantined on restart. See [recovery and troubleshooting](docs/failures.md).

## Execution lifecycle

```mermaid
flowchart LR
  A[Scripted MCP client] --> B[Go gateway]
  B --> C[Scoped proposal and policy]
  C --> D[(PostgreSQL journal)]
  R[React operator] -->|HTTP review| D
  D -->|SSE via operator API| R
  D -->|Committed single-use claim| E[Executor]
  E -->|MCP stdio| F[(Synthetic ticket service)]
  F --> G[Restricted observer]
  G --> H[Contract verifier]
  H --> D
  D --> I[Redacted replay]
```

The launcher fixes the subject, task and contract. Explicit denial wins. A separate reviewer decides on an immutable scope. A transaction consumes permission and reserves quota before dispatch. Uncertain commit acknowledgement suppresses sending. Recovery reads the target and fences late results. A separate grader counts effects after verification. See the [trust model](SECURITY.md) and [design decisions](docs/decisions.md).

## What the tests establish

| Synthetic workload | Observed result | Scope |
|---|---|---|
| Frozen verifier regression | 225/225 verdicts agree, 100/225 determinate | 15 exclusions, 40 normalized groups, no independent holdout |
| Blinded mutation suite | 28/28 exact matches, 0 surviving controls | 2 weak baselines and 6 mutations |
| PostgreSQL race | 1 target call, 1 note | 32 competing sessions on one operation |
| PostgreSQL gateway termination | 6 cuts, 0 redispatches | Separate from 120 durable-file trials |
| Scripted pilot | 2 completed, 3 blocked | Scripted control only |
| [Local Qwen pilot](docs/local-pilot.md) | 5/5 exact proposals per round | Two rounds, first tool only |
| [Bounded Qwen study](docs/agent-study.md) | Scripted, first-action and multi-step trials | Disposable MCP + PostgreSQL lab |

The [evaluation protocol](docs/evaluation.md) separates physical truth from what evidence can prove. In the frozen suite 30 of 100 violating nonempty effects could not be classified as conflicts from the available projection. All 70 provable conflicts were detected. Use `make bench-reduced` to compare five interleaved local modes under fixed offered load. Use `make bench-pg` for the separate SQL insert anchor. The [measurements](docs/validation.md) describe these fixtures only. Production capacity, arbitrary rollback detection and real-world user outcomes remain unverified.

## Run locally

Open the **WriteWitness** folder in your editor. The included `WriteWitness.code-workspace` is optional. Use macOS or Linux, Go 1.25 or newer, GNU Make and Node 24 with npm. The integration harness passes extra file descriptors to child processes. The Go race detector needs a C toolchain. On Apple Silicon with no Go installed, run `sh scripts/go-macos-arm64.sh` once. The script installs a pinned toolchain under this folder only. Initial dependency installation needs network access.

| Command | Result |
|---|---|
| `make walkthrough` | Run 16 scripted review and write scenarios on disposable PostgreSQL. Save `artifacts/walkthrough.json` and redacted snapshots in `artifacts/history/`. |
| `bin/ww replay < artifacts/history/public.json` | Rebuild a recorded conflict offline after `make walkthrough`. |
| `make demo-lab` | Start the WW-18 six-minute loopback demo on a labeled Compose project (no host port `5432`, zero external model calls). See [demo script](docs/demo.md). |
| `make demo-lab-stop` | Stop the WW-18 demo while preserving its PostgreSQL volume (completed work resumes read-only). |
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
| `make bench-perf` | Print WW-23 full `288`-cell (`6h`) benchmark matrix plan (`--confirm-long` required to execute). |
| `make budget-test` | Run WW-24 offline fail-closed model budget and micro-USD pre-reservation tests. |
| `make pilot-check` | Run WW-25 five-task scripted baseline and zero-key skip/minimization tests. |
| `make pilot-local` | Check for a configured [loopback model](docs/evaluation.md#pilot-adapters) (exits cleanly with `SKIPPED` when absent; zero downloads/paid fallbacks). |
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
3. [Tasks](docs/specs/write-verification/tasks.md) tracks delivery across WW-01–30. On `feat/post-rc-hardening`, WW-21 passed real Codex App Server (`0.180.0-alpha.5.1`) MCP transport + PostgreSQL 17 lifecycle checks (`reject`, `approve`, fresh-process reconnect, `302s` grant expiry; interactive LLM UI and Gemini prompts remain `UNTESTED`), and WW-25 passed the authorized single-turn local `qwen3:1.7b` loopback pilot (`5/5 exact_proposal`, zero paid calls; the [bounded multi-step study](docs/agent-study.md) is opt-in and paid tiers remain disabled). WW-29–30 cover rehearsal and the [private candidate procedure](docs/candidate.md).

See [contributing](CONTRIBUTING.md) for development checks and [third-party notices](THIRD_PARTY.md) for the license inventory. The repository is private. Public distribution awaits an owner decision.
