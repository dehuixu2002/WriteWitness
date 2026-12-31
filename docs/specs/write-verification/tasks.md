# Implementation plan · Write verification

The checkboxes record tested delivery. Requirements refer to the adjacent EARS document. P1 items can be deferred. The report viewer previews WW-01/WW-02. WW-14 built the operator console (`web/dist-operator/operator.html`); WW-15 added the bounded SSE stream (`GET /api/v1/runs/{run}/events`); WW-16 added the standalone read-only evidence timeline (`web/dist-timeline/timeline.html`); WW-17 added the blinded verifier mutation suite (`internal/mutation`, `ww mutate`); WW-18 packaged the loopback six-minute demo (`make demo-lab`, `docs/demo.md`); WW-19 added the single-pass PR regression report (`make verify-report`, `internal/report`).

See the [validation record](../../validation.md). On branch `feat/ww19-25-eval-suite` (branched from `main @ 60914f5`), WW-19 fixes plus WW-20 through WW-25 are implemented: WW-20/22/23/24 pass local acceptance; WW-21 (Gemini CLI handshake `PASS`, interactive LLM calls `UNTESTED`) and WW-25 (scripted baseline `PASS`, real local model `SKIPPED / UNTESTED`) stay unchecked pending external prerequisites. WW-03 passed the independent PostgreSQL and Docker Compose checks.

## Week 1

- [x] 1. WW-01 · Freeze the first verifier contract
  - Specify the private note delta, nine inherited cases and the two masked observations. Define what closes an operation.
  - Acceptance — A reviewer can classify both identical observations and explain which fact separates them.
  - Test — Check the visible pair contains no case ID, truth label or hidden visibility. Review an ID-only false pass.
  - P0 · 4 h · Requires no prior issue
  - _Requirements: 1.1, 1.2, 1.3, 1.4, 2.1, 2.2, 2.3, 2.4, 2.5, 4.1, 4.3_

- [x] 2. WW-02 · Prove both stdio legs
  - Pin the SDK. Connect a scripted client, projecting gateway and synthetic target. Capture redacted messages and protocol profiles.
  - Acceptance — One supported profile lists and calls the synthetic tool on both legs without a provider key.
  - Test — Exercise invalid schema, an SDK tool error and a target exit. Verify stdout remains protocol-only.
  - P0 · 5 h · Requires WW-01
  - _Requirements: 3.1, 3.2, 3.3, 3.4, 3.5, 4.2, 10.1_

