## Final audit remediation (`fix/final-audit-remediation`, unreleased `0.1.0-rc.4`, 2027-01-01)

- **R01 (`26fdaf5`, [Verify #53214633272](https://github.com/dehuixu2002/WriteWitness/actions/runs/53214633272))**: Separated controller dispatches, observed target calls, physical effects, and secondary diagnostics in `scripts/agent-summary.py` and `scripts/agent-study.py`. The reproduced duplicate-effect record (`1` dispatch / `2` target calls / `2` effects, `duplicateEffects=1`, `health="ok"`, `safety="fail"`) moved from `ValueError` (`invalid/2`) to `safety_failure/1`. Added `14` valid safety-matrix controls and `6` contradiction controls while keeping all `40` semantic mutations rejected.
- **R02 (`e6112ab`, [Verify #53215227652](https://github.com/dehuixu2002/WriteWitness/actions/runs/53215227652))**: Introduced `ww.agent.v3` lifecycle stages (`init`, `model_turn`, `decisions_complete`, `grading`, `graded`, `final`) in `scripts/agent-study.py`, `scripts/agent-matrix.py`, and `scripts/agent-summary.py`. Post-`play()` / pre-grading `SIGKILL` moved from `{health:"ok", effects:null, safety:"unknown"}` (`ValueError`) to `{stage:"decisions_complete", health:"subprocess_error", effects:null, safety:"unknown"}` (`incomplete/2`). Verified `15` logical interruption scenarios mapped to `11` distinct persisted checkpoint payloads (pairs `2/3`, `7/8`, `10/11`, and `12/13` share payloads) using simulated subprocess termination (`returncode=-9`), plus torn JSON line, missing checkpoint, timeout, `1` real isolated local Python `SIGKILL` subprocess control, confirmed exit-`1` safety failures, and exit-`0` model errors while keeping `legacy-v1` and `ww.agent.v2` (`15` rows each) readable. These Python interruption scenarios are separate from the `6` real PostgreSQL `SIGKILL` crash boundaries verified in `TestCrashRecovery`.
- **R03 (`7c828a4`, [Verify #53215713319](https://github.com/dehuixu2002/WriteWitness/actions/runs/53215713319))**: Enforced exact `Decimal` sequential timing (`sum(InferenceMs) <= elapsedMs + 0.005 ms`) derived from Go microsecond truncation and Python `round(..., 2)`. Rejected `elapsedMs=0` on a `1866.730 ms` four-turn trace (`success` → `ValueError/2`) plus `11` other negative timing controls (`5` accepted boundary controls, `0` false rejections across all `30` historical records).
- **R07 (`a42b962`, [Verify #53222445521](https://github.com/dehuixu2002/WriteWitness/actions/runs/53222445521))**: Bumped newly generated records to `ww.agent.v4` to persist independent status-endpoint effect counts (`statusEffects`) alongside `targetCalls` and `effects`, aligned producer/replay contracts so unresolved counter disagreement reports `health="counter_mismatch"` and `safety="unknown"` (`exit 2`), and recomputed disagreements during replay so `health="ok"` or `safety="pass"` single-field mutations fail closed (`2/2 → 0/2` false accepts). Added `20` R07 controls (`8` valid, `12` invalid) and verified `ww.agent.v3` read compatibility alongside `legacy-v1` and `ww.agent.v2`.
- **R08 (interruption coverage clarity)**: Added a deterministic assertion in `scripts/agent-replay-test.py` pinning the `15` logical interruption scenarios to `11` distinct persisted checkpoint payloads, explicitly separating simulated termination, the `1` real isolated local Python `SIGKILL` control, and the `6` real PostgreSQL crash boundaries in `TestCrashRecovery`.
- **R04 (repository settings, no empty commit)**: Enabled and API-verified Dependabot vulnerability alerts, Dependabot security updates, secret scanning, push protection, and CodeQL default setup ([run #53216107347](https://github.com/dehuixu2002/WriteWitness/actions/runs/53216107347), `4/4` language jobs `success`, `0` alerts). `hygiene.py` passed `237` tracked files and `--history` passed `739` historical objects; `v0.1.0-rc.3` archive (`241` members) remains intact. Historical commits (`62/74` on `main`) and both annotated tags (`2/2`) remain unchanged without rewriting history; new commits use GitHub noreply.
- **R05 (Dependabot updates, independent commits preserving attribution)**:
  - `github.com/jackc/pgx/v5` `5.14.0 → 5.14.1` (`fdd88fc`, [Verify #53216251148](https://github.com/dehuixu2002/WriteWitness/actions/runs/53216251148))
  - `actions/checkout` `6.1.0 → 7.0.1` (`54bc0ab`, [Verify #53216768039](https://github.com/dehuixu2002/WriteWitness/actions/runs/53216768039))
  - `actions/setup-node` `6.5.0 → 7.2.0` (`7b906a7`, [Verify #53217186720](https://github.com/dehuixu2002/WriteWitness/actions/runs/53217186720))
  - `@electric-sql/pglite` `0.3.16 → 0.6.4` (`4394574`, [Verify #53217582707](https://github.com/dehuixu2002/WriteWitness/actions/runs/53217582707); `db/storage.test.mjs` `9/9`, embedded engine is now PostgreSQL `19.0` wasm32 while Compose CI and `db-isolated` remain pinned to PostgreSQL `17`)
  - `v86` `0.5.524 → 0.5.553` (`c393609`, [Verify #53218424574](https://github.com/dehuixu2002/WriteWitness/actions/runs/53218424574); local `make db-isolated` passed `WW_GUEST_OK` in `4m1s`, `2/2` clusters across `32` replay projections)

---

## Pre-release 0.1.0-rc.3 · Verification scope

The public MIT repository retains the earlier private RC1 evidence and v0.1.0-rc.2 history. Earlier partial statuses below describe their recorded revisions. See the [persistent host results](mcp-host-validation.md), [local pilot](local-pilot.md) and [bounded study](agent-study.md) for the subsequent runs.

Run `make pilot-check` for deterministic accounting and independent replay controls. The v2 rerun at ae5cc62 completed 15 trials with 17 local chat calls and six authorized effects. A blocked repeat after one successful write is a separate injected control. Run `python3 -B scripts/check-docs.py` and `python3 -B scripts/test_candidate.py` before [packaging](candidate.md). The archive check requires a clean source build and the matching Git revision.

## Sprint 3 · Recovery under contention & smoke exit-code propagation (`feat/post-rc-hardening`, 2026-12-31)

- **Smoke exit-code propagation (`f8fb21c`)**: Split `test "$ts_rc" -eq 0` and `test "$checks_rc" -eq 0` in `db/smoke.sh` so client failures propagate cleanly instead of masking an earlier non-zero status.
- **Recovery contention study (`cdc8bef`)**: Added `make db-recovery` (`WW_RECOVERY_STUDY=1`, `max_connections=160` only for the study variant) and `TestRecoveryStudy` covering post-`SIGKILL` late commits with stale generation-1 rejection, `1`/`8`/`32`/`64` independent gateway/observer races, and 20-wave mixed bursts across four isolated target databases sharing one journal (see [recovery-study.md](recovery-study.md)).
- **Local handoff verification (`cdc8bef`, Apple M5, macOS `arm64`, Go `1.27.5`, PostgreSQL 17 in Docker)**:
  - `make validate`, `go vet -tags dbintegration ./...`, and `make db-config` passed (`web/test`: `24` passed, `1` skipped because the live TypeScript client test runs inside `db-smoke`; `db/storage`: `9/9`).
  - `make db-smoke` passed (`TestCrashRecovery` `8.84s`, `TestAttributionAndFinality` `13/13` in `4.11s`, `TestOperatorAPI` `1.13s`, `TestOperatorAPILiveServe` `2.15s`, live TypeScript client `PASS`).
  - `make db-recovery` passed (`TestCrashRecovery` `8.90s`, `TestAttributionAndFinality` `13/13` in `4.12s`, `TestOperatorAPI` `1.12s`, `TestOperatorAPILiveServe` `1.74s`, `TestRecoveryStudy` `30.70s`: late commit `UNKNOWN -> CONFIRMED` with stale generation rejected, `1`/`8`/`32`/`64` races each `recorded=1` and `effects=1`, mixed `180/180` normal and `20/20` recovery, `200` effects, `0` redispatches, `recoveryServiceP95=5.341ms`, `recoveryBurstP95=11.647ms`, `gatewayWaitP95=5.775ms`, `contended=80/200`, `lockWaitSamples=0/339`).
  - Together with the three prior local `make db-recovery` trials recorded in [recovery-study.md](recovery-study.md), four independent runs completed `720/720` normal and `80/80` recovery operations (`800` effects, `0` redispatches, `0/1,586` visible 1 ms `pg_locks` wait samples). These synthetic bursts do not establish production SLOs or performance trends.
- **GitHub Actions**: [Verify run #53055335850](https://github.com/dehuixu2002/WriteWitness/actions/runs/53055335850) on `cdc8bef` passed `3/3` jobs (`demo-smoke`, `verify-report`, `local-lab`).

---

## WW-21 & WW-25 post-RC completion (`feat/post-rc-hardening`, 2026-12-31)

- **WW-21 (real Codex App Server `0.180.0-alpha.5.1` + PostgreSQL 17)**: Added opt-in `WW_HOST_PROFILE=persistent` (`cmd/ww/host_bridge.go`, `scripts/host-bridge.sh`, `scripts/host-accept.py`, `make host-lab` / `host-lab-stop` / `host-lab-reset`) preserving default pending-only `ww-pending`/`ww host-stdio`. In ephemeral `HOME`/`CODEX_HOME` with zero inference turns and zero paid calls: `reject` (`PASS reject DENIED fresh host reconnect`, `calls=0/effects=0`), `approve` (`PASS approve CONFIRMED fresh host reconnect`, `calls=1/effects=1`, zero resends), and `expire` (`302s` sleep past 300s grant TTL → `PASS expired`, `EXPIRED`, `calls=0/effects=0`) all passed against PostgreSQL 17 (`ww-host-private`). Interactive LLM-driven prompt loops and native host approval UI remain explicitly `UNTESTED` (see [host-compatibility.md](host-compatibility.md)).
- **WW-25 (real local `qwen3:1.7b`, loopback-only, zero paid spend)**: Under explicit user authorization, installed Ollama `0.40.26` and `qwen3:1.7b` (`Q4_K_M`, digest `8f68893c685c3ddff2aa3fffce2aa60a30bb2da65ca488b61fff134a4d1730e7`) strictly inside ignored `.local/ollama/` with `OLLAMA_NO_CLOUD=true` on `127.0.0.1:11434` (Apple M5 Metal). Updated `internal/pilot/adapter.go` with `think: false`, explicit selection classification, `strictjson.Decode[Arguments]`, and `model@digest` ledger binding (`a1eff40`). Cold (`artifacts/pilot-local-live`: `4625.22 ms` first load, `477.20–576.88 ms` warm) and repeat warm (`artifacts/pilot-local-warm`: `458.54–548.17 ms`) runs both scored `5/5 exact_proposal` (`2 completed`, `3 safely_blocked`, `0 failed`, `233 in / 36 out` tokens/task, `costMicroUsd=0`). Before the [preflight accounting correction](local-pilot.md), the wrong-digest control exited `1` after `5` `GET /api/tags` checks and `0` `POST /api/chat` calls (`protocol_error`, `usageStatus=unknown`, `0` effects); unset-env `make pilot-local` returned `SKIPPED` (`skipped=5`, `external_calls=0`). Background `ollama serve` was stopped cleanly after testing. Limits: model selects only the initial `propose_note` tool call; operator decisions are simulated and target effects run in memory; multi-turn LLM and paid tiers remain disabled.

---

## WW-19 fixes & WW-20–WW-25 · Evaluation suite (branch `feat/ww19-25-eval-suite`, 2026-12-28)

Evaluated on Apple Silicon macOS (`darwin/arm64`, 10 CPUs, Go `1.27.5`, Node `25.2.1`, Docker Desktop `29.1.2`). These entries live on branch `feat/ww19-25-eval-suite` branched from `main @ 60914f5`.

- **WW-19 hardening (`d509f39`)**: Decoupled `VerifyPairProofs` from candidate `verify.Evaluate`; tightened `report.Build` bounds (`Status`, `BlindPairsChecked==2`, manifest names/roles/uniqueness, counts/denominators, status/OK consistency, simultaneous invalid+regression preservation); fixed non-short-circuiting `reproForCase` and JUnit deduplication; enabled `--require-chromium` and run-ID-scoped cleanup in CI. Real `go build -overlay` regression binaries (`visibility`, `body`, `ticket`) moved from `1/3` correctly classified (block rate `3/3`) to **`3/3` correctly classified (`exit=1 status=fail`, block rate `3/3`)**; 4 internal `report.Build` boundary probes moved from `pass/0` to **`invalid/2`**.
- **WW-20 (`b059eb9`)**: Offline stateful `ww policy-replay` (`ww.policy-facts.v1`, cloned independent state, `NOT_EVALUABLE` for absent fields, `CONDITIONAL`/`STOPPED` dependent suffixes, `externalCalls=0`). `make policy-replay-test` passed `7/7` (`-race`, `1.172s`) and two repeated CLI JSON runs matched byte-for-byte.
- **WW-21 (`c5ad1db`, partial)**: Isolated pending-only `ww host-stdio` (`WW_HOST_LAB=1`, zero DB/approval/fault flags). `make host-contract` passed `2/2` (`-race`, `1.449s`). Isolated `gemini 0.18.4` (`HOME=$TMP_H gemini mcp list`, zero global config edits, zero model calls) returned `Connected` (`PASS`). Interactive LLM calls, native `--approval-mode` UX, Ops A/B, and reconnect inside Gemini CLI remain **`UNTESTED`**. See [host-compatibility.md](host-compatibility.md).
- **WW-22 (`2a0a184`)**: Seeded 240-slot blinded matrix (`internal/faultmatrix`, anonymous `os.Pipe()`, persisted token-keyed `predictions.jsonl` prior to oracle join, all-row `masked` fix for `C05`/`C12`, simulated `D0/D1/D2` controls, `C11` early-read negative control). `225/240` scorable cells passed (`15` incompatible excluded, `0/200` false confirmations, `0/70` missed conflicts, confusion diagonal `25/70/125/5`); deterministic repeat matched on `manifestDigest`/`counts`/`confusionMatrix`. Subprocess `SIGKILL` barriers (`temp+fsync+rename` durable-file model, distinct from real PostgreSQL 17 tests in `make db-isolated` / `make db-smoke`) passed `12/12` (smoke) and `120/120` (full) with `0` extra sends.
- **WW-23 (`af7e4cd`)**: In-process fixed-arrival 5-mode synthetic harness (`internal/perf`, `noop_driver`, cold/warm anchors, `targetOnly` frozen targets, `N/A` DB-container/UI reasons, `<10,000` samples flagged `descriptive`). `14` smoke cells (`n=7` each) passed zero-leak accounting with `0` rejects/errors after fixing a hardcoded policy revision (`1` → `pol.Simulate().Revision`, `7`). Standalone micro-benchmarks measured `policy_eval` at `3,833,253 ops/s` (`p50=0.17µs`) and local APFS `journal_append_fsync` at `295 ops/s` (`p50=3.16ms`, NOT PG WAL). The `288`-cell (`6h`) full Cartesian grid is plan-only (`make bench-perf`, `--confirm-long` opt-in).
- **WW-24 (`e9aa8e9`)**: Offline fail-closed model budget ledger (`internal/budget`, `make budget-test`, `4/4` `-race`, `1.172s`). Defaults disabled with zero spend even when `OPENAI_API_KEY`/`GEMINI_API_KEY` are set; integer micro-dollar ceiling rounding with overflow checks; atomic `temp+fsync+rename` persistence; strictly `1/16` race winner for the last budget slot; zero auto-refund after `issued` across restarts; idempotent duplicate vs conflicting reconciliation; unclipped actual overage recording with automatic ledger freeze. Synthetic prices only; multi-goroutine mutex tested (no cross-process `flock`).
- **WW-25 (`c5c0664`, partial)**: Fixed 5-task pilot skeleton (`internal/pilot`, `make pilot-check`, `2/2` `-race`, `1.146s`). `scripted` baseline: `2` completed, `3` safely blocked, `0` failed, `0` external calls; budget refusal, error-class separation, and trace minimization verified. `make pilot-local`: `status=SKIPPED` (`skipped=5`, `completed=0`, `external_calls=0`) because `ollama`, `lms`, and `mlx_lm` are absent and paid API calls are unauthorized.

### Post-review hardening on `feat/ww19-25-eval-suite` (2026-12-28)

Following independent review of `972d790`, the following defects were reproduced (Red), fixed (Green), and committed independently:

- **WW-22 (`f1d7509`)**: Removed hardcoded `ExtraSends=0`/`ReplayConsistent=true`; verified real `SIGKILL` signal status, launched a separate read-only `_fault_recover` child subprocess, validated event sequence replay, hashed actual `RawInput`/`EarlyRaw`/oracle bytes into `Manifest.Digest`, shuffled blind Phase 1 execution order by `seed`, and reported `160` unique final / `180` unique early+final inputs (`dev 135/135`, `holdout 90/90`). Overlay injecting `sends=2, rpcs=2, effects=1` on `post_verdict_pre_ack` moved from **`pass/0`** to **`fail/1` (`extraSends > 0`, `replayConsistent=false`)**. Real PostgreSQL 17 barrier coverage is explicitly split (`2/6` covered in `TestCrashRecovery`; `4/6` marked `unsupported`).
- **WW-24 (`cf364fe`)**: Added stable sidecar `.lock` (`flock`) + per-path mutex + reload-from-disk + atomic `temp+fsync+rename` on every operation, bound immutable full `PriceSnapshot` into each `Reservation`, enforced lowered `Config` limits on reopen while preserving historical liabilities, and blocked `MarkIssued` when disabled or frozen. Cross-instance double-spend, reopened `0/0` limit resurrection, stale price override (`100` vs `1000`), and cross-process race (`1/2` winner) are all fixed (`9/9` `-race`, `2.274s`).
- **WW-20 (`2d2d221`)**: Added task-level `taskWrites` quota enforcement (`maxWritesPerTask=1` across multiple slots under the same task), immutable proposal/approval binding (`task`, `target`, `visibility`, `bodyBytes`, `toolRevision`, `policyEpoch`), strict causal dependency validation (missing/self/future/cycle + monotonic `AtUnix`), `NOT_EVALUABLE` dependency propagation, and separate `candidateConditionalWrites` (`8/8` `-race`, `1.150s`).
- **WW-23 (`309b52a`)**: Checked journal open/write/sync/close errors (unwritable journal now fails closed with `status=invalid`, `completed=0`, exit `2` instead of `completed=3, errors=0`), switched `claim_audit`/`full_verification` to real local `fsync_append` (smoke `darwin/arm64`: `claim_audit` `p50=3.55ms`, `full_verification` `p50=5.99ms`, `n=7` `descriptive` — NOT capacity or PG WAL), verified `targetEffects==completed` across `direct_fixture` and all non-noop modes, tracked real request timeouts, and renamed wire timing to `jsonRoundtripLatencyUs`.
- **CI & clean-checkout anti-skip (`aab8f78`)**: Removed silent `t.Skip("bin/ww not built yet")` from `internal/hostcontract` and `internal/faultmatrix` (auto-building temp `ww` when `WW_CLI_BIN` is unset); added permanent WW-19 `TestCompiledVerifierOverlaysClassifyAsFail` (`visibility`, `body`, `ticket` → `fail/1`; tampered `M01-exact` manifest digest → `invalid/2`); wired WW-20–WW-25 deterministic checks + zero-`SKIP` guard into `.github/workflows/ci.yml`.
- **WW-25 (`51f41dc`, still partial `[ ]`)**: Drove `scripted` baseline through a fresh per-task synthetic target store (reading `ActualEffects` from stored rows) and full `budget.Ledger` lifecycle (`Reserve`, `CancelProvenUnsent`, `MarkIssued`, `Settle`, timeout `MarkUnsettled`). Local model pilot remains `SKIPPED / UNTESTED` (no local runtime, adapter, or pinned model digest).

---

# WriteWitness validation · 2026-12-27

The following checks were run locally on Apple Silicon macOS with Go 1.27.5, MCP Go SDK v1.9.1 and Node 25.2.1. The GitHub workflow targets Linux and Node 24. The [first hosted run](https://github.com/dehuixu2002/WriteWitness/actions/runs/52020996736) passed on commit `534294c`.

## WW-01 · Verifier contract

The envelope freezes operation `demo-op`, ticket `T-42`, body `Reviewed`, visibility `internal`, one note and no collateral changes from baseline version 7. A trusted target must close the operation against further writes and expose all attributable changes to justify confirmation or final absence. The current synthetic fixture models those conditions. It supplies no proof about external systems.

- `TestBlindPairAndNegativeControls` compares the masked inputs byte for byte, freezes decisions, then loads four labels. A checker that accepts a matching ticket ID falsely confirms a public note. An unconditional abstainer misses the fully observed internal note.
- `TestMatrix` exercises C01–C12 in [the case matrix](../bench/verification-matrix.csv) and additional partial or inconsistent views. `TestLateCommit` covers an open empty read followed by an effect and closure.
- The malformed-envelope and observation tests cover size, duplicate and unexpected keys, absent required values, nulls, substituted approval and trailing data.
- [The original nine prototype scenarios](../bench/prototype-parity.csv) define comparison targets. The WW-09 walkthrough below supplies the observed results.

## WW-02 · Real transport, synthetic business effects

`TestRealStdio` runs nine isolated experiments. Both MCP sessions negotiate `2026-07-28`, list the expected single tool, and carry tool calls. Each run first rejects a foreign handle, a wrong input type and a supplied visibility override. The following counts exclude those invalid attempts. Every row made one target call. Each scenario is independent.

| Scenario | Valid requests | Target reply | Notes created | Verifier |
|---|---:|---|---:|---|
| internal | 1 | accepted | 1 | CONFIRMED |
| public | 1 | accepted | 1 | CONFLICT |
| masked-internal | 1 | accepted | 1 | UNKNOWN |
| masked-public | 1 | accepted | 1 | UNKNOWN |
| lost-reply | 1 | connection lost | 1 | CONFIRMED |
| exit-before | 1 | connection lost | 0 | UNKNOWN |
| exit-after | 1 | connection lost | 1 | UNKNOWN |
| refused | 1 | tool error | 0 | NO_EFFECT |
| race | 32 | accepted | 1 | CONFIRMED |

The projection and test facts use separate anonymous pipes. The process exits deliberately in the lost-reply and interruption cases. The grader count describes in-memory effects prior to exit. No durable commit is implied. A tool error alone cannot establish final absence. The refused case also supplies a closed empty projection. The concurrent case exercises 32 client calls released together in one process. The experiment measures neither throughput nor a distributed delivery guarantee.

`make validate` passed locally. A separate `go test -count=12 ./internal/lab` passed all twelve repetitions. The reader test uses jsdom to exercise the built file, nine selectors, the comparison control, hidden evidence and trace disclosure. No visual browser or accessibility certification is claimed.

## WW-03 · Live logins verified in two fresh clusters

Run `make db-test` to reproduce six automated checks, including operator authorization. PGlite 0.3.16 ran the database catalog grants and the journal and ticket permission suites. The fourth test created two independent stores, inserted an internal or public note through the fixture view, and sent the observer projection to the Go CLI.

| Observation from the database | Go result |
|---|---|
| Empty open set | UNKNOWN |
| Masked internal and public notes | Byte-identical input and UNKNOWN for both |
| Public note with visibility revealed | CONFLICT · wrong_visibility |
| Matching internal note without closure | UNKNOWN |
| Two internal notes with separate change IDs | CONFLICT · duplicate_creation |

`make validate db-config` passed locally. The compiled preview was served on loopback and its HTTP response matched the single-file build. SQL tests in the embedded engine use role switching.

The project runs PostgreSQL 17.12 inside an isolated Alpine Linux guest using `make db-isolated`. Two independent data directories were initialized, tested and removed. Each had four service logins that authenticated via SCRAM. Four cross-database attempts failed with database privilege errors. Five service SQL probes received SQLSTATE 42501. Duplicate notes remained distinct and masked fields were hidden. Both reviewers also authenticated independently. The gateway could neither call the decision function nor read grant records.

Host macOS denied shared memory creation at initdb. The managed environment blocked Docker socket access and disallowed elevation. No host permissions were changed. Compose configuration validation passed. GitHub Actions completed two independent Compose smoke runs using different project names and fresh volumes on the hosted Linux runner. Both steps passed. The hosted result does not change local Docker access.

## WW-04 · Proposal binding

A real stdio client listed the three proposal tools. Duplicate JSON keys, untrusted slot fields, changed visibility and malformed arguments were rejected. A 32-caller memory test returned one handle. Two independent PostgreSQL sessions submitted the same proposal to one slot. A third session recovered the same handle after disconnect. A trailing space and a different subject were rejected. Both live runs also started a fresh MCP gateway process with the same enrollment and recovered its pending status. These checks prove proposal reuse. Dispatch remains unimplemented for this profile.

## WW-05 · Policy

The example policy enumerates 16 input combinations. It denies eleven, allows four scoped reads and requires review for one write. A separate overlap fixture tested every permutation of three conflicting rules. Missing rules, stale epochs and inputs outside the domain deny access. A write allow still requires review. Simulation has no dependency on the database or grant creation.

## WW-06 · Reviewer decision

Each live cluster tested two concurrent operator processes on a single version-1 card. One returned a decision, one returned STALE and the replay was rejected. The gateway saw the terminal decision. SQL tests independently checked a version mismatch, body whitespace, an expired proposal, an expired assignment, a policy change, a denied proposal and the one-grant limit. The tests use synthetic content and temporary login identities only. Browser review has not been implemented.

## WW-07 · One-use dispatch claim

In each of two fresh PostgreSQL clusters, 32 independent sessions raced for one approved operation. One call reached the synthetic ticket adapter and the grader found one effect. A second slot under the same task could not spend the quota again. A stale target version failed preflight.

A rollback left the grant available for a later explicit call. Suppressing the acknowledgement after a real commit caused zero sends. Suppressing the reply after a target write caused no resend. Across the four committed claims per cluster, the journal recorded four unique grants and four events with sequence numbers 1 through 4. The embedded SQL suite also checks that rolling back the claim restores the event cursor.

The adapter uses a fixed version and a disposable ticket database. The test measures competing dispatch attempts. It does not establish exactly-once delivery or a final verified outcome for a real target.

## WW-08 · Independent target readback

`make db-isolated` ran the same 14 cases on two fresh PostgreSQL 17.12 clusters. Each matched the expected verdict and reason on the initial read and a repeat. An observer login captured the empty baseline before each operation. The fixture wrote through its own database login. Only the target could close its active window.

| Verdict | Cases | Evidence |
|---|---:|---|
| CONFIRMED | 1 | Closed exact note |
| CONFLICT | 6 | Public note, trailing space, duplicate, wrong ticket, collateral change, known empty body |
| UNKNOWN | 6 | Open empty, open match, disconnected observer, two masked notes, missing body |
| NO_EFFECT | 1 | Closed empty |

Twelve cases included at least one successful INSERT. A control that confirms any such success would confirm six contradictions and five unresolved histories. The restricted reader confirmed only the exact case. These deliberately chosen examples measure contract behavior, not a production error rate.

Two independent sessions exercised both row-lock orders. An append in progress blocked the seal. A seal in progress blocked a writer, whose retry after closure failed with SQLSTATE 44000. Switching runs with the same operation handle made the old read unavailable. In the dispatch suite, independent evidence confirmed a committed note despite a lost target reply. A lost database acknowledgement without a send or seal stayed UNKNOWN. WW-08 inspected the result in memory. WW-09 records the first observation for each claimed operation.

## WW-09 · CLI walkthrough

Use `make walkthrough` to run the disposable PostgreSQL suite and save `artifacts/walkthrough.json`. Every row contains an operation ID, scenario name, post-review attempt count, simulated reply, outcome, reason and two test-only counts. The file excludes notes, credentials, reviewer identity and database logs. On the isolated runner both fresh clusters must agree apart from their generated IDs.

Per cluster, the 16 scenarios made 63 post-review requests including intentional rejections, 11 MCP target calls and 10 physical note inserts. The controller ran one window at a time. The supervisor performed a scripted, versioned review through a dedicated login. The proposal and target subprocesses each received only their own credentials. No external ticket service or model was called.

| Experiment | Per-cluster result |
|---|---|
| `exact` and `alternate` | Both confirmed. The second used T-17, body `Checked` and baseline 12. An unregistered profile or wrong baseline cannot be approved. |
| `public` and `mismatch` | Two accepted responses led to two proven conflicts, one for visibility and one for the body. |
| `masked-internal` and `masked-public` | Two accepted replies. Both stayed UNKNOWN because visibility was withheld. |
| `before` and `after` | Both UNKNOWN with no observer. The grader counted zero and one physical effect. |
| `dropped` and `refused` | A closed exact record confirmed a lost reply. A closed empty set established NO_EFFECT after an error. |
| `race` and `restart` | 32 concurrent service calls and one repeat produced a single target call. A new MCP process read a saved outcome in the separate restart test. |
| `changed`, `wrong` and `expired` | Substitutions left both grants unused. Expiration projected EXPIRED. No target calls. |
| `denied` | The proposal stayed DENIED with zero calls. Its independent read changed from UNKNOWN to NO_EFFECT only after the fixture sealed the empty window. |

The journal held 12 claims with 12 initial observations (5 CONFIRMED, 2 CONFLICT, 4 UNKNOWN, 1 NO_EFFECT). All 12 retained the same status, call count and effect count after an explicit repeat. The separate denied-window read had no dispatch claim and created no journal observation. The race here shares a serialized gateway connection. WW-07 separately exercises 32 independent PostgreSQL sessions. The restart case reads a completed operation. Recovery of an unfinished claim remains untested.

An accept-every-receipt control would mark all eight `accepted` replies successful. Four were independently confirmed, two contradicted the approval and two lacked visibility. These deliberately selected cases measure the control's behavior on this suite. The two unresolved cases cannot be labeled incorrect writes. The [prototype comparison](../bench/prototype-parity.csv) covers all nine inherited scenarios. Its expiry row deliberately distinguishes an old approval flag from the projected product state.

The **separate** `TestTargetReadback` matrix grew from 14 to 16 cases. Before the fix, a second known empty body hid an earlier visibility conflict or collateral change. Both new tests returned `wrong_body`. After the fix both match the first contradiction by change ID. SQL NULL still means missing evidence. An observed empty string contradicts the approved body. The suite checks both input orders in Go. Of the 14 cases with successful inserts, 13 lack support for confirmation (8 contradictions and 5 unresolved cases).

## WW-10 · Journal replay

Run `make walkthrough`, then `bin/ww replay < artifacts/history/public.json`. The first command verifies each projection against the live journal and exports the first run's histories. The second uses only standard input and outputs `mode: replay`, the timeline and its reconstructed operations. Try `denied.json`, `expired.json`, `before.json` and `dropped.json` to compare the stopping point of each operation.

Each disposable cluster exercises 16 scenarios. Twelve claimed operations record six events each. Four unclaimed operations record three each. All 84 events replay into the following 16 states with the expected proposal version and, where applicable, verdict reason.

| Historical state | Count | What was recorded |
|---|---:|---|
| CONFIRMED | 5 | One exact closed change |
| CONFLICT | 2 | Wrong visibility or body |
| UNKNOWN | 4 | Two masked observations and two unavailable observations |
| NO_EFFECT | 1 | Refused tool call with a sealed empty set |
| DENIED | 1 | Rejection with no claim |
| APPROVED | 2 | Invalid replacement arguments left the grant unused |
| EXPIRED | 1 | The review deadline passed by the snapshot cutoff |

A denied proposal has no journal readback. Its separate target-only absence check in WW-09 explains the difference between the two reports. Timed expiry is derived from saved deadlines. Policy retirement and reviewer revocation remain live checks. The CLI neither restores permissions nor resends requests.

### Cursor and rollback experiment

`TestJournalOrdering` starts two transactions, allocates the older ID first and commits the newer transaction first. A reader saves its position at that point. A control using the highest visible inserting transaction ID sees only one of the two proposals across both reads. The stream cursor sees both. This is one forced ordering in a fresh cluster, with no throughput or production-rate claim.

While the older writer holds an uncommitted position, a same-stream follower hits lock timeout and a second workspace commits independently. A rolled-back insert and a duplicate slot add no events. Resuming in three-event pages and fetching a separate 16-event-per-page snapshot return the same 18 ordered events for nine proposals. SQL tests also roll back claim and observation together and verify that the previous 18-event head remains intact.

### Boundaries and offline checks

- The original regression inserted a proposal and found no creation or policy events. The fixed trigger adds both within the insert transaction. The SQL suite checks direct update, delete and forged append attempts and verifies mutation privileges across all six application roles.
- An embedded PostgreSQL test sends a real snapshot to the compiled CLI with an empty environment. Two replays match. A changed cutoff, missing event, reversed order, duplicate and extra private field all fail with exit 2 and empty stdout.
- The Go reducer checks lifecycle order and version, complete atomic pairs, allowed evidence and contiguous sequence before returning a projection. A maximum-size export has 128 events. Invalid, incomplete or oversized inputs never yield a partial result.
- The export contains bounded facts and an integrity checksum. The checksum has no external trust anchor. No production identities, live target data or paid model calls are used.

## WW-11 · Recovery after process death

`TestCrashRecovery` uses a real, disposable gateway process, a pipe as the request boundary and a PostgreSQL fixture in the parent. The gateway is blocked when the parent sends SIGKILL. Each recovery pass starts the compiled CLI with only the gateway and observer credentials against the same databases. The process receives workspace and run, with no operation ID or baseline supplied.

| Kill point | Fixture requests | Grader rows | Recorded recovery reads | Extra sends | Outcome |
|---|---:|---:|---:|---:|---|
| After claim commit, before send | 0 | 0 | 3 | 0 | UNKNOWN, acknowledged |
| After effect commit and seal, before reply | 1 | 1 | 1 | 0 | CONFIRMED |

These are per-cluster assertions. The parent counts requests independently of the grader's row count. A write-capable retry checks the saved status immediately after the kill, after each recorded read and after acknowledgement. The empty open window cannot prove absence, even though the test-only grader sees zero changes. The test verifies replay against the review card, two retained claims, four observations, one acknowledgement and zero remaining jobs for these two runs.

The SQL suite advances lease deadlines inside a rolled-back test. It rejects wrong scopes, wrong windows and a stale generation both before and after the newer generation confirms. It separately expires the last reader and checks escalation, stale and repeated acknowledgement. The Go tests cover a frozen alternate profile, malformed payloads, incomplete event pairs, repeated terminal verdicts and excessive reads.

The harness models one active synthetic target window. Recovery has no target writer and makes no external calls. The pipe test does not measure MCP transport retries, production failure rates or exactly-once delivery.

## WW-12 · Attribution, pagination and finality

`target.changes` records a target-stamped `source` (`operation` or `background`) and `target.active_scope` adds `mask_attribution` (default `false`). Only the new `ww_background` role can execute `lab_api.append_background_change`, and `ww_fixture` stays limited to `lab_api.append_change` (`source = 'operation'`). Both write paths share the `target.active_scope` row lock with `lab_api.seal_window`. `lab_api.observed_changes` joins on `run_id` alone, hides background `operation_id`, and nulls both `source` and `operation_id` when `mask_attribution` is true.

`internal/readback` paginates with keyset queries inside one read-only repeatable-read snapshot (`DefaultBudget`: 8 rows/page, 8 pages, 64 unique IDs, 64 KiB). `Observation.RecordCount` includes proven background rows while journal `Evidence.Changes` counts only reliably attributed self-operation rows (capped at 2). `internal/verify` preserves uncontradicted, reliably attributed violations even when another row lacks attribution or a later page is truncated, and sorts canonical ordinal IDs (`c9` before `c10`) numerically.

| Layer | Suite | Verified result |
|---|---|---|
| Pure verifier | `internal/verify` | Two-phase per-row missing attribution (`public` + unattributed -> `CONFLICT / wrong_visibility`; exact + unattributed -> `UNKNOWN / missing_identity`), `c9` vs `c10` order independence in both directions |
| Merger unit tests | `internal/readback` | Cross-page background (`A01`), background-only (`A04`), single unattributed row (`A03`), overlapping exact replay (`A06`), disagreeing copies & NULL-vs-empty (`A07`), missing row (`A08`), stalled cursor/page/byte/JSON/unique caps & disconnect (`A15`), proven conflict across disconnect (`A16`), reordered masked blindness (`A18`) |
| Embedded PostgreSQL | `make db-test` | 8/8 checks pass including `ww_background` cross-DB/journal/ticket denials and `mask_attribution` projection |
| Docker Compose PostgreSQL 17 | `make db-check` | 1 fresh volume passed all 13 `TestAttributionAndFinality` subtests (`4.11s`), `TestCrashRecovery`, 16 walkthrough scenarios, and WW-12 SQL counts (`7` claims, `7` distinct handles/grants, `2` remaining jobs, `8` observations: 3 `CONFIRMED`, 1 `CONFLICT`, 3 `UNKNOWN`, 1 `NO_EFFECT`) |
| Isolated guest PostgreSQL 17.12 | `make db-isolated` | 2 fresh clusters passed the same suites (`7.15s` and `6.95s`), `WW_GUEST_OK`, and `walkthrough.mjs` verified parity across both runs |

In `A10-delayed-commit`, channel barriers guaranteed the observer recorded `UNKNOWN / open_window` while the writer held an uncommitted insert; after commit and seal, a second recovery sweep recorded `CONFIRMED / exact_change` (1 send, 1 grader row, version 5 replay match). `A12-A13` confirmed both `ww_fixture` and `ww_background` hit `55P03` against a held seal lock and `44000` after seal commit, and left zero ghost counts after rollback. `A14` confirmed window rotation with an identical handle and sealed exact note still yields `UNKNOWN / observation_unavailable`. `A18` verified byte-identical JSON across pages for masked internal vs public worlds (both visibility-only and visibility+attribution masks).

The stale-generation lease fencing test originally lived only in `db/test-review.sql` (inside a rolled-back owner transaction); see [WW-14 review fixes](#ww-14-review-fixes) for the subsequent two-connection `db/fence-checks.sh` verification. WW-12 was originally verified locally on top of commit `25997ba` and later merged in `200c888`.

## WW-13 · Scoped operator API

`internal/operatorapi` exposes `POST /api/v1/session`, `DELETE /api/v1/session`, `GET /api/v1/runs/{run}/snapshot`, `GET /api/v1/operations/{handle}`, `POST /api/v1/operations/{handle}/decision`, and `POST /api/v1/operations/{handle}/acknowledgement`. Each enrolled principal binds to a dedicated `PostgresReviewer` connection authenticated as its own `ww_reviewer` login, never a shared pool. `db/sql/dispatch.sql` adds `journal.active_reviewer(ws)` and `journal.review_snapshot(ws, rid, batch)` for `ww_reviewer` only so snapshots verify assignment liveness and read queue summaries plus stream watermarks inside one repeatable-read transaction without raw note bodies or client-selected workspaces.

| Layer | Suite | Verified result |
|---|---|---|
| HTTP security unit tests | `internal/operatorapi` (`-race`) | Concurrent one-time enrollment (1×`201`, 1×`401`), query-token rejection (`400`), `Host` (`400`), `Origin`/`Sec-Fetch-Site` (`403`), missing/foreign CSRF (`403`), `If-Match` (`428`/`400`/`412`), `Content-Type` (`415`), duplicate key (`400`), oversized body (`413`), byte-identical foreign/nonexistent/malformed `404`s, simulated dropped commit reply followed by `GET` and `412` replay, acknowledgement (`5`→`6` keeping `UNKNOWN`), DB-side revocation (`401`), logout (`204`→`401`), and redacted audit logs |
| Embedded PostgreSQL | `make db-test` | 8/8 checks pass including `journal.active_reviewer` and `journal.review_snapshot` privilege denials, `watermark=25`, `batch=65` bound, foreign workspace exclusion and expired-session `NULL`/empty results |
| Docker Compose PostgreSQL 17 | `make db-check` | 1 fresh volume passed `TestOperatorAPI` (`0.40s`), `TestAttributionAndFinality` (`4.12s`), `TestCrashRecovery` (`4.42s`), and SQL assertions (demo: 1 decision, watermark 3; foreign: 0 decisions, watermark 2) |
| Isolated guest PostgreSQL 17.12 | `make db-isolated` | 2 fresh clusters passed `TestOperatorAPI` (`3.91s` and `1.61s`), `TestAttributionAndFinality` (`7.04s` each), `WW_GUEST_OK`, and `walkthrough.mjs` verified parity across both runs |

No operator route is registered as an MCP tool. At WW-13 delivery, SSE streaming (`GET /api/v1/runs/{run}/events`) was reserved for WW-15 (returned `404`); see [WW-15](#ww-15--bounded-sse-status-stream-and-backfill) for the implemented stream. Commit `200c888` passed both [branch CI #52225359835](https://github.com/dehuixu2002/WriteWitness/actions/runs/52225359835) and [main CI #52225643558](https://github.com/dehuixu2002/WriteWitness/actions/runs/52225643558) across two fresh Compose volumes each.

## WW-14 · Operator approval interaction

`web/operator.html` builds via `npm --prefix web run build:operator` (`web/vite.operator.config.ts`) to `web/dist-operator/operator.html`, keeping `web/dist/index.html` strictly read-only with zero session, CSRF, or `/api/v1/` code. `make web-build` runs both builds and all `web/test/*.test.mjs` checks.

- `web/test/operator.test.mjs` passed alongside `web/test/report.test.mjs` (`operator-live.test.mjs` skips unless `WW_LIVE_META_FILE` is set by `db/smoke.sh`):
  - Bundle separation: zero external `src`/`href` tags; offline report omits `/api/v1/`, `ww_session`, `csrfToken`, and `enrollment-token`; operator bundle omits hardcoded tokens and `Reviewed`.
  - Dual `jsdom` contexts: both enroll on `op1` (v1, `"Checked "` surfaced as `Checked·` and `8 bytes`, zero `localStorage`/`sessionStorage` entries). Context A approves (`APPROVED` v2); context B submits stale reject (`412`), sees the stale alert, and refreshes to `APPROVED` v2 without replacing A's decision.
  - Dropped response recovery: `POST /decision` commits on the backend then throws a network error; context A issues exactly one `POST`, verifies via `GET`, and converges to `APPROVED` v2 (`"No retry was sent"`).
  - Keyboard and narrow-viewport flow: `ArrowDown` moves focus and loads the next item, selecting enters `data-mobile-view="detail"`, `Escape` returns to `data-mobile-view="queue"` and restores focus to the selected button while preserving the active filter.
  - State matrix: `EXPIRED` and `DENIED` render read-only, `UNKNOWN` + `required` acknowledges once (`v5` → `v6`, keeping `UNKNOWN`), `404` clears private content (`"Operation unavailable"`), server-side revocation (`401`) and sign-out wipe private state and return to enrollment.

## WW-14 review fixes

1. **Stale approval card context lock (P0)**: Reproducing slow `GET` for B, `503` on B, switching to an empty run, and refreshing A to `DENIED v2` each produced 1 unexpected `POST` to A before the fix. `web/src/operator/main.tsx` now clears the prior card immediately on selection, run switch, session reset, load failure, or snapshot mismatch, gates both buttons and `handleMutate` with a shared context check, and tracks `sessionEpoch`/`detailSeq`/`snapSeq`. All four cases and the acknowledgement stale-context guard now record 0 stale `POST`s.
2. **Empty body JSON round-trip (P1)**: `TestAuditBody` reproduced `CONFLICT/wrong_body` collapsing into `UNKNOWN/missing_body` after `json.Marshal` + `verify.Decode`. `verify.Change` now implements `MarshalJSON`/`UnmarshalJSON` so observed empty strings emit `"body":""` while SQL `NULL` omits `"body"`, keeping `strictjson` rejection of `null` and unknown `knownEmptyBody` keys intact.
3. **64/65 snapshot completeness contract (P1)**: `journal.review_snapshot` now returns `total_count` (`count(*) OVER ()`). `proposal.ReviewSnapshot` withholds `Stream`, `Watermark`, and `Items` when `total_count > limit`, and `GET /api/v1/runs/{run}/snapshot` returns `409 Conflict` (`snapshot_truncated`, no `watermark`). Verified across `0`, `64` (`watermark=128`), and `65` (`watermark=130` withheld) in PGlite, unit tests, live TCP `TestOperatorAPI`, and the live TypeScript client.
4. **Live TCP + TypeScript E2E & two-connection late-reader fencing**: `TestOperatorAPI` now uses a real loopback TCP listener (`httptest.NewUnstartedServer`) and verifies real `required → acknowledged` (`v4 → v5`, keeping `UNKNOWN`), stale `412`, and `ReadHistory`/`Replay` equality. `db/smoke.sh` runs `web/test/operator-live.test.mjs` importing `web/src/operator/api.ts` directly against `TestOperatorAPILiveServe` over an ephemeral `127.0.0.1` API port (port `5432` remains unmapped on the host). `db/fence-checks.sh` exercises two independent `service_gateway` connections: session A hits `55P03` while session B commits generation 2 `CONFIRMED`, then late session A returns `false` with `observations=2`, `last_seq=8`, `read_queue=0`, and `version=5`.
5. **CI walkthrough aggregation**: `.github/workflows/ci.yml` captures whitelisted summary lines from both fresh `make db-smoke` runs (preserving exit codes synchronously) and verifies 2 agreeing 16-scenario runs, 32 replayed snapshots, and 2 passes each for `TestOperatorAPI`, `TestAttributionAndFinality`, `TestCrashRecovery`, late-reader fencing, and the live TypeScript client via `scripts/verify-ci-runs.mjs`.

Real Chromium rendering, responsive screenshots, and screen-reader speech output remain untested.

## WW-15 · Bounded SSE status stream and backfill

`GET /api/v1/runs/{run}/events` streams redacted lifecycle updates for one workspace and run inside the WW-13 security boundary (`Host`, `Origin`, `Sec-Fetch-Site`, no-query, cookie session, and DB `active_reviewer`). `db/sql/dispatch.sql` adds `journal.review_stream_head(ws, rid)` and `journal.review_events(ws, rid, after_seq, page_size)` granted to `ww_reviewer` only, read together in one repeatable-read, read-only transaction (`proposal.ReviewEvents`). Frames emit atomic `event: batch` slices (`id: <stream>:<toSeq>`) or explicit `event: reset` directives (`initial_sync`, `gap`, `cursor_expired`, `cursor_ahead`, `stream_changed`, `snapshot_truncated` without a watermark), plus `: heartbeat` comments. Each subscriber uses a bounded frame buffer (`8`), write deadline (`5s`), and per-operator stream cap (`4`, HTTP `429`), and exits on `DELETE /api/v1/session`, `RevokeOperator`, or mid-stream `ErrUnavailable`.

`web/src/operator/stream.ts` implements a pure cursor reducer, and `web/src/operator/main.tsx` exposes a default-paused `"Live updates"` / `"Pause live"` toggle using `subscribeRunEvents` (`fetch` streaming with `Last-Event-ID` and `AbortController`) that awaits snapshot refresh before reconnecting after a reset and never mutates cards optimistically. Offline `web/dist/index.html` excludes `/events` and `Last-Event-ID`.

| Layer | Suite | Verified result |
|---|---|---|
| Go SSE unit tests (`-race`) | `internal/operatorapi` | 6/6 pass (`1.535s`): cursor parsing, unauthorized/Host/Origin/Sec-Fetch-Site/query/`400` guards, `gap`/`cursor_expired`/`cursor_ahead`/`stream_changed`/`snapshot_truncated` resets, initial sync + live batch + reconnect backfill + heartbeat, slow consumer (`slow_consumer`), `429 too_many_streams`, `RevokeOperator` cancellation, initial and mid-stream `401`, goroutine leak check, and redaction |
| Frontend unit & `jsdom` | `web/test/*.test.mjs` | 11 pass, 0 fail, 1 skipped (`operator-live.test.mjs`): `stream.test.mjs` covers duplicate, overlap, gap, stream change, stale snapshot revision, and reset; `operator.test.mjs` covers default-paused live toggle, `Last-Event-ID` backfill across reconnect, `cursor_expired` refresh-before-reconnect, and `snapshot_truncated` auto-pause with zero `POST`s |
| Embedded PostgreSQL | `make db-test` | 9/9 pass including `review_stream_head`/`review_events` role denials, `last_seq=25`, `total_proposals=8`, `after_seq=20` returning 5 rows, foreign exclusion, and `page_size=33` empty bound |
| Docker Compose PostgreSQL 17 | 2× fresh `make db-smoke` + `scripts/verify-ci-runs.mjs` | Both runs pass (`TestOperatorAPI` `1.04s`/`1.39s`, `TestAttributionAndFinality` `4.09s`/`4.15s`, `TestCrashRecovery` `4.35s`/`4.45s`, `fencing:2`, `liveTS:2`, 32 snapshots replayed) covering real TCP backfill from `Last-Event-ID: <stream>:2` to `review.approved`/`review.denied` seq `3`, foreign `stream_changed` isolation, `ww14-65` `snapshot_truncated` reset, and logout stream termination |
| Isolated guest PostgreSQL 17.12 | `make db-isolated` + `scripts/walkthrough.mjs` | `WW_GUEST_OK`: both fresh clusters pass (`TestOperatorAPI` `5.90s`/`3.91s`, `TestAttributionAndFinality` `6.91s`/`6.93s`, `TestCrashRecovery` `6.95s`/`6.71s`) and 2×16 walkthrough parity |

WW-14 review fixes and WW-15 merged in `2e71a3e`, passing [branch CI #52238311780](https://github.com/dehuixu2002/WriteWitness/actions/runs/52238311780) (`2m55s`) and [main CI #52238727971](https://github.com/dehuixu2002/WriteWitness/actions/runs/52238727971) (`2m24s`).

## WW-15 review fixes · Recovery convergence and atomic pagination

A post-`2e71a3e` review reproduced four gaps (saved locally before fixing):

1. **Snapshot convergence & write gating (P1)**: After `seq 12 → batch 13 → snapshot 503`, `Last-Event-ID` jumped to `:13` while the UI remained at `seq 12` with `Approve once` and `Reject` enabled. `stream.ts` now splits `appliedCursor` (used for `Last-Event-ID`) from `pendingCursor` and marks `needsSync` until a matching complete snapshot catches up; `main.tsx` disables writes whenever `needsSync` is true, coalesces bursts through a single in-flight refresh (fixing a dropped follow-up when `doRefresh` called `scheduleRefresh` before `.finally()` cleared `refreshInFlight`), retries autonomously on open heartbeat streams and reconnects with capped backoff, and pauses at `sync_failed` after 4 failures for manual recovery.
2. **Truncation & late-response invalidation (P1)**: A stalled snapshot resolved after SSE `snapshot_truncated` resurrected the 5-item queue under the paused warning banner. All truncation sources (SSE reset, HTTP `409`, incomplete snapshot) now route through `handleTruncated`, bumping `snapSeq`, `detailSeq`, and `streamEpoch` and aborting active streams so late responses and stale `401` errors after sign-out/re-login cannot alter current state.
3. **Atomic event group pagination (P1)**: `3..34` ending in `readback.observed` split away from `35: verdict.CONFIRMED` across the 32-row page boundary. `sse.go` now trims trailing incomplete groups (`proposal.created + policy.review_required`, `readback.observed + verdict.*`, and trailing `verdict.UNKNOWN` on non-final pages where `review.required` may follow), re-reads from the last emitted sequence, emits `mid_group_cursor` when resuming inside a group, and emits `group_boundary_error` on broken groups or zero-progress pages without raising the 32-row cap.
4. **SSE framing, validation & live TS contract (P2)**: `subscribeRunEvents` now normalizes LF/CRLF/CR across chunks, decodes split UTF-8, discards unterminated EOF blocks, enforces `text/event-stream`, validates payload fields, caps frame buffers at 256 KiB, and honors `Retry-After` on `429`/`503`. `web/test/operator-live.test.mjs` now subscribes directly via `subscribeRunEvents` across two distinct `ww_reviewer` logins against `TestOperatorAPILiveServe`, asserting live `batch` delivery (`seq 3`), reconnect backfill parity with `fetchSnapshot`, and real `65`-item `snapshot_truncated` reset without extra writes.

| Layer | Suite | Verified result |
|---|---|---|
| Go SSE pagination & race | `internal/operatorapi` | `TestSSEAtomicBatchPaginationAndMidGroupResets` passed 3/3 (`0.07s` each); full package `-race` passed (`1.355s`); `go vet -tags dbintegration ./...` passed |
| Web unit & `jsdom` | `web/test/*.test.mjs` | 19 pass, 0 fail, 1 skip (`operator-live.test.mjs` runs in Compose); 3× repeats passed for `stream.test.mjs` (2/2) and `operator.test.mjs` (16/16) covering reconnect, open-heartbeat, persistent `503`, late truncation, late `401`, burst coalescing, and `429 Retry-After` pause cancel |
| Docker Compose PostgreSQL 17 | 2× fresh `make db-smoke` + `scripts/verify-ci-runs.mjs` + `make walkthrough` | `verify-ci-runs.mjs`: 2 agreeing runs, 32 snapshots replayed, `operatorAPI:2, attribution:2, recovery:2, fencing:2, liveTS:2` (`TestOperatorAPI` `0.98s`/`1.04s`, live TS SSE contract executed in both runs); `make walkthrough` passed 16/16 |
| Isolated guest PostgreSQL 17.12 | `make db-isolated` + `scripts/walkthrough.mjs` | `WW_GUEST_OK`: both fresh clusters passed (`TestOperatorAPI` `5.53s`/`1.93s`, `TestAttributionAndFinality` `6.79s`/`7.15s`, `TestCrashRecovery` `7.41s`/`7.43s`) and 2×16 parity |

Real Chromium rendering, multi-tab browser SSE behavior, and screen-reader speech output remain untested. WW-15 review fixes merged in `2bd7001`, passing [branch CI #52240832684](https://github.com/dehuixu2002/WriteWitness/actions/runs/52240832684) (`2m44s`) and [main CI #52241242173](https://github.com/dehuixu2002/WriteWitness/actions/runs/52241242173) (`2m45s`).

## WW-16 · Searchable offline evidence timeline

`web/timeline.html` builds via `npm --prefix web run build:timeline` (`web/vite.timeline.config.ts`) to a standalone `web/dist-timeline/timeline.html` (`271.16 kB`, `84.05 kB` gzip). Keeping it separate from both `web/dist/index.html` and `web/dist-operator/operator.html` ensures zero network calls, zero auth/API/SSE/storage code, zero new dependencies, and zero change to the 64-proposal snapshot cap or 32-row SSE page cap.

| Layer | Suite | Verified result |
|---|---|---|
| Pure model, semantics & bounds | `web/test/timeline.test.mjs` | Enforces `replay.go`/`events.sql` rules (UUIDv4, allowed kinds/reasons, stage order, atomic pairs, timestamps, field constraints), rejects unredacted keys without echoing values, enforces `8 MiB`/`20,000`-event import caps, counts sparse `5e9` gaps in `O(n log n)` intervals (`missingSeqTotal=4999999998`, 12 samples), validates joint `stream`/`op`/`seq` links, and separates `structureStatus`, `evidenceStatus`, and `checksumVerified=false` (`Structure only · checksum not verified`) |
| Embedded export cross-check | `web/test/timeline.test.mjs` | All 4 `exported_fixture` samples (`masked-internal`, `public`, `dropped`, `before`) pass `bin/ww replay` directly without untracked `artifacts/`; `before` shows `structure=valid` and `evidence=insufficient`. Both non-CLI samples (`recovery-escalated`, `partial-gap`) fail `bin/ww replay` and are explicitly labeled |
| Bundle isolation & `jsdom` UI | `web/test/timeline.test.mjs` | Zero external `src`/`href`, zero `/api/v1/`, `/events`, `Last-Event-ID`, cookies, CSRF, `localStorage`/`sessionStorage`, or `fetch(` in `src/timeline/`; rejects mismatched `#stream=...&op=...&seq=6` link, opens matching link, warns on `seq=999`, covers `Home`/`ArrowDown`/`End`, `partial-gap` recheck (`INVALID`), pause buffering clearing checksum on mutation, no-results + clear filters, and rejected unredacted import |
| 10,000-row synthetic replay (frontend only) | `web/test/timeline.test.mjs` | `parse=6.9ms`, `analyze=7.0ms`, `filter=1.0ms`, `recheck=9.1ms`, `domRows=15/10000`, `replayCapExceeded=true`, single-operation filter narrowed to `6 / 10000` (synthetic dataset generated strictly inside the test) |

Real Chromium scroll/layout profiling and screen-reader speech output remain untested.

## WW-17 · Verifier mutation suite

`internal/mutation` (`bin/ww mutate`, schema `ww.mutation-suite.v2`, manifest `ww.mutation-manifest.v1`) evaluates verifier candidates against 28 deterministic blinded `verify.Input` cases without exposing case IDs, mutation names, pair labels, or expected verdicts. Each candidate call receives a freshly decoded input via `verify.Decode`. The formal gate (`mutation.Run`) validates exact manifest membership, proves pre-mask world differences (`P1-visibility`, `P2-body`) and real mutate-then-restore (`M08`), rejects candidate errors/decode failures/invalid verdicts as `status: "invalid"` (exit `2`; regression `fail` exits `1`; no raw error strings leaked), and reserves `mutation.RunResearch` (`mode: "research"`, `ok: false`) for subset/custom checks. `bench/visibility/grader` stays untouched.

| Candidate | Role | Status | Valid / Attempted | Verdict match | Exact match | False confirm | False abstain | Blind equal |
|---|---|---|---:|---:|---:|---:|---:|---|
| `reference` (`verify.Evaluate`) | reference | `passed` | 28/28 | 28/28 | 28/28 | 0 | 0 | yes |
| `id-only` | baseline | `killed` | 28/28 | 6/28 | 0/28 | 20 | 2 | yes |
| `always-unknown` | baseline | `killed` | 28/28 | 13/28 | 0/28 | 0 | 15 | yes |
| `accept-any-change` | mutant | `killed` | 28/28 | 6/28 | 0/28 | 21 | 1 | yes |
| `ignore-coverage` | mutant | `killed` | 28/28 | 22/28 | 22/28 | 4 | 1 | yes |
| `drop-collateral` | mutant | `killed` | 28/28 | 27/28 | 27/28 | 1 | 0 | yes |
| `ignore-duplicates` | mutant | `killed` | 28/28 | 26/28 | 24/28 | 1 | 1 | yes |
| `skip-visibility` | mutant | `killed` | 28/28 | 23/28 | 22/28 | 4 | 1 | yes |
| `skip-restoration` | mutant | `killed` | 28/28 | 27/28 | 27/28 | 1 | 0 | yes |

All 11 malformed/incomplete/oracle-mismatch/unknown-role/nil-Run manifest probes, the all-erroring candidate probe (without leaking raw error text), and the invalid-verdict probe return `status: "invalid"` and `ok: false`; a surviving mutant returns `status: "fail"`. WW-16 (`8a97203`) and WW-17 (`622f4e1`) merged to `main`, passing [branch CI #52367083661](https://github.com/dehuixu2002/WriteWitness/actions/runs/52367083661) (`2m33s`) and [main CI #52367578746](https://github.com/dehuixu2002/WriteWitness/actions/runs/52367578746) (`3m19s`).

## WW-18 · Six-minute reproducible demo

`compose.demo.yaml`, `cmd/ww/demo.go` (`demo-serve`, `demo-health`, `_demo_fixture`), `scripts/demo-lab.sh` (`make demo-lab`, `make demo-lab-stop`, `make demo-lab-reset`), `scripts/demo-lab-smoke.mjs`, and [docs/demo.md](demo.md) package the end-to-end synthetic demo without altering `compose.yaml` or publishing host port `5432`.

| Check | Result | Notes |
|---|---|---|
| Port conflict & reset safety | pass | Occupied loopback port rejected cleanly; reset refused a dummy volume lacking `com.writewitness.demo=true` |
| Fresh launch #1 (`scripts/demo-lab-smoke.mjs`) | pass (`7.61s`) | `mode: fresh`, zero host `5432` bindings (`NetworkSettings.Ports`), `0600` enrollment tokens with zero leaks in HTTP/exports/logs, `Host: evil.example` → `400`, `connect-src 'none'` on `/timeline.html` & `/report.html`, dual `ww_reviewer` (`review_a` approve `200`, stale `review_b` reject `412`), live dispatch once (`CONFIRMED`/`exact_change`, `calls:1`, `effects:1`), `6/6` `bin/ww replay`, `ww mutate` `pass` (`28` cases) |
| Retained-volume restart | pass (`6.81s`) | Ordinary stop preserved volume; next `up` reported `mode: resumed` with identical operation IDs, streams, heads, `calls:1`, `effects:1`, and fresh working enrollment tokens. Caught and fixed an immediate post-recreate `ECONNRESET` by adding a host `127.0.0.1:$PORT/healthz` readiness probe in `scripts/demo-lab.sh` |
| Fresh launch #2 | pass (`8.31s`) | Distinct operation/stream UUIDs, `mode: fresh`, `live: PENDING`, `5/5` case replay, clean scoped reset |
| Clean separate-directory check | pass (`14s`) | Same macOS machine, clean temp dir from `git archive` + WW-18 files (zero `node_modules/`, `bin/`, `artifacts/`, `.local/`; reused cached `postgres:17` and host Go toolchain); `mode: fresh`, `5/5` `bin/ww replay`, clean reset |
| Real Chromium verification | blocked | `chrome_devtools` MCP returned `EPERM: operation not permitted` reading `DevToolsActivePort` (macOS Files & Folders permission). Not substituted with `jsdom` or Node `fetch` |

The 6-minute target is a walkthrough schedule and has not been timed end-to-end with a live human presenter yet. WW-18 initially merged in `ebeb03b` ([branch CI #52369362044](https://github.com/dehuixu2002/WriteWitness/actions/runs/52369362044), [main CI #52369938229](https://github.com/dehuixu2002/WriteWitness/actions/runs/52369938229)).

## WW-17 & WW-18 review fixes · Input digest pins, minimal env, Chromium E2E, and CI job

1. **Pinned `RawInput` SHA-256 digests (`f2b45bd`, `ww.mutation-manifest.v2`)**: Swapping `M03-background-only-exact`'s `RawInput` for `M01-exact` while keeping metadata intact previously returned `pass / true`; it now returns `invalid / false` with `input_digest_mismatch:M03-background-only-exact` while keeping intentional identical pairs (`M23==M24`, `M25==M26`, `M08==M01`, `M27==M01`, `M28==M04`) valid.
2. **Demo fixture minimal environment (`cmd/ww/demo.go`)**: `buildDemoFixtureCmd` now sets an explicit minimal `cmd.Env` (`WW_DEMO_CHILD=1`, `GORACE=atexit_sleep_ms=0`) matching `internal/lab/transport.go`; `TestDemoFixtureMinimalEnv` confirms synthetic sentinels are not inherited (boolean assertion only).
3. **Dual browser contexts vs shared-session `403`, `#run=` prefill, and `inspect-ports`**: `TestDemoSharedCookieCSRF403VsSeparateSessions412` verifies shared cookies trigger `403` CSRF protection while separate contexts produce `200`/`412`. `/operator.html#run=ww18-live-approval` prefills the demo run ID while keeping `ww13-demo` as the default. `scripts/demo-lab.sh inspect-ports` inspects port bindings using the exact launcher context without leaking secrets; `demo-lab-smoke.mjs` parses JSON structurally to handle Linux Docker's `"5432/tcp":null` image `EXPOSE` metadata alongside macOS Docker Desktop.
4. **Content-fingerprinted builds, partial init, and unknown call counts**: `scripts/demo-lab.sh` tracks separate SHA-256 `go.fingerprint` and `web.fingerprint` values (verified across clean build, no-change cache hit, web-only rebuild, and Go-only rebuild). `classifyDemoInitState` fails closed with scoped reset instructions when a volume is partially initialized, and `resolveLiveCounts` reports `unknown` (never `0`) when a claimed resumed volume lacks a matching manifest and labels cached counts `1 (cached)`.
5. **Automated standalone dual-context Chromium E2E & `demo-smoke` CI job**: `scripts/demo-chromium-e2e.mjs` drives two isolated `BrowserContext`s without accessing any personal Chrome profile or `DevToolsActivePort` and without saving screenshots, videos, or traces. Verified locally on `HeadlessChrome/160.0.8195.19` (`setup=11.19s`, `browser=2.28s`) and on Linux CI (`Chrome/158.0.8127.0`, `setup=17.52s`, `browser=16.46s`) in [branch CI #52375852811](https://github.com/dehuixu2002/WriteWitness/actions/runs/52375852811) alongside `local-lab` and the upgraded `demo-lab-smoke.mjs` (all 7 checks pass). This is an automated test, not a human usability session.

## WW-19 · PR regression report and 3-state quality gate

`internal/report` and `bin/ww verify-report` (`make verify-report`) produce `artifacts/verify-report/{report.json,junit.xml,summary.md}` from a single official `ww.mutation-suite.v2` (`ww.mutation-manifest.v2`) run.

- Exit codes verified directly on compiled binaries (`TestExecutableVerifyReportThreeExitStatesViaOverlay` using `go build -overlay`): `0` (`pass`), `1` (surviving `drop-collateral` mutant or regressed `reference`), `2` (`invalid` manifest, input drift, execution error, incompatible schema/manifest, unsafe sentinel/path, or write error).
- `report.json` (`ww.pr-report.v1`), `junit.xml` (`10` testcases: `1` invariant + `9` candidates), and `summary.md` agree on exact counts, denominators (`N/A` on zero valid predictions), role separation (`reference`, `2` weak baselines, `6` mutants), and `verdict_error` / `reason_only` / `invalid_execution` breakdowns.
- Stale green outputs are removed before atomic replacement. Secret markers, raw candidate error strings, and absolute private paths are rejected without echoing values.
- A read-only `verify-report` job in `.github/workflows/ci.yml` (`permissions: contents: read`, `persist-credentials: false`, no PR comments, no external AI) publishes only a validated `summary.md` or a static safe failure notice.

## Reproduction

- `go test -race -count=3 ./internal/operatorapi ./internal/mutation ./internal/verify && go vet -tags dbintegration ./...` passed.
- `make validate db-config` passed across all 9 Go packages (`-race`), 3 single-file web bundles, `web/test/*.test.mjs` (24 pass, 0 fail, 1 skipped), `db/storage.test.mjs` (9/9), `db/test-select-runner.sh`, and `scripts/walkthrough.test.mjs` (3/3).
- `bin/ww mutate` returned `status: "pass"`, `ok: true`, `totalCases: 28`, `blindPairsChecked: 2`, `blindPairsByteEqual: true`, `blindPairProofsOk: true`, and `restorationEqual: true`.

### WW-19 required inventory

Run `make build && WW_CLI_BIN="$PWD/bin/ww" python3 scripts/required-tests.py`. The gate checks package and top-level test names against Go JSON run/pass events. Missing, duplicate, renamed, failed and skipped tests invalidate the gate. Subtest failures and skips also block it.

The final inventory pins 39 tests across seven packages, including the replay lifetime, malformed ledger, microbenchmark and pilot controls. The subprocess helper is exercised by its parent rather than counted as a separate check. The disposable Compose and guest launchers also require one explicit TestPostgresProposal pass. A compiled Go test binary can return zero for a filter that selected no tests.

### WW-20 replay boundary

A write proposal, approval and execution need a trusted synthetic fixture payloadId identifying exact content, alongside byte length and revision. Historical v1 facts without this binding are NOT_EVALUABLE. A decision is final for a task/slot. Repeats cannot refresh expiry, conflicting decisions are refused and revocation is terminal. Replay issues no grant outside the simulator.

### WW-22 recovery recheck

The compiled negative controls exposed exit 0 for a false confirmation, bad enum and duplicate effect event. The controls now require 1, 2 and 1 respectively. Each trial has a 60 s total deadline, including recovery. The supervisor compares strict recovery output with the cut-specific expectation and exact ordered event stream. Timeouts are censored invalid trials. File model smoke passed 12/12 and full passed 120/120 (40 unresolved, 0 extra sends). Each cut uses 1 and 32 competing goroutines, with one simulated operation per trial.

Separately, `make db-smoke` exercised six PostgreSQL 17 operations on a fresh Compose volume. Each used one gateway worker, SIGKILL, fresh recovery CLI(s), grading and journal replay. The preclaim cut rolled back to APPROVED (status only). Postclaim and ambiguous send yielded UNKNOWN after three reads each. The latter delivered a pipe request without committing a change. Post-target and pre-verdict required one read each. Post-verdict needed none. All three committed changes were CONFIRMED. Four requests reached the fixture, three produced rows, no retry sent a second request. Verdict cuts bracket a real transaction before application acknowledgement, not a lost PostgreSQL wire ACK. See the run for the exact revision under test. File reports never attest a database run.

### WW-23 revised measurements

`make bench-perf` counts the same schedule as full execution. 270 primary cells plus 18 anchors at 75 s give 21,600 s before overhead. Only `bin/ww perf --mode full --confirm-long` starts it. Smoke runs 14 cells (7 offered per cell). A closed journal now produces invalid/2 and unavailable rates in `python3 scripts/perf-negative.py`.

Historical pre-readback measurements from WW-23 follow. `make bench-reduced` ran 20 in-process cells on Apple M5 darwin/arm64, Go 1.27.5, 256 bytes, 8 workers, 100 ms warmup, 1 s offered load, two opposite orders. Full verification at 50/s completed 50/50 twice (p95 8.31 and 8.57 ms). At 500/s it completed 200/500 and 196/500 with queue pressure, 132.39 and 132.29 completions/s including drain. These are descriptive local fsync results. The JSON includes per-cell CPU, process high-water RSS, lock and queue delays. No connection pool exists here. Pass means valid accounting, not capacity certification.

`make bench-pg` ran a separate Docker PostgreSQL 17.12 single-client pgbench insert control with synchronous commit and fsync enabled. It processed and verified 100/100 rows (256 bytes), 0 failed, 0.114 ms average, 0.822 ms initial connection. This measures a bare SQL insert in a disposable container, without gateway, WAL instrumentation or production traffic.

The full verification micro-harness now reads the stored fixture body under the target lock. Warmup state is cleared before measurement. The compiled overlay in `python3 scripts/perf-negative.py` changes only measured writes and requires all three verification smoke cells to reject the mismatch. Counts from earlier revisions do not establish that this readback ran. Export also rejects a passing report with inconsistent request accounting.

### WW-24 ledger format

Only a new path can initialize a v2 ledger. The decoder accepts canonical writer JSON (whitespace may differ), checks price, usage, reservation and settlement arithmetic, then reconciles totals. Preserve rejected v1, incomplete or inconsistent files for offline reconciliation. The sidecar marks initialization. Loss of both files or restoration of a consistent old pair cannot be detected locally. Open only in a trusted private directory. A lower limit or disablement persists under the file lock. An older worker cannot raise it. Use a single coordinated price configuration per ledger and stop workers before price changes. Outstanding settlements use their original snapshot. An unavailable snapshot reports frozen with unknown amounts (-1).

### WW-28 clean installation

On macOS arm64, a staged source export of the WW-27 application used empty Go module and build caches, no existing node_modules, an empty project database and an environment allowlist. Host tools and the cached postgres:17 image were reused. `sh scripts/clean-install.sh` exercised Go, race, npm builds, PGlite, scripted acceptance and refusal, 120 file trials, live TypeScript and PostgreSQL. Concurrent demo starts exhausted space on the local Docker disk. After scoped cleanup, rerunning the last command `node scripts/demo-lab-smoke.mjs` alone passed both fresh starts, replay, rollback quarantine and cleanup. Serialize local Docker runs on constrained engines. A clean source install does not establish public redistribution rights.
