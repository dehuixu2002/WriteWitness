# WriteWitness

[![Verify](https://github.com/dehuixu2002/WriteWitness/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/dehuixu2002/WriteWitness/actions/workflows/ci.yml)

**Did the tool write exactly what the user approved?** WriteWitness is a local regression lab for that question. It uses a scripted MCP client, a Go gateway, a synthetic ticket service, and a React report. No provider key, real ticket or paid model is involved.

The approved action adds one internal note to ticket T-42. One experiment returns a successful tool response after creating a public note. The verifier returns **CONFLICT**. Hide visibility in both worlds and it must return **UNKNOWN** in both. When the target closes an empty change set, the verifier can instead return **NO_EFFECT**.

## Run locally

Open the **WriteWitness** folder in your editor. The included `WriteWitness.code-workspace` is optional. Use macOS or Linux, Go 1.25 or newer, GNU Make and Node 24 with npm. The integration harness passes extra file descriptors to child processes. The Go race detector needs a C toolchain. On Apple Silicon with no Go installed, run `sh scripts/go-macos-arm64.sh` once. The script installs a pinned toolchain under this folder only. Initial dependency installation needs network access.

| Command | Result |
|---|---|
| `make demo` | Build the CLI and refresh `web/src/report.json` from nine scenarios. |
| `bin/ww check < bench/visibility/inputs/input-04.json` | Print a JSON verdict with reason `wrong_visibility`. |
| `make dev` | Run the experiment and serve the report on [localhost](http://127.0.0.1:5173). Stop with Ctrl+C. |
| `make web-build` | Produce and test one offline file at `web/dist/index.html`. |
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

## Exercise the proposal workflow

Use `make db-check` for a local database check. Run `make db-isolated` for the full CLI and restart integration check. It requires Python 3, curl, Node, npm and Go. The first run downloads pinned artifacts for a small local Linux guest. See [database notes](db/README.md) for the network, storage and credential boundaries. The guest runs the real Linux PostgreSQL server and compiled Go gateway without a Docker socket. Its database is discarded after each run.

The launcher supplies the agent identity and slot. Only operator sessions can inspect the private snapshot and submit a decision. The test launcher runs `ww review HANDLE` and then two competing commands, `ww decide HANDLE 1 approve` and `ww decide HANDLE 1 reject`. These commands require the temporary local socket and distinct reviewer credentials. Approval records a short-lived grant. The default proposal profile can report status. Only an explicitly enrolled test executor can dispatch after approval.

## Verify the target state

Run `make db-check` and look for `TestTargetReadback`. It compares 14 controlled outcomes with expected verdicts and reasons. The observer cannot see grader records. The target closes an operation by preventing further changes under its run and handle.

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
3. [Tasks](docs/specs/write-verification/tasks.md) tracks thirty dependency-ordered issues. WW-01 through WW-08 are complete. Resume at **WW-09** to connect the CLI workflow.

The [validation record](docs/validation.md) distinguishes tested behavior and planned work. [Original estimates](docs/backlog.csv) and [evaluation protocol](docs/evaluation.md) are planning references. The task checkboxes are authoritative for implementation progress.

## Test and sync a change

1. Start a feature branch from an up-to-date `main`. Run `make validate` and `git diff --check`. For database changes also run `make db-check`. Use `make db-config` to validate the Compose configuration.
2. Commit the tested files and push the branch with `git push -u origin HEAD`. Find the run for the same commit with `gh run list --commit "$(git rev-parse HEAD)"`. Use `gh run watch RUN_ID --exit-status` to check its result.
3. After Verify passes, fast-forward `main` to that commit, push and verify the main run. If the branches diverge, integrate the new work and repeat the tests before updating main.

## Scope of this build

- `cmd/ww` runs the verifier, policy simulation, scoped proposals and operator commands. `ww check` exits 0 for every valid verdict and 2 for invalid input. A zero exit code does not mean the write was confirmed.
- `internal/verify` evaluates only the normalized contract. Supply evidence on stdin. The checker never opens the answer key.
- `internal/lab` negotiates two real MCP stdio links with a synthetic target. The harness collects a redacted summary of each winning call. Test-only facts are joined after the decision. A shared OS identity and trusted fixture limit the isolation claim.
- `web` is a read-only viewer of a generated snapshot. It cannot approve or replay a request. `db` contains the storage boundary. An integration test feeds projected rows to `ww check`. The demo still uses the in-memory fixture.
- The nine-case transport demo coalesces calls inside one process. Its behavior is independent of the persistent proposal and review test. The PostgreSQL integration suite follows a one-use claim with an independent read of the synthetic target. The CLI still lacks a combined workflow. Restart recovery and a browser console remain open work.

No project command connects to a live MCP target or submits user data to a model. The generated report and fixtures contain synthetic data only.
