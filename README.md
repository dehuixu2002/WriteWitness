# WriteWitness

**Did the agent write exactly what the reviewer approved?** WriteWitness is an open-source local MCP write-verification and regression lab. It checks synthetic ticket changes through independent readback.

[![CI](https://github.com/dehuixu2002/WriteWitness/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/dehuixu2002/WriteWitness/actions/workflows/ci.yml)
[![MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

Two tools both return `accepted` for an internal note on T-42. One posts it publicly. A third writes the correct note but loses the reply. Trusting success misses the privacy violation. Retrying after silence can duplicate the note.

[Quick start](#quick-start) · [Interactive demo](docs/demo.md) · [Documentation](docs/README.md)

![Operator Console showing a pending internal note on T-42, the exact text and separate Approve once and Reject controls](docs/images/approval.png)

*Operator Console in the disposable demo. The reviewer can inspect the exact note before granting one write.*

## What the experiments show

| Experiment | Observations | Limits |
|---|---|---|
| [Journal group commit](docs/journal-study.md) | At 500 offered operations/s, median successful throughput rose from 154.13 to 495.25/s (3.21×). Median trial p95 fell from 486.49 to 14.87 ms (96.9%). | Short local full-verification simulator runs. Low-load p95 increased. |
| [PostgreSQL recovery](docs/recovery-study.md) | Zero observed redispatches at six real SIGKILL boundaries and in four mixed runs with 800 effects. | Synthetic target, up to 64 independent gateway/observer pairs. |
| [Contract verification](docs/validation.md) | 28/28 reference matches. Detected both weak baselines and six mutations. | Designed controls. |
| [Frozen regression](docs/evaluation.md) | 225/225 verdicts agreed. Only 100/225 were determinate. | 15 cells excluded, no independent holdout. |
| [Bounded agent study](docs/agent-study.md) | 15 controlled trials, 17 live calls, six authorized writes, zero observed duplicate or unauthorized effects. | Original matrix, three distinct note inputs, guided policy. |

## When a reply disappears

```mermaid
sequenceDiagram
    participant A as Agent
    participant G as Gateway
    participant R as Reviewer
    participant J as Journal
    participant T as Target
    A->>G: Propose internal note
    R->>G: Approve exact operation
    G->>J: Commit single-use claim
    G->>T: Append once
    T--xG: Reply lost
    A->>G: Request status
    G->>T: Restricted readback
    T-->>G: Complete final evidence
    G->>J: Record CONFIRMED
    G-->>A: Confirm without resending
```

## Architecture

```mermaid
flowchart TD
  A[MCP client / bounded local model] --> G[Go gateway]
  G --> P[Policy evaluation]
  P --> J[(PostgreSQL journal)]
  R[Independent operator] -->|HTTP approval| O[Operator API]
  O -->|Versioned decision| J
  J --> C[Single-use dispatch claim]
  C -->|MCP execution| T[Synthetic target]
  T -->|Observation| B[Restricted readback]
  B --> V[Contract verifier]
  V -->|Verdict| J
  J --> E[Redacted evidence replay]
```

The launcher fixes identity, task and contract. Explicit denial wins. The reviewer approves an immutable operation. A transaction consumes permission and reserves quota before dispatch. An ambiguous commit suppresses sending. Recovery only reads the target. Replaying evidence grants no authority.

| Independent evidence | Verdict |
|---|---|
| Exactly one approved change, complete and final | **CONFIRMED** |
| Public instead of internal, wrong content, duplicate or extra attributable change | **CONFLICT** |
| Visibility hidden or finality missing, no proven violation | **UNKNOWN** |
| Authoritative closure proves no change | **NO_EFFECT** |

## Quick start

### Install just the CLI

With Go 1.25 or newer, install this verified development revision from the public module path.

```sh
go install github.com/dehuixu2002/WriteWitness/cmd/ww@a7cab8f53608
```

The executable is named `ww`. Use a checkout for the fixtures, web apps and Docker labs. Tags through RC3 predate the module migration. The pinned revision avoids stale branch lookups on Go proxies and predates the unreleased `0.1.0-rc.4` audit remediation changes on `fix/final-audit-remediation`. Once a stable release is available, use its tag instead.

### Run the regression suite

On macOS arm64 or Linux x86-64 use Go (tested with 1.27.5), Make, Python 3.10+, Node 24+ and npm. First setup downloads dependencies. Run from the repository root without model credentials.

```sh
make verify-report
make evaluate
cat artifacts/evaluation/summary.md
bin/ww check < bench/visibility/inputs/input-04.json
```

Expect the mutation suite to pass and the last command to report `CONFLICT` with `wrong_visibility`. Reports stay under `artifacts/`. No service needs stopping.

### Interactive demo

Add Docker Compose v2 and OpenSSL. Run `make demo-lab` and open [the console](http://127.0.0.1:18080/) in two separate browser profiles. Follow the [enrollment steps](docs/demo.md), review the exact proposal and inspect the exported journal in Evidence Timeline. Use `make demo-lab-stop` to retain the volume or `make demo-lab-reset` to delete the disposable lab. Restart quarantines pending work.

![Evidence Timeline showing six recorded events from proposal through approval, a dispatch claim, readback and a confirmed verdict](docs/images/timeline.png)

*The offline timeline displays the six recorded events from the same synthetic run. Full identifiers are hidden in both screenshots.*

### Optional host and local model

- With the Codex CLI and a fresh [host lab](docs/mcp-host-setup.md), run `make host-lab` then `python3 scripts/host-accept.py reject`. Expect no write. Run `make host-lab-stop` and use `make host-lab-reset` to discard that lab. See [transport validation](docs/mcp-host-validation.md).
- For local inference, configure [pinned Qwen3 1.7B via Ollama](docs/local-pilot.md), then run `make pilot-check` and `make pilot-agent` with the [study prerequisites](docs/agent-study.md). Expect a fresh JSONL matrix under `artifacts/agent-study/`. The driver resets disposable labs. Stop the loopback runtime afterward.

## Reading the evidence

**Performance.** Five paired trials at each of five rates used eight workers, queue capacity 64 and 256-byte inputs. At 500/s completions rose from 1,118/2,500 to 2,494/2,500. Queue drops fell from 1,382 to zero with six missed driver arrivals after batching. Median p95 rose at 50 and 100/s. These timings exclude PostgreSQL, MCP and inference.

**Recovery.** The mixed runs covered 720 normal and 80 recovery operations. Competing readers recorded one recovery observation per race. A late commit moved UNKNOWN to CONFIRMED. The generation fence rejected stale evidence.

**Model behavior.** The original matrix separated a scripted control, first-action selection and guided multi-step decisions. One multi-step trial recovered from a suppressed reply by checking status. Codex App Server handled real MCP transport, a separate HTTP client scripted review and PostgreSQL supplied target checks. Offline [trace replay](docs/agent-study.md) checks model decisions separately from physical effects.

**Limits.** Masking or missing evidence prevented proof for 30 of 100 violating nonempty effects. The verifier detected all 70 provable conflicts. Use a trusted single-user host, loopback HTTP and synthetic data only. The [security boundary](SECURITY.md) assumes trustworthy observation and finality. This lab provides no universal exactly-once guarantee or production capacity estimate.

## Development

See the [command reference](docs/commands.md), [design decisions](docs/decisions.md), [failure handling](docs/failures.md), [candidate procedure](docs/candidate.md) and [contributing guide](CONTRIBUTING.md). Released under the [MIT license](LICENSE). See [third-party notices](THIRD_PARTY.md).
