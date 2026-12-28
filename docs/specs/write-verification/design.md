# Design · Write verification

## Milestones and decisions

The first slice is a synthetic verification experiment with two real SDK links. A pure Go function evaluates a projected target view. The harness selects fault conditions and counts fixture invocations separately. No part of a model output may choose a fault, identity or grant. Between runs all temporary business state is discarded. WW-03 and WW-07 introduce independent storage and durable authority.

```mermaid
flowchart TD
    H["Scripted runner"] -->|MCP stdio| G["Gateway"]
    G -->|MCP stdio| T["Ticket fixture"]
    T --> V["Restricted observation"]
    G --> E["Pure evaluator"]
    V --> E
    E -->|Verdict| G
    T --> C["Test-only journal"]
    C -->|After prediction| H
    H --> R["Sanitized report"]
    R --> U["Local React reader"]
```

## Components and interfaces

| Component | Responsibility | Authority it lacks |
|---|---|---|
| `cmd/ww` | CLI input, output, exit status and child startup | No arbitrary command or remote URL |
| `internal/verify` | Typed observation contract, bounded decoder, pure verdicts | No I/O inside the decision function or access to grading labels |
| `internal/lab` | Spawn pinned subprocesses, check tools and run synthetic faults | No authority to issue real tickets |
| `bench` | Synthetic evidence, reference labels and parity tables | No live credentials |
| `web` | Show recorded outcomes and their evidence boundaries | No approval or replay endpoint |
| `db` | PostgreSQL journal, target and role tests | No external service credentials |

`ww check` accepts exactly one `ww.verifier-input.v1` envelope on stdin. Use exit 0 for a valid determination, including UNKNOWN or CONFLICT, and exit 2 for invalid input. A later CI comparison command will return 1 for a regression. The normalized input carries the signed-off expectation, a baseline version and a projection. In the transport experiment the gateway supplies the expectation independently. The observation never supplies the grant.

The first profile exposes one `execute_note` tool with `operation` only. The gateway sends the synthetic approved fields to `add_note`. The model cannot submit server configuration or alternate arguments. The harness exercises negative calls before dispatch. Each session discovers exactly one expected tool. Request IDs are local to each leg. The logical handle survives multiple transport attempts within a run.

The fixture records an invocation before responding, and a projected view separately. An exit before a reply is a transport failure. A tool-level error, missing projection and valid empty final projection are different facts. The laboratory relies on a trusted fixture producing a truthful synthetic seal. Separate anonymous pipes carry the observation and grader facts. A shared OS identity limits isolation. These observations have authority only inside the experiment.

## Correctness properties

| Property | Conditions | Validates requirements |
|---|---|---|
| P1 Blindness | Equal normalized inputs imply equal decisions, even with different hidden facts. | 1.2, 1.3, 2.2 |
| P2 Sound confirmation | A positive outcome requires a complete scope, closed set and exactly one matching note. | 1.1, 2.1, 2.2 |
| P3 Positive contradiction | A trusted, attributable immutable violation beats an incomplete but otherwise usable view. | 2.3 |
| P4 Final absence | An empty open window stays unknown. Only the enforced final empty set proves absence. | 2.4 |
| P5 Stable identity | Repeated change ID with equal fields is one fact. Divergent copies cannot certify. | 2.5 |
| P6 Transport uncertainty | A dropped acknowledgement never justifies redispatch. The read can independently confirm. | 3.4, 7.2, 7.3 |
| P7 Single winner | Matching concurrent requests share one outcome. Current guarantee is process-local. | 4.2, 7.1 |
| P8 Least authority | Foreign intent, stale scope or competing decisions cannot consume a fresh user grant. | 6.1–6.4, 8.2 |
| P9 Ordered recovery | Event cursor and state advance together. Stale workers cannot overwrite newer observations. | 5.3, 7.4, 8.3 |
| P10 Evaluation integrity | The grader scores after prediction and records incorrect certainty and needless abstention separately. | 4.3, 9.1–9.3, 10.3 |

