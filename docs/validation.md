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

## Reproduction

- `make validate db-config` passed, including Go module verification, vet, the race detector, seven embedded PostgreSQL checks, TypeScript and the offline reader.
- `make db-isolated` passed both live cluster runs. `make walkthrough` also checked cross-run parity and wrote the JSON report.
- `go test -count=6 ./internal/proposal ./internal/lab ./internal/policy` passed on the host.
