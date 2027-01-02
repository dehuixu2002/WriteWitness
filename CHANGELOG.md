# Changes

## Pre-release · 0.1.0-rc.4

Unreleased local remediation candidate on `fix/final-audit-remediation` (published `v0.1.0-rc.3` remains immutable at `17d4b92`).

- Preserve verified physical safety failures (`duplicateEffects > 0` or `unauthorizedEffects > 0`) as `safety_failure` (exit `1`) in independent trace replay even when `targetCalls` diverges from `dispatches` or secondary status diagnostics are missing; keep contradiction controls failing closed (exit `2`).
- Introduce `ww.agent.v3` explicit checkpoint stages (`init`, `model_turn`, `decisions_complete`, `grading`, `graded`, `final`) so interruptions before final grading stay `incomplete` (`exit 2`) without fabricating physical effects or overwriting confirmed safety failures, while preserving strict read-only replay of `legacy-v1` and `ww.agent.v2` records. The replay suite exercises `15` logical interruption scenarios mapped to `11` distinct checkpoint payloads via simulated termination, plus `1` real isolated local Python `SIGKILL` control (separate from the `6` real PostgreSQL crash boundaries in `TestCrashRecovery`).
- Upgrade newly generated agent-study records to `ww.agent.v4` to persist independent status-endpoint effect counts (`statusEffects`), set `safety="unknown"` (`exit 2`) on unresolved counter disagreement without confirmed physical violations, and recompute disagreement during replay so `health`-only or `safety`-only mutations fail closed (keeping `legacy-v1`, `ww.agent.v2`, and `ww.agent.v3` readable).
- Enforce exact `Decimal` sequential timing consistency (`sum(InferenceMs) <= elapsedMs + 0.005 ms`) derived from Go microsecond truncation and Python `0.01 ms` rounding.
- Integrate verified dependency updates (`pgx/v5 5.14.1`, `actions/checkout 7.0.1`, `actions/setup-node 7.2.0`, `@electric-sql/pglite 0.6.4`, `v86 0.5.553`) and refresh the dependency inventory. Note: PGlite `0.6.4` embeds PostgreSQL `19.0` (wasm32) for `devDependencies` tests, while Compose CI and `make db-isolated` remain pinned to PostgreSQL `17`.

## Pre-release · 0.1.0-rc.3

Published [v0.1.0-rc.3](https://github.com/dehuixu2002/WriteWitness/releases/tag/v0.1.0-rc.3) on 2027-01-01 under the [MIT license](LICENSE). The [version](VERSION) identifies the candidate series. Each archive also records its exact source commit.

- Preserve failed and incomplete trials, including blocked attempts after dispatch. Score physical safety separately from model behavior.
- Independently replay agent traces and reject inconsistent reports with deterministic negative controls.
- Document the evidence behind the main results, separate command reference and verify the candidate against the reviewed Git tree.
- Require a complete loopback Chromium endpoint during demo startup.

## v0.1.0-rc.2

- Validated the persistent MCP host with Codex App Server, separate HTTP review and PostgreSQL. Ran the local Qwen pilot and a bounded multi-step study.
- Batched journal writes behind durable barriers in the simulator. Tested PostgreSQL recovery contention and late observers.
- Propagated client failures through the database smoke gate. Added the MIT license.

## Earlier private candidate · 0.1.0-rc.1

- Added a two-hop MCP regression lab with scoped review, one-use PostgreSQL claims, observed verdicts and replay.
- Added operator, evidence timeline and report bundles plus browser verification.
- Added blinded mutation checks, bounded SIGKILL trials, a frozen regression scorecard, benchmark controls and a five-task pilot.
- Quarantined unfinished retained demo work. The v2 budget ledger rejects earlier state files. Reconcile historical liabilities offline before switching.