## WW-03 · Database boundary test

The trusted test launcher creates a private disposable PostgreSQL 17 instance. The native launcher accepts only Unix socket connections in a private directory. The Compose launcher uses the container loopback interface. Both load the same initialization SQL and test the same four group roles. Each role has one temporary service login. Every role probe starts a new client with a single password and a clean environment.

One active run scopes fixture inserts and observer reads. The observer sees the selected operation, with visibility masked when requested. The fixture can append duplicates but cannot choose a different run. The grader reads unmasked evidence and cannot modify it. The journal identity cannot connect to the ticket database. The controller switches runs and checks that the prior observation disappears. These are disposable integration tests. The original nine-case transport demo still runs in memory. The isolated test uses the PostgreSQL-backed MCP proposal profile.

## WW-04 · Scoped proposals

A trusted launcher supplies one enrollment through a dedicated descriptor. Only the launcher chooses workspace, subject, role, run, task, slot, route, schema version, target version, verifier revision, policy epoch and deadline. The operation is an internal note on T-42. A proposal carries its literal body for review. The first approved profile still permits only the exact Reviewed note. No proposal can authorize its own dispatch.

The proposal-only MCP profile has three fixed tools. `propose_note` accepts only ticket, visibility and body. `note_status` and `execute_note` take only an opaque handle. Pending execution is a status-only response. This profile has no downstream write capability. The WW-02 pre-approved synthetic transport experiment stays separate.

The slot key is (workspace, run, task, slot). Private enrollment bytes bind the exact subject and revisions. A different subject cannot take over an occupied slot. The gateway inserts once and checks the immutable enrollment and typed payload on every reuse. A conflict returns no handle. Status queries match the full enrollment and handle. The gateway checks time before and after storage. PostgreSQL stores private bytes under a unique key, with INSERT and SELECT only. New connections can recover the same handle. A mutex-backed implementation supports the no-credential demo inside one process.

## WW-05 · Finite policy

The pinned rule set covers two roles (assistant and reviewer), two targets (T-42 and T-99), two visibilities and the actions ticket.add_note and operation.read. The negative-control target T-99 never becomes a valid proposal. Read decisions still require an exact enrollment and operation match. A missing rule, inactive revision or unknown context denies access. Deny wins over review, which wins over allow. Every allowed write is raised to at least human review.

Compilation rejects unknown values, duplicate rule IDs, empty explicit selectors and unbounded positive writes. An omitted selector ranges over its finite domain. Simulation enumerates every combination and reports overlapping and fully shadowed rules. Only the embedded policy is active in this build. Checking another document is read-only and never activates it. The limits on grant duration and dispatch count are enforced by later approval and claim work.

## WW-06 · Operator decision

The CLI uses its own PostgreSQL login. A short-lived reviewer assignment binds that login to a workspace. An operator can inspect the frozen body and enrollment through a scoped view. No operator method is registered as an MCP tool. A decision requires a handle, observed version and explicit approve or reject action. The database uses the authenticated session identity, locks the policy and assignment, then serializes decisions for one immutable proposal. Only the first decision may create a grant. The grant expires at the earliest of five minutes, proposal expiry and assignment expiry. Revocation or a changed policy disables an existing grant. The gateway receives status only. Dispatch remains disabled until WW-07.

## WW-07 · Dispatch claim

The trusted controller binds one target adapter to the proposal service. Only that adapter can send a frozen note. The grant, task quota and projection are represented by one immutable claim, unique by grant, handle and workspace/run/task. A per-run cursor and event are written in the same transaction. An acknowledged commit is the only route to the adapter. No send capability is reconstructed from a status read. Losing the commit reply or a target reply leaves recovery read-only.

## WW-08 · Independent target readback