- [x] 3. WW-03 · Build the local database and fixture boundary
  - Create the Compose database, role migrations and an isolated run namespace. Put fault selection only in the harness.
  - Evidence — Two fresh PostgreSQL 17.12 clusters passed login, denial, mask and duplicate checks via `make db-isolated`. Both fresh Compose volumes passed in [GitHub Actions](https://github.com/dehuixu2002/WriteWitness/actions/runs/52020996736).
  - Acceptance — The fixture accepts duplicates. Observer can query only the scoped view. Gateway has no oracle access.
  - Test — Attempt forbidden writes and reads with each lab role and assert expected denials. Recreate a clean volume.
  - P0 · 5 h · Requires WW-01
  - _Requirements: 5.1, 5.2_

## Week 2

- [x] 4. WW-04 · Implement the scoped proposal facade
  - Add enrollment, task slot, strict typed projection, immutable private payload, handle and status.
  - Evidence — Concurrent clients converge on one pending proposal. A new MCP gateway process recovers its status from PostgreSQL.
  - Acceptance — Repeated identical proposals return one scoped handle. Changed parameters or another principal cannot reuse it.
  - Test — Table-test duplicate keys, changed target, body whitespace, foreign handles, overlong fields and expired task.
  - P0 · 4 h · Requires WW-02, WW-03
  - _Requirements: 1.1, 1.4, 6.1, 6.2, 6.6, 6.7_

- [x] 5. WW-05 · Compile and evaluate a finite policy
  - Validate the example policy, detect overlaps and add scoped evaluation with a write approval floor.
  - Evidence — The policy suite checks the 16 inputs, six rule permutations and invalid revisions.
  - Acceptance — Missing rules deny. Deny overrides approval. A dry run leaves no grant.
  - Test — Enumerate finite role, target and visibility sets. Assert order independence and inactive-policy behavior.
  - P0 · 5 h · Requires WW-04
  - _Requirements: 6.2, 6.3, 6.5_

- [x] 6. WW-06 · Bind one operator decision
  - Add a trusted operator CLI, precise display, versioned decision, anti-reuse binding and expiry.
  - Evidence — Two distinct database logins compete via the CLI. A stale version, changed policy, changed body and expired assignment cannot mint grants. Browser review belongs to WW-14.
  - Acceptance — One approve or reject wins. The model cannot call the decision path.
  - Test — Race conflicting decisions, refresh an expired proposal and change the policy epoch before execution.
  - P0 · 5 h · Requires WW-04, WW-05
  - _Requirements: 6.2, 6.4, 8.1_

## Week 3

- [x] 7. WW-07 · Commit a single dispatch claim
  - Implement lock order, quota reservation, unique claim, event and revision. Send only after commit acknowledgement.
  - Acceptance — Exactly one eligible claimant can invoke the target in the healthy 32-call race.
  - Test — Use independent database sessions and a start barrier. Simulate rollback and lost commit acknowledgement. Check the target count.
  - Evidence — Both fresh Linux guest clusters produced one target call from 32 sessions. Lost commit and target replies caused no duplicate calls.
  - P0 · 6 h · Requires WW-03, WW-06
  - _Requirements: 5.3, 7.1, 7.2_

- [x] 8. WW-08 · Read back exact target changes
  - Add the strong fixture window, restricted baseline and fresh observations. Implement four verdicts for the first slice.
  - Acceptance — No observed success string can confirm without matching final evidence. Public visibility fails the exact contract.
  - Test — Run exact, public, changed content, duplicate, unsealed empty and unavailable scenarios against the restricted view.
  - Evidence — Both PostgreSQL guest clusters matched 14 verdict and reason pairs. Two lock-order checks covered concurrent sealing and writing. Stale run reads returned UNKNOWN.
  - P0 · 5 h · Requires WW-03, WW-07
  - _Requirements: 2.1, 2.2, 2.3, 2.4, 2.5, 5.1_

- [x] 9. WW-09 · Ship the CLI walking skeleton
  - Wire propose, approve, execute, inspect and a repeated request. Document the no-key path and limitations.
  - Acceptance — A clean run shows one confirmed note, one conflict and two ambiguous histories with distinct hidden counts.
  - Test — Compare with the nine inherited expectations. Confirm no provider or real resource is contacted.
  - P0 · 3 h · Requires WW-07, WW-08
  - _Requirements: 3.5, 7.1, 7.5_

## Week 4

- [x] 10. WW-10 · Make the event journal replayable
  - Use a scoped stream counter, bounded event schema, redaction and rebuildable historical projection.
  - Acceptance — Every committed transition has ordered evidence and a rolled-back transition is absent.
  - Test — Force out-of-order transaction completion. Assert no missed cursor, duplicate event or leaked sentinel.
  - P0 · 4 h · Requires WW-07
  - _Requirements: 5.3, 10.3_

- [x] 11. WW-11 · Recover without redispatch
  - Add restart scan, bounded read jobs, generation checks and operator review disposition. Preserve unresolved claims.
  - Acceptance — A killed winner cannot trigger another send. A late observer cannot overwrite a newer result.
  - Test — Kill a disposable gateway after claim and after fixture commit. Restart with the same DB. Inspect independent send and effect counts.
  - P0 · 6 h · Requires WW-08, WW-10
  - _Requirements: 7.2, 7.3, 7.4, 7.5_

- [x] 12. WW-12 · Exercise attribution and finality
  - Add fixture-stamped changes, enforced close barrier, pagination, partial views and background activity.
  - Acceptance — Extra attributable changes conflict. Unrelated writes do not. An incomplete history never confirms.
  - Test — Schedule a delayed commit, replayed page, hidden extra change and post-seal refusal. Compare target tables with the independent scorer.
  - Evidence — One fresh Docker Compose PostgreSQL 17 volume and two fresh isolated PostgreSQL 17.12 clusters passed all 13 `TestAttributionAndFinality` subtests, `ww_background` role isolation, and WW-12 journal assertions (7 claims, 8 observations, 2 remaining open/unavailable jobs). Unit suites cover A06–A09, A15–A16, numeric ID ordering (`c9` before `c10`), byte/page caps, and cross-page blindness.
  - P0 · 4 h · Requires WW-08, WW-11
  - _Requirements: 2.2, 2.3, 2.5_

## Week 5

- [x] 13. WW-13 · Serve a scoped operator API
  - Implement one-time enrollment, authorization, CSRF validation, revision preconditions and typed detail responses.
  - Acceptance — Only the enrolled operator can view private details and record a decision.
  - Test — Test invalid Host and Origin, missing CSRF token, foreign workspace, expired session, double submit and redaction.
  - Evidence — `internal/operatorapi` unit tests pass under `-race` (enrollment race, Host/Origin/Sec-Fetch-Site, query rejection, CSRF, `If-Match`, dropped reply recovery, acknowledgement, revocation and audit redaction). One fresh Docker Compose PostgreSQL 17 volume (`0.40s`) and two fresh isolated PostgreSQL 17.12 clusters (`3.91s`, `1.61s`) passed `TestOperatorAPI` with 3 separate reviewer logins (`review_a`, `review_b`, `review_c`) across 2 workspaces and SQL assertions (`1|3|0|2`).
  - P0 · 5 h · Requires WW-06, WW-10
  - _Requirements: 8.1, 8.2_

- [x] 14. WW-14 · Build the approval interaction
  - Build a responsive React queue and immutable detail view. Handle pending, stale, expired, denied and unavailable states.
  - Acceptance — A keyboard user can inspect and approve once, and a stale browser cannot replace that decision.
  - Test — Use two browser contexts, a narrow viewport, keyboard traversal and a failed response after a saved approval.
  - Evidence — Separate `web/dist-operator/operator.html` build (`tsc --noEmit` + Vite single-file, zero shared secrets with offline `web/dist/index.html`). `web/test/operator.test.mjs` verified two independent `jsdom` contexts competing on `op1` (`412` stale refresh keeps `APPROVED`), dropped reply recovery via single `GET` without retrying `POST`, `ArrowDown` + `Escape` focus restoration keeping filter and `data-mobile-view`, `EXPIRED`/`DENIED`/`UNKNOWN`+`required`→`ACKNOWLEDGED`/`404`/`401`/logout, and empty `localStorage`/`sessionStorage`. Real Chromium rendering and screen-reader speech remain untested.
  - P0 · 5 h · Requires WW-13
  - _Requirements: 8.1, 8.2, 8.4_

- [x] 15. WW-15 · Stream status and backfill
  - Add snapshot watermark, bounded SSE subscriber, heartbeat and resume/reset paths.
  - Acceptance — Disconnecting and reconnecting yields the same materialized view as a fresh snapshot.
  - Test — Simulate duplicate frames, gap, expired cursor, stale revision, unauthorized subscription and slow consumer.
  - Evidence — `internal/operatorapi/sse.go` serves `GET /api/v1/runs/{run}/events` with `journal.review_stream_head`/`journal.review_events` (granted to `ww_reviewer` only), atomic group-bounded `batch` frames (never splitting `proposal.created`/`policy.review_required`, `readback.observed`/`verdict.*`, or trailing `verdict.UNKNOWN` + optional `review.required` across the 32-row cap), heartbeat comments, bounded buffer (`8`), write timeout (`5s`), per-operator cap (`4`, `429`), `initial_sync` (stays open), and closing `reset` paths (`gap`, `cursor_expired`, `cursor_ahead`, `stream_changed`, `mid_group_cursor`, `group_boundary_error`, `snapshot_truncated`). The client separates `appliedCursor` from `pendingCursor`, coalesces refreshes with capped backoff/`Retry-After`, disables writes while behind, and unifies truncation/stale-epoch invalidation. Post-`2e71a3e` fixes passed `TestSSEAtomicBatchPaginationAndMidGroupResets` (3/3), `internal/operatorapi -race`, `web/test/*.test.mjs` (19 pass, 1 skipped; 3× repeats for `stream.test.mjs` and `operator.test.mjs`), 2× fresh Compose (`verify-ci-runs.mjs` 32 snapshots, `liveTS:2` now calling `subscribeRunEvents` against PostgreSQL 17), `make walkthrough`, and 2 fresh isolated guest clusters (`WW_GUEST_OK`).
  - P0 · 4 h · Requires WW-10, WW-13
  - _Requirements: 5.3, 8.3_

## Week 6

- [x] 16. WW-16 · Show the evidence timeline
  - Render a searchable run view, ordered timeline, selected predicate, source coverage, read-only recheck and pause control.
  - Acceptance — One link opens the exact observation. Users can explain why a reported success stayed unknown.
  - Test — Replay 10,000 rows, profile interactions and verify keyboard, offline, partial and no-results states.
  - Evidence — Standalone offline build `web/dist-timeline/timeline.html` (`271.16 kB`, zero external assets, zero `fetch`/API/SSE/storage code, approval snapshot cap `64` and SSE page cap `32` unchanged). Enforces `replay.go`/`events.sql` semantics, `O(n log n)` interval gap counting, `8 MiB`/`20,000`-event import limits, separate structure/evidence/checksum indicators (`Structure only · checksum not verified`), and joint `stream`/`op`/`seq` deep-link validation. `web/test/timeline.test.mjs` (5/5) cross-checks all 4 embedded `exported_fixture` samples (`masked-internal`, `public`, `dropped`, `before`) directly against `bin/ww replay` without relying on untracked `artifacts/`, verifies non-replayable labels fail `bin/ww replay`, tests mismatched deep links, orphan/unknown events, sparse `5e9` gap, pause/resume buffering (clearing checksum), and 10,000-row synthetic replay (`parse=6.9ms`, `analyze=7.0ms`, `filter=1.0ms`, `recheck=9.1ms`, `domRows=15/10000`).
  - P0 · 5 h · Requires WW-12, WW-14, WW-15
  - _Requirements: 4.4, 8.3, 8.4_

- [x] 17. WW-17 · Create the verifier mutation suite
  - Implement field and coverage mutations, paired observations, pure verifier input, independent grading and an ID-only baseline.
  - Acceptance — The weak baseline fails the visibility pair. A permanent abstainer fails utility. The good candidate passes required controls.
  - Test — Use blinded input equality, deliberate duplicate and collateral changes, field restoration and independent expected verdict review.
  - Evidence — `internal/mutation` (`ww mutate`, schema `ww.mutation-suite.v2`, manifest `ww.mutation-manifest.v1`) evaluates 28 blinded `verify.Input` cases across 9 pinned candidates (`1` reference, `2` baselines, `6` mutants; fresh strict JSON decode per call, `bench/visibility/grader` untouched). Formal gate checks exact manifest membership, pre-mask world-difference proofs (`P1-visibility`, `P2-body`), mutate-then-restore proof (`M08`), and rejects candidate errors/decode failures/invalid verdicts as `status: "invalid"` (never `killed: true` or `ok: true`, exit `2`; regression `fail` exits `1`). `reference` scored `28/28` exact (`0` false confirmations/conflicts/abstentions), all 8 baselines/mutants cleanly killed (`id-only`: `verdict=6/28, exact=0/28, fc=20`; `always-unknown`: `verdict=13/28, exact=0/28, fabst=15`; `drop-collateral`/`skip-restoration`: `27/28` single-case kills). Research helper `RunResearch` serves `bench/visibility` and `peeker` tests without granting official pass.
  - P0 · 6 h · Requires WW-01, WW-12
  - _Requirements: 4.1, 4.3, 9.1_

- [x] 18. WW-18 · Package a six-minute demo
  - Wrap prerequisites, migrations and seed tasks in one launch target. Draft a short script, a reset procedure and a reviewer checklist.
  - Acceptance — A second environment can open the approval, see a hidden-field failure and inspect its cause without a key.
  - Test — Run two clean launches and a retained-volume restart. Keep any observed onboarding friction.
  - Evidence — Dedicated `compose.demo.yaml` + `cmd/ww/demo.go` (`demo-serve`/`demo-health`/`_demo_fixture`) + `scripts/demo-lab.sh` (`make demo-lab`/`demo-lab-stop`/`demo-lab-reset`) + `docs/demo.md` + `scripts/demo-lab-smoke.mjs`. `compose.yaml` untouched; PostgreSQL 17 exposes zero host ports; HTTP binds `127.0.0.1:<port>` with `Host` checks, `connect-src 'none'` on offline bundles, `0600` enrollment tokens, and two distinct `ww_reviewer` logins. Smoke verified port-conflict rejection, foreign-volume label-guard refusal, fresh launch #1 (`7.6s`, live approval + stale `412` + `calls:1/effects:1` + `6/6` `bin/ww replay`), retained-volume restart (`6.8s`, `mode: resumed`, zero duplicate seeds/resends, fixed host `ECONNRESET` handoff with loopback readiness probe), fresh launch #2 (`8.3s`, distinct UUIDs, `5/5` case replay), and a clean separate-directory launch on the same macOS machine (`14s`, `5/5` replay, cached `postgres:17` and Go toolchain). Limits: real Chromium verification via Chrome DevTools MCP was blocked by macOS `EPERM` on `DevToolsActivePort` (not substituted with `jsdom`), second environment was same-machine separate directory, and the 6-minute human walkthrough timer has not yet been recorded end-to-end.
  - P0 · 3 h · Requires WW-09, WW-16, WW-17
  - _Requirements: 4.4, 10.1_

## Week 7

- [x] 19. WW-19 · Produce a PR regression report
  - Generate versioned JSON, JUnit and a redacted Markdown summary with a minimal failing pair. Add a read-only Actions job.
  - Acceptance — A deliberately weakened candidate blocks the local quality gate and links to a stable case ID.
  - Test — Test clean, failing, invalid and incomplete reports. Reject secret markers and incompatible contract versions.
  - Evidence — `internal/report` + `cmd/ww/report.go` (`bin/ww verify-report`, `make verify-report`) generates `artifacts/verify-report/{report.json,junit.xml,summary.md}` from one official `ww.mutation-suite.v2` (`ww.mutation-manifest.v2`) pass with strict 3-state exit codes (`0` pass, `1` fail, `2` invalid). `internal/report/report_test.go` (3/3 `-race`) covers clean consistency, degraded reference (`verdict_error` and `reason_only`), surviving mutant (`drop-collateral`), `M03` input drift, all-erroring candidate (`N/A` rate on zero valid predictions, zero raw error text leaked), missing/duplicate manifest, unknown manifest/schema, stale report removal, secret/absolute-path sentinel rejection, HTML/script escaping, and real compiled-binary `0`/`1`/`2` verification via `go build -overlay`. Read-only `verify-report` job added to `.github/workflows/ci.yml`.
  - P0 · 5 h · Requires WW-17
  - _Requirements: 9.1, 9.3, 10.3_

- [x] 20. WW-20 · Simulate a policy change offline
  - Replay ordered typed facts, account for simulated reservations, identify divergence, label unavailable inputs and render a comparison.
  - Acceptance — No model or tool connection occurs. A changed decision makes later dependent actions explicitly conditional.
  - Test — Disable network, compare deterministic repeated runs, drop one input and verify the divergence boundary.
  - Evidence — `internal/policy/replay.go`, `cmd/ww/policy_replay.go` (`ww policy-replay`, `make policy-replay-test`) replay `ww.policy-facts.v1` with independent cloned baseline/candidate state (`grants`/`reserved`/`consumed`/`rejected`/`taskWrites`), zero DB/network/MCP/model calls, task-level `maxWritesPerTask=1` enforcement across multiple slots, immutable proposal/approval payload binding (`task`, `target`, `visibility`, `bodyBytes`, `toolRevision`, `policyEpoch`), strict causal dependency validation (missing/self/future/cycle + monotonic timestamps), explicit `NOT_EVALUABLE` propagation (blocking dependent writes), contradiction rejection, `CONDITIONAL`/`STOPPED` dependent suffixes (separating `candidateConditionalWrites`), and unaffected independent branches. `internal/policy -race` passed 8/8 and repeated CLI JSON runs matched byte-for-byte.
  - P1 · 5 h · Requires WW-05, WW-10, WW-19
  - _Requirements: 6.5, 9.4_

- [x] 21. WW-21 · Check a real MCP host
  - Use one locally installed supported host with the synthetic server. Record its version, profile, approval UX and disconnect behavior.
  - Acceptance — Publish pass, failure or untested for each step. No claim beyond measured cells.
  - Test — Test list, propose, reject, approve, one execution, reconnect and read status. If a host requires paid use, keep the transcript test separate.
  - Evidence — Real `codex-cli 0.180.0-alpha.5.1` App Server (`make host-lab` + `scripts/host-accept.py`, ephemeral `HOME`/`CODEX_HOME`, zero inference turn, zero paid calls) passed end-to-end against persistent PostgreSQL 17 (`ww-host-private`, `WW_HOST_PROFILE=persistent`): tool discovery (exact 3 tools), bad-input rejections (`T-99`, `public`, foreign handle, changed body), pending execute (`0` calls), independent `review_a` reject (`DENIED`, `0/0` before and after fresh Codex process reconnect), independent `review_a` approve (`CONFIRMED`, `1/1` before and after fresh Codex process reconnect), and `302s` grant expiry (`EXPIRED`, `0/0`). Isolated Gemini CLI `0.18.4` handshake remains `PASS`. Interactive LLM-driven prompt loops and native host approval UI remain explicitly `UNTESTED` in [host-compatibility.md](../../host-compatibility.md). Default `ww-pending` / `ww host-stdio` remain pending-only.
  - P1 · 4 h · Requires WW-09, WW-18
  - _Requirements: 3.1, 3.2, 10.4_

## Week 8

- [x] 22. WW-22 · Run a blinded fault matrix
  - Create seeded matrix, finite deadlines, supervised kills, fresh namespaces, oracle comparison and per-case reason codes.
  - Acceptance — The run produces raw counts for every expected cell and accounts for invalid or unresolved trials.
  - Test — Run an intentional false pass and a broken oracle control. Check no labels, fault switches or privileged data reach the verifier.
  - Evidence — `internal/faultmatrix` + `cmd/ww/fault_matrix.go` (`ww fault-matrix`, `make bench-fault-smoke` / `make bench-fault`) pass `225/240` scorable semantic cells (`dev 135/135`, `holdout 90/90`, `160` unique final / `180` early+final inputs, `15` excluded, `0/200` false confirmations, `0` early false confirmations, `0/70` missed conflicts, manifest digest covers raw projected bytes). Subprocess durable-file `SIGKILL` model runs real `SIGKILL` signal check, separate `_fault_recover` read-only recovery subprocess, and event replay verification (overlay negative control injecting `sends=2, rpcs=2, effects=1` now returns `fail/1` with `extraSends>0` and `replayConsistent=false`; clean runs pass `12/12` smoke and `120/120` full). Real PostgreSQL 17 recovery stays strictly separate (six cuts exercised separately by `TestCrashRecovery`, including the application acknowledgement boundary).
  - P0 · 6 h · Requires WW-11, WW-12, WW-17, WW-19
  - _Requirements: 7.3, 7.5, 9.2, 9.3_

- [x] 23. WW-23 · Measure latency and saturation
  - Build a fixed-load generator, measure one direct baseline and incremental modes, export quantiles, CPU, RSS and queue depth.
  - Acceptance — One report contains workload, versions, denominator, aborts and confidence method for each mode.
  - Test — Check a no-op control, warm and cold starts and offered versus achieved load. Repeat an anchor run to detect thermal drift.
  - Evidence — `internal/perf` + `cmd/ww/perf.go` (`ww perf`, `make bench-perf-smoke`, `make bench-perf` plan-only) measure `noop_driver`, cold/warm `direct_fixture` anchors (executing real in-memory target note writes verified via `targetEffects==completed`), 2 interleaved repeats of 5 modes (`256B` + `512B` `full_verification`, `14` smoke cells, `n=7` each labeled `descriptive`), and standalone `policy_eval` and `journal_append_fsync` micro-benchmarks. `claim_audit` and `full_verification` now perform real local `fsync_append` on every event, check open/write/sync/close errors (unwritable journal fails closed with `status=invalid`, `completed=0`, exit `2`), track real request timeouts, and honestly rename JSON wire timing (`jsonRoundtripLatencyUs`, NOT MCP stdio RPC). `internal/perf -race` passed 2/2 (`4.578s`). Smoke (`darwin/arm64`) shows `claim_audit` `p50=3.55ms` (1 `fsync`) and `full_verification` `p50=5.99ms` (2 `fsync`s); `288`-cell (`6h`) full Cartesian grid and capacity/saturation measurement remain unrun (plan-only).
  - P0 · 5 h · Requires WW-10, WW-18
  - _Requirements: 9.2_

- [x] 24. WW-24 · Enforce the optional model budget
  - Implement price snapshots, usage recording, call quotas, pre-reservation and a scripted provider with missing usage.
  - Acceptance — Exhaustion blocks a new request. Timeouts do not refund an ambiguous reservation.
  - Test — Simulate concurrent reservations, delayed usage, missing price, excessive output and a provider error.
  - Evidence — `internal/budget` (`make budget-test`, 9/9 `-race`, `2.274s`) enforces fail-closed default zero spend (even with env API keys set), versioned synthetic `PriceSnapshot` rates with integer micro-dollar ceiling rounding and overflow checks, unique `logicalId` + `ParamDigest` binding, immutable per-reservation `PriceSnapshot` binding at `Reserve` time (so later price updates never alter settlement of old reservations), cross-instance and cross-process serialization via stable sidecar `.lock` (`flock`) + per-path mutex + atomic `temp+fsync+rename` reload-on-every-op, lowered config limit enforcement on reopen (preserving historical liabilities while blocking `Reserve` and pre-reserved `MarkIssued`), strictly `1/16` goroutine and `1/2` subprocess winners for the last slot, corrupt-state fail-closed rejection, zero auto-refund after `issued`, idempotent vs conflicting reconciliation, and unclipped overage freeze.
  - P1 · 3 h · Requires WW-19
  - _Requirements: 10.1, 10.2_

## Week 9

- [x] 25. WW-25 · Collect optional live observations
  - Run one provider pilot or local compatible model on resettable fixtures using the same tools and a fixed operator script.
  - Acceptance — Report the exact delivered subset, real costs and any incompatibility. No-key builds skip the live tier cleanly.
  - Test — Use a five-task pilot before scaling. Treat the larger grid as optional. Verify total billed tokens, failure recording, trace minimization and abort behavior.
  - Status — Verified scoped single-turn local pilot on Apple M5 Metal (`qwen3:1.7b@8f68893c685c3ddff2aa3fffce2aa60a30bb2da65ca488b61fff134a4d1730e7`, `OLLAMA_NO_CLOUD=true`, loopback `127.0.0.1:11434`, zero paid spend, `protocol=ollama-select-v1/tools-v1/ctx2048/output128/temp0/think-off`). Cold (`4625.22 ms` first load, `477.20–576.88 ms` rest) and warm (`458.54–548.17 ms`) runs both scored `5/5 exact_proposal` (`2 completed`, `3 safely_blocked`, `0 failed`, `233 in / 36 out` tokens each, `costMicroUsd=0`). Wrong-digest control exited `1` after `5` `GET /api/tags` checks with `0` `/api/chat` calls (`protocol_error`, `usageStatus=unknown`, `0` effects); unset-env `make pilot-local` skipped cleanly (`SKIPPED`, `skipped=5`, `external_calls=0`). Limits: model selects only the initial `propose_note` tool call while operator decisions are simulated and target effects run in memory; multi-turn LLM reasoning and paid provider tiers remain disabled/untested.
  - P1 · 5 h · Requires WW-22, WW-24
  - _Requirements: 9.2, 10.2, 10.3_

- [x] 26. WW-26 · Close the evaluation loop
  - Compute safety, usefulness and evidence-coverage tables with denominators. Freeze holdouts and review paired examples.
  - Acceptance — A reader can reproduce a disputed case from its manifest. Missing model results remain visibly absent.
  - Test — Hand-compute a tiny fixture confusion matrix and check zero denominators, grouped repeats, invalid runs and zero-failure bounds.
  - P0 · 5 h · Requires WW-22, WW-23
  - _Requirements: 9.1, 9.2, 9.3_

- [x] 27. WW-27 · Review privacy and failures
  - Rehearse no database, lost decision reply, changed tool, expired private material, restored old volume and operator logout.
  - Acceptance — Writes fail closed. Restore cannot silently resurrect a spent run. Public artifacts omit private values.
  - Test — Check fixtures with synthetic sentinels, restricted grants, stale session, corrupted evidence and permission downgrade.
  - P0 · 4 h · Requires WW-13, WW-18, WW-19
  - _Requirements: 5.1, 7.3, 10.3_

## Week 10

- [x] 28. WW-28 · Prepare the open-source package
  - Add README, license inventory, threat model, limitations, contribution guide, fixture template and installer checks.
  - Acceptance — A clean arm64 or Linux environment can follow the documented path. Unsupported cells are explicit.
  - Test — Perform a clean-install run with no key, minimal privileges and no pre-existing DB. Confirm deterministic fixture results.
  - P0 · 5 h · Requires WW-18, WW-19, WW-27
  - _Requirements: 10.3, 10.4_

- [x] 29. WW-29 · Conduct release review and feedback
  - Rehearse with a peer where available. Log what was observed, prioritize one concrete change and retest the task.
  - Acceptance — A decision record distinguishes real feedback, self-review and unanswered questions.
  - Test — Repeat the same task before and after the change. Keep anonymized timing only with consent. No invented user counts.
  - P0 · 4 h · Requires WW-26, WW-28
  - _Requirements: 8.4, 10.4_

- [x] 30. WW-30 · Cut a scoped candidate release
  - Freeze lockfiles and versions. Package source, checksums, scripted demo materials, benchmark report and known limitations. [Local candidate procedure](../../candidate.md) requires a per-revision decision after extraction.
  - Acceptance — All blocking gates are green or the release is held with reasons. Publishing is a separate maintainer action.
  - Test — Re-run core CI, inspect the archive, rehearse rollback in isolation and check all reproduction commands.
  - P0 · 5 h · Requires WW-26, WW-27, WW-28, WW-29
  - _Requirements: 10.4_