The controller starts a fresh synthetic version-7 window for one operation. Only the fixture may append or seal. Both operations update the same scope row, so closing waits for pending writers and a late append cannot cross a committed seal. Switching the active run invalidates an old observation capability. The observer can read only the restricted header and projected rows. The grader stays outside this path.

Capture the open, empty baseline before dispatch. Inspect from a separate observer connection with a new statement snapshot that joins the header to changes across the full scope, including wrong tickets and collateral mutations. Fetch at most two changes because a second is already a contradiction. Bind run and operation before mapping the actual handle to the fixed verifier profile. Local change IDs are stable within the run. Missing access or a scope mismatch gives UNKNOWN. A receipt cannot set the seal. This synthetic barrier is an explicit target capability.

## WW-09 · CLI walkthrough

The trusted supervisor starts six separate database sessions. Its scripted reviewer reads the immutable snapshot and uses the same versioned decision functions as `ww review` and `ww decide`. Four cases (exact, restart, denied and alternate) submit the proposal over MCP stdio. Other cases exercise the same Go service directly. The agent-facing tools accept no verdict, fault selection or approval.

The trusted launcher binds the ticket, expected body, visibility and version to a one-note contract. The default remains `T-42`, `Reviewed`, internal, version 7. Only the lab owner installs additional revision-specific profiles. The second fixture uses `T-17`, `Checked` and version 12. Policy denies public writes and the control ticket `T-99`. The database checks the profile at approval. The gateway checks the frozen arguments again before committing its claim. A mismatched baseline prevents capture.

Every target call goes through a separate MCP `add_note` subprocess. The child receives its fixture login and run binding through a private descriptor. Each run has an immutable baseline and a fresh ID. The insert trigger checks that the run and operation still own the active window. A target may exit after committing the change but before sending a receipt. A fresh proposal process reads the saved outcome in the restart case.

After dispatch the gateway records one bounded initial observation for a claimed handle and advances its event stream in the same transaction. A repeated execution sees the recorded status, including UNKNOWN. After a decision the harness compares target calls and grader counts before and after a repeat. A declined proposal has no claim or journal observation. The test separately closes and reads the target window to verify absence. WW-11 covers re-observation after a process exits.

## WW-10 · Journal replay

One stream belongs to a workspace and run. The exported stream ID is a random UUID. Only the trusted gateway can fetch bounded pages. The operation handle groups events within a stream. A monotonically increasing stream sequence orders them. The six facts below map to four public proposal versions.

| Transaction | Events in order | Projection |
|---|---|---|
| Proposal inserted | `proposal.created`, `policy.review_required` | v1 PENDING |
| Reviewer decides | `review.approved` or `review.denied` | v2 APPROVED or DENIED |
| One-use claim committed | `dispatch.claimed` | v3 DISPATCHING |
| Observation committed | `readback.observed`, `verdict.<outcome>` | v4 with one of four verifier outcomes |

The policy event records the review requirement on an admitted proposal. Rejected arguments and repeated requests that leave state unchanged add no transition. No operation can advance past a denial. A proposal insert starts the stream if needed. The same transaction writes the operation, appends its event or pair and advances the stream head. A locked head serializes writers only within one stream. A rollback restores both the sequence and checksum. Dispatch rechecks the grant clock after taking that lock. Each operation and stage can occur at most once.

The observer provides a summary from the same target snapshot used for the verdict. The window is open, closed or unavailable. Counts use -1 for unavailable, 0 for none, 1 for one and 2 for two or more. The gateway persists that summary and the verdict. No observation grants a new dispatch. A reviewer cannot call the observation function.

The exporter uses a read-only repeatable-read transaction, pages of 16 and a maximum of 128 events. Every page must agree on stream, head, cutoff and checksum. The bounded CLI rejects incomplete snapshots, gaps, unexpected fields, wrong stage order and invalid reason codes. Its pure reducer uses the recorded cutoff and deadlines for pending and approved operations. It returns operations in creation order. Later policy changes or reviewer revocations are live authorization checks outside this historical projection. Replay never reevaluates eligibility to send.

The stream head stores a rolling SHA-256 checksum over the previous value and the typed event fields. The export includes the cutoff in the final checksum. This detects accidental edits or drift relative to the recorded head. Anyone able to replace both the archive and its checksum can supply a different history. This lab assumes a trusted database owner, gateway and export path. It has no external signature or independent timestamp service.

## WW-11 · Restart and read-only recovery

The claim transaction saves the UUID of the target window captured before dispatch and creates a due read. The identity of the window, the reviewed note and the baseline version survive a gateway exit. Recovery reconstructs the verification contract from the immutable enrollment and payload. It cannot create, reset or seal a target window. The observer looks up the original UUID, handle and baseline together. Rotation, missing data or an unavailable observer produces UNKNOWN.

Each invocation of `ww recover WORKSPACE RUN` takes up to eight due jobs in one workspace and run. A fresh CLI opens only a journal gateway connection and a target observer connection. It has no target writer. This trusted path shares the gateway's journal privileges. It does not provide a separate database security boundary against a malicious gateway.

1. The live inspector uses generation 0. A read becomes eligible one second after the claim or an inconclusive result. An eligible job remains queued until a sweep takes it.
2. A sweep locks due rows with `SKIP LOCKED` and commits the new generations before reading the target. Each recovery read has a two-second timeout within a 24-second sweep. A lease becomes eligible for replacement after 30 seconds. Replacement fences an earlier reader even if its response arrives first.
3. Under the queue row lock, the database matches the binding, handle, target UUID and generation. Each generation can append one result. Only UNKNOWN allows another read. Generations count leases, whereas committed attempts determine event positions and public versions. This keeps the journal contiguous after a crashed reader.
4. The third recovery lease is final. If its worker disappears, a later sweep records unavailable evidence and escalates the operation. If the worker reports UNKNOWN, the same transaction appends `review.required`. In both paths the queue entry disappears and the claim stays spent.
5. An active workspace reviewer can acknowledge the displayed version once. This adds `review.acknowledged` and increments the version. Neither the verdict nor the original grant changes. A stale view must refresh.

This is a manually triggered lab sweep. It needs the original databases and a trusted launcher. Stopping the sweeps leaves work pending. A crash before the send can leave an approved write permanently unperformed.

## WW-12 · Attribution, pagination and finality

Retain one active synthetic target window and separate window scope (`run_id`) from change provenance (`source`). Adding a dedicated `ww_background` group role lets the trusted harness write unrelated ticket updates through `lab_api.append_background_change`, while `ww_fixture` stays restricted to `lab_api.append_change` (`source = 'operation'`). Rejected alternatives: letting `ww_fixture` self-declare `background=true` would weaken attribution integrity; filtering `observed_changes` by `WHERE operation_id = $1` without an independent completeness proof would hide background or unattributed rows.

Both write paths and `lab_api.seal_window` contend on the same `target.active_scope` row lock, so `record_count` advances atomically with each committed insert and rolls back on abort. `target.active_scope` adds `mask_attribution` (default `false`), set only through `lab_api.start_attributed_window`. `lab_api.observed_changes` joins on `run_id` alone so background and masked rows stay visible, hides `operation_id` on background rows, and nulls both `source` and `operation_id` when `mask_attribution` is true.

`internal/readback` reads window metadata and keyset pages (`change_id > after ORDER BY change_id LIMIT pageSize + 1`) inside one read-only repeatable-read transaction, deduplicates identical replayed rows, rejects disagreeing copies as `inconsistent_change`, stops on cursor stalls, page/row/raw-byte/JSON-byte caps (default 8 rows/page, 8 pages, 64 unique IDs, 64 KiB), and releases the target snapshot before writing to the journal. `Observation.RecordCount` counts all window rows (including background), whereas journal `Evidence.Changes` counts only reliably attributed self-operation rows (capped at 2, `-1` if unavailable).

In `internal/verify`, global missing identity fields still abstain immediately, whereas a per-row missing `operation` or `kind` marks the batch incomplete without suppressing an uncontradicted, reliably attributed violation on another row. Ordinal change IDs (`c9` before `c10`) sort numerically so paging order cannot alter the first conflict reason.

## WW-13 · Scoped operator API

`internal/operatorapi` exposes a loopback-oriented, same-origin HTTP adapter over the existing PostgreSQL reviewer functions without registering any operator path as an MCP tool. Because the database authenticates reviewers by `session_user`, each enrolled principal binds to its own dedicated `PostgresReviewer` connection (serialized via mutex, never a shared login pool).

A trusted launcher issues random 32-byte one-time enrollment tokens stored only as SHA-256 digests. `POST /api/v1/session` atomically consumes the token from a strict JSON body (never from a URL), creates a random `HttpOnly` + `SameSite=Strict` session cookie (with `Secure` on TLS or when configured) and returns a per-session CSRF token. Every request enforces exact `Host` matching, `Origin` (and `Sec-Fetch-Site`) checks, no query parameters, `Cache-Control: no-store`, opaque `X-Request-Id`, and redacted structured audit logs free of tokens, cookies, CSRF values and note bodies.

`journal.active_reviewer(ws)` and `journal.review_snapshot(ws, rid, batch)` are added in `db/sql/dispatch.sql` for `ww_reviewer` only so `GET /api/v1/runs/{run}/snapshot` verifies assignment liveness and reads the redacted queue summary plus stream watermark inside one read-only repeatable-read transaction without accepting a client-supplied workspace. `GET /api/v1/operations/{handle}` returns the private card with `ETag: "<version>"`. `POST /decision` and `POST /acknowledgement` require `X-CSRF-Token` and `If-Match`, returning byte-identical `404` responses for foreign and nonexistent handles before invoking the atomic database functions, and `412` on stale versions. `DELETE /api/v1/session` revokes the session and clears the cookie. SSE streaming belongs to WW-15.

## WW-14 · Operator approval interaction

Keep the offline report (`web/index.html` → `web/dist/index.html`) completely separate from the interactive operator console (`web/operator.html` → `web/dist-operator/operator.html` via `web/vite.operator.config.ts`). The operator bundle stores CSRF tokens only in React memory (never `localStorage`, `sessionStorage`, or URLs) and clears all private card data on `401` or sign-out.

State is split into authoritative server data, in-flight submission phase (`idle` / `sending` / `verifying`), and local UI navigation (`run`, `filter`, `selectedHandle`, `mobileView`). Monotonic sequence counters discard late older `GET` responses. Decisions never update optimistically; if a `POST` loses its reply or hits `5xx`, buttons remain disabled while the UI issues a read-only `GET` to converge on server state without resending the write. Desktop shows a two-column queue and immutable detail view with visible whitespace, quoted body and byte count; narrow viewports switch between queue and detail (`data-mobile-view`) with `ArrowUp`/`ArrowDown`/`Home`/`End` navigation, `Escape` / Back return, and focus restoration preserving the active filter.

## WW-15 · Bounded SSE status stream and backfill

`GET /api/v1/runs/{run}/events` adds a bounded, same-origin Server-Sent Events stream guarded by the same `Host`, `Origin`, `Sec-Fetch-Site`, no-query, cookie session and DB `active_reviewer` checks as all WW-13 routes. `journal.review_events(ws, rid, after_seq, page_size)` exposes only redacted lifecycle fields (`stream_id`, `last_seq`, `total_proposals`, `seq`, `handle`, `stage`, `kind`, `occurred_us`, `window_state`, `changes`, `reason`) to `ww_reviewer` inside one read-only repeatable-read snapshot.

Clients resume with `Last-Event-ID: <streamUUID>:<seq>`. Complete committed slices are emitted as atomic `event: batch` frames so paired or triple transitions (`proposal.created` + `policy.review_required`, `readback.observed` + `verdict.*`, and optional `verdict.UNKNOWN` + `review.required`) are never split across the 32-row page limit. When a non-final page ends inside an atomic group (including a trailing `verdict.UNKNOWN` whose optional `review.required` may reside on the next page), the server trims back to the last complete boundary and re-reads from that cursor. Cursors landing inside a group emit `mid_group_cursor`, and invalid interior groups or zero-progress pages emit `group_boundary_error`.

A missing cursor emits `event: reset` with `reason: "initial_sync"` and **keeps the connection open** streaming subsequent events from `initial.LastSeq`. All other reset reasons (`stream_changed`, `cursor_expired` when `last_seq - seq > maxBacklog`, `cursor_ahead`, `gap`, `mid_group_cursor`, `group_boundary_error`, and `snapshot_truncated` for runs over the 64-proposal limit without a watermark) close the stream without advancing past omitted items. Heartbeats use SSE comments. Each operator has a capped stream count (`429`), bounded write buffer (`8` frames), and write deadline (`5s`); slow consumers, logouts, operator revocations and DB assignment expirations terminate cleanly with zero leaks.

On the client, `stream.ts` separates `appliedCursor` (the last complete snapshot applied to the UI, used for `Last-Event-ID`) from `pendingCursor` (highest contiguous SSE event received while syncing). Any pending sync or transient refresh failure disables write buttons until a complete snapshot for the matching workspace, run, and stream catches up; bursts coalesce to one in-flight snapshot refresh with one follow-up pass, and repeated refresh failures pause automatic retries (`sync_failed`) for manual recovery. All truncation paths (`snapshot_truncated` over SSE or HTTP `409`, and incomplete snapshots) share one invalidation helper that bumps request/stream epochs so late responses or stale `401` errors cannot resurrect cleared UI or log out a new session. The SSE parser normalizes LF/CRLF/CR across chunk boundaries, handles split UTF-8, discards unterminated EOF blocks, checks `text/event-stream` and payload schemas, caps frame buffers at 256 KiB, and applies capped exponential backoff honoring `Retry-After` on `429`/`503`.

## WW-16 · Searchable offline evidence timeline

Keep the evidence timeline as a third standalone single-file build (`web/timeline.html` → `web/dist-timeline/timeline.html` via `web/vite.timeline.config.ts`). It stays strictly read-only and offline: zero `fetch`, zero `/api/v1/`, zero `/events`, zero `Last-Event-ID`, zero cookies/CSRF/enrollment tokens, and zero browser storage writes. Neither the 64-proposal snapshot limit nor the 32-row SSE page cap changes; synthetic 10,000-row datasets live strictly in frontend tests to profile virtualization, indexing, filtering and recheck performance.

`web/src/timeline/model.ts` parses redacted `ww.journal.v1` JSON exports with bounded import limits (`8 MiB`, `20,000` events, `128`-char strings; rejecting forbidden private fields such as `body`, `payload`, `token`, `cookie`, `csrf` and `password`), enforces `replay.go` / `events.sql` lifecycle rules (canonical UUIDv4, allowed kinds/reasons, stage progression, atomic pairs, timestamps and field constraints), counts missing sequences via sorted unique intervals (`O(n log n)`, never iterating `1..maxSeq`), and separates journal structure (`valid`/`invalid`), observation evidence (`sufficient`/`insufficient`/`none`), checksum status (`Structure only · checksum not verified` offline; cross-checked locally via `bin/ww replay` in tests) and business verdict. Deep links (`#stream=<id>&op=<id>&seq=<n>`) require joint matching across supplied identifiers, reject malformed/ambiguous/mismatched links explicitly, clear conflicting filters on valid jumps, and re-resolve after local JSON imports. Built-in `exported_fixture` samples (`masked-internal`, `public`, `dropped`, `before`) match `bin/ww replay`; `recovery-escalated` and `partial-gap` are explicitly labeled non-CLI simulations/controls. Virtualized windowing renders a constant visible slice (~15–30 rows) even for 10,000 synthetic rows. Pause/resume buffers incoming simulated events and clears stale checksum state on mutation.

## WW-17 · Verifier mutation suite

`internal/mutation` defines a deterministic 28-case verifier mutation suite (`ww.mutation-suite.v2`, manifest `ww.mutation-manifest.v1`, exposed via `ww mutate`) separating blinded verifier inputs (`verify.Input`, freshly decoded from strict JSON bytes per candidate call) from an independent pinned manifest (`OfficialManifest`). Neither case IDs, mutation names, pair labels, nor expected verdicts ever enter candidate inputs.

The formal gate (`mutation.Run`) requires exact manifest membership (28 unique case IDs/oracles, 1 `reference`, 2 `baseline`s, 6 `mutant`s, non-nil `Run`), pre-mask world-difference proofs for `P1-visibility` (`M23`/`M24`) and `P2-body` (`M25`/`M26`), and a real mutate-then-restore proof for `M08-field-restored`. Execution errors, decode failures, invalid verdicts, missing predictions, or manifest gaps produce `status: "invalid"` (never `killed: true` or `ok: true`) without leaking raw error strings; blind-pair comparison requires valid outputs from both sides. Subset/custom experiments use `mutation.RunResearch` (`mode: "research"`, `ok: false`). `ww mutate` exits `0` on `pass`, `1` on regression `fail`, and `2` on `invalid`. `bench/visibility/grader` remains untouched.

## WW-18 · Six-minute reproducible demo

Keep `compose.yaml` untouched and add a dedicated `compose.demo.yaml` (default project `ww-demo-lab`) wired to `make demo-lab`, `make demo-lab-stop`, and `make demo-lab-reset` via `scripts/demo-lab.sh`. PostgreSQL 17 runs strictly on the internal bridge network with zero published host ports (`scram-sha-256` on host and local sockets). A separate non-root `demo` container runs the cross-compiled Go binary (`ww demo-serve`), connects to `postgres:5432` using per-project random role passwords (never receiving `ww_owner` / `POSTGRES_PASSWORD`), and binds HTTP solely to `127.0.0.1:${WW_DEMO_PORT:-18080}` with exact `Host` validation.

`ww demo-serve` serves a pure-HTML overview hub (`/`, `/demo`, `/demo/status`, allowlisted `/demo/exports/<name>.json`), the existing operator console (`/operator.html` backed by untouched `operatorapi.Server` with separate `review_a` and `review_b` `ww_reviewer` connections), and the strictly offline bundles (`/timeline.html` and `/report.html`, both carrying `Content-Security-Policy: ... connect-src 'none'`). Single-use enrollment tokens are written exclusively to `0600` files under `.local/demo-lab/<project>/state/` and never appear in URLs, logs, HTTP payloads, or browser storage.

On a fresh volume (`mode: "fresh"`), `ww demo-serve` seeds five scripted reference cases (`exact`, `public`, `masked-internal`, `dropped`, `before`) through real MCP stdio subprocesses (`_demo_fixture` + `readback.CaptureWithContract`), exports their redacted `ww.journal.v1` histories, computes the `ww mutate` report, and leaves `ww18-live-approval` at `PENDING v1` for manual human approval. Only after a human approves in `/operator.html` does the single-shot background dispatcher claim, execute `add_note` once, seal, inspect, and export `live-approval.json`. On a retained-volume restart (`mode: "resumed"`), existing proposals and case runs are verified read-only without reseeding or resending claimed writes, and `demo-lab.sh` probes `127.0.0.1:$PORT/healthz` before returning. `demo-lab-reset` refuses to delete volumes or containers lacking `com.writewitness.demo=true` and `com.writewitness.project=<project>`.

## WW-19 · PR regression report

`internal/report` and `bin/ww verify-report` (`make verify-report`) convert **one** official `mutation.Run(DefaultSuite(), DefaultCandidates())` evaluation into three consistent artifacts under the ignored `artifacts/verify-report/` directory: versioned JSON (`ww.pr-report.v1`), JUnit XML (`encoding/xml`), and redacted Markdown (`summary.md` for GitHub Actions Job Summary). Prior output files are removed before writing atomically so a failed or interrupted run can never leave a stale green report behind.

Exit codes strictly preserve three states on the compiled binary: `0` (`pass`), `1` (valid evaluation where `reference` regressed or an expected-killed control survived), and `2` (`invalid` manifest, input digest drift, execution error, zero valid predictions, incompatible schema/manifest version, unsafe metadata/output sentinel, or write error). Expected-killed weak baselines (`id-only`, `always-unknown`) and handcrafted mutants (`6`) are reported separately from `reference` regressions; zero denominators render as `N/A`; failure breakdowns distinguish `verdict_error`, `reason_only`, and `invalid_execution`. Dynamic tokens pass strict allowlists and secret/absolute-path redaction guards across all three formats. A separate read-only `verify-report` GitHub Actions job (`permissions: contents: read`, `persist-credentials: false`, no PR comments, no external AI) publishes only a validated `summary.md` or a static safe failure notice.

## Future persistent path

```mermaid
stateDiagram-v2
    [*] --> PENDING
    PENDING --> DENIED: reject
    PENDING --> APPROVED: review
    PENDING --> EXPIRED: timeout
    APPROVED --> DENIED: revoked
    APPROVED --> EXPIRED: timeout
    APPROVED --> DISPATCHING: guarded claim
    DISPATCHING --> VERIFYING: inspect
    DISPATCHING --> UNKNOWN: interrupted
    UNKNOWN --> VERIFYING: observe only
    VERIFYING --> CONFIRMED: exact effect
    VERIFYING --> NO_EFFECT: final absence
    VERIFYING --> CONFLICT: contradiction
    VERIFYING --> UNKNOWN: incomplete evidence
```

Create a unique operation per subject-bound task slot. Bind operator approval to immutable typed arguments, target version, route, verifier revision, expiry and active policy epoch. A short PostgreSQL transaction locks policy head, task, operation, grant and stream head in order. After checking real time, it consumes one grant, inserts one unique claim and appends the matching event. Only the live winner with an acknowledged commit receives a transient send capability. Calls happen outside database locks. Crash recovery reads only and uses a generation guard. Do not use an expired lease to authorize a second send.

The target's closure barrier must serialize future changes with finality. The observer must see all attributable changes across the declared resource scope. A target that cannot provide those facts may leave the operation UNKNOWN indefinitely. No exactly-once promise is made.

## Testing and security boundary

Run the reference pair, duplicate page, open/closed absence, malformed input and substitution tests before changing transports. Run integration tests in subprocesses with fixed synthetic inputs, a deadline and no API credentials. Reject extra output on protocol stdout. Store only bounded counts, reason codes, protocol identifiers and synthetic evidence in the UI report. Keep the disclosure of full test truth downstream of the decision. Add database process-kill and browser-staleness tests only when those components exist.

Release evaluation follows `docs/evaluation.md`. Run no external actions in tests. WW-13–WW-15 implemented authenticated same-origin operator HTTP API, approval UI, and bounded SSE streaming; WW-16–WW-19 added the offline timeline, mutation suite, loopback demo, and PR regression gate; WW-20–WW-25 added offline stateful policy replay (`internal/policy`), the pending-only `ww host-stdio` contract adapter, the blinded 240-slot fault matrix and subprocess durable-file `SIGKILL` barriers (`internal/faultmatrix`), the fixed-arrival 5-mode synthetic latency harness (`internal/perf`), the fail-closed micro-USD model budget ledger (`internal/budget`), and the 5-task scripted pilot skeleton (`internal/pilot`). External ticket integrations, interactive LLM host runs, the 5.63h full perf grid, live model pilot runs, and hosted release remain future work.
