# PostgreSQL boundary

The journal and ticket databases have separate access rules. One active run limits which changes the observer can read. Switching the run must hide all previous rows. The fixture allows duplicate writes so the verifier can detect them.

| Group role | Allowed surface | Required denial |
|---|---|---|
| ww_gateway | Create proposals, inspect status, claim, lease scoped reads and record observations through restricted journal functions | No connection to ww_ticket |
| ww_fixture | Append changes and seal the active operation | No reads of raw changes, inserts into a foreign run or background provenance |
| ww_background | Append target-proven unrelated background updates to the active window | No operation writes, sealing, window starts, raw reads or observer views |
| ww_controller | Start a fresh operation with a generated run ID | No raw facts, journal connection or choice of an old run ID |
| ww_observer | Read projected changes for the active operation | No mask changes, raw facts or writes |
| ww_reviewer | Inspect assigned proposals, decide and acknowledge unresolved outcomes through restricted functions | No direct changes to proposals or decisions, no connection to ww_ticket |
| ww_grader | Read synthetic facts | No mutations or journal connection |

## Reproduce the checks

| Command | Needs | What it exercises |
|---|---|---|
| `make walkthrough` | Same runner as `make db-check` plus Node | 16 synthetic workflows and a private JSON report |
| `make db-check` | Dependencies for the selected runner below | Local Compose when available, otherwise the Linux guest |
| `make db-test` | Go, Node and npm | PGlite database privileges, rollback tests, isolated ticket stores and the compiled Go checker |
| `make db-config` | Docker Compose v2 | Compose file interpolation and syntax |
| `make db-isolated` | Node, Go, Python 3, curl | Two real PostgreSQL 17.12 clusters, distinct logins, persistence and competing CLI approvals and a 32-session dispatch race in a Linux guest |
| `make db-native` | Native PostgreSQL 17, OpenSSL | A disposable local cluster with private Unix socket and separate service logins |
| `make db-smoke` | Go, running Docker engine, Compose v2 and OpenSSL | A fresh volume, login and permission checks and a 32-session dispatch race |

The embedded suite uses PostgreSQL compiled to WebAssembly. It exercises roles through SQL. It cannot prove service authentication or the availability of a separate PostgreSQL server. Two fresh stores contain different notes. The same observer view masks visibility on each. The test sends anonymous JSON to `bin/ww check` and compares both the bytes and verdicts. A visible public note or duplicate creation can prove a conflict. An empty or matching open view still lacks an authoritative closure barrier and stays UNKNOWN.

The native launcher looks in `.local/toolchain/pgsql/bin` and then PATH. It creates a short-lived private directory under /tmp, disables TCP, and requires a host that allows PostgreSQL shared memory. The container launcher uses an isolated Compose project and no published port. Both start with empty data. They remove their own temporary clusters on exit. Never point the initialization and smoke scripts at an existing database.

Seven NOLOGIN group roles have distinct privileges. For live checks the launcher provisions four service logins, one controller, one background writer and three reviewer logins (`review_a`, `review_b` in `demo`, and `review_c` in `foreign`) with independent credentials. Each connection must succeed for its own database. A failed connection to another database counts as an expected denial only when the server reports the database privilege error. No service needs the bootstrap identity. Role-switching tests exercise table and view controls inside transactions that roll back.

The scope supports one isolated experiment at a time. The journal stores immutable proposals, reviewer assignments and decisions. One immutable dispatch claim spends the grant and the task quota. Its transaction advances a per-run cursor and records the event. The claim also binds the original target window UUID and schedules a read. Production identities remain separate work. The in-memory demo and PostgreSQL walkthrough have separate fixtures. The walkthrough records a first observation for each claim and appends a scoped event in the same transaction. Repeated or unbound observations cannot replace it. Only the database owner registers approval profiles. The walkthrough adds one synthetic alternate profile to the disposable journal.

## Recovery in a disposable cluster

Run `make db-isolated` or `make db-smoke` to exercise both process kills. The harness provisions credentials automatically. Inside that harness, `ww recover WORKSPACE RUN` uses `WW_DISPOSABLE=yes`, the local `PGHOST`, the gateway's `PGPASSWORD` and `WW_TEST_OBSERVER`. No writer password is passed. Each call scans once, reporting how many observations the CLI recorded. A count of zero can mean that a read is waiting on its deadline or that the database escalated an expired final lease.

Use `ww review HANDLE` from the separate operator socket session to inspect the disposition. For `required`, `ww acknowledge HANDLE VERSION` records that a reviewer saw the unresolved outcome. Refresh after a stale version. The verdict stays UNKNOWN and the grant stays consumed. Recovery reads never close an open window or treat a missing window as empty.

## Journal and export

Fresh clusters install `sql/events.sql` after the reviewer tables and before dispatch. The setup scripts initialize disposable databases only. They do not migrate an existing volume. The proposal and decision triggers append automatically. Claim and readback use the same private append function in their original transactions. The six application roles have no direct event or cursor mutation privileges.

The gateway can call `journal.event_page(workspace, run, after_seq, page_size)` for a single stream. Page size is 1–32. A cursor starts at 0 and advances to the last received sequence. Use the same workspace and run on every page. The trusted lab exporter is limited to 128 events and rejects larger streams. The returned records exclude names, private arguments, credential material and test facts. The function is unavailable to the observer, reviewer, fixture, controller and grader.

Use `make walkthrough`, then `bin/ww replay < artifacts/history/public.json` to inspect a closed-window conflict without opening a database connection. `TestJournalOrdering` exercises reversed transaction completion, rollback, independent streams and pagination against real PostgreSQL.

## Readback and finality

Both `db-smoke` and `db-isolated` run `TestTargetReadback` with distinct PostgreSQL logins. A controller calls `lab_api.start_window` and the read-only observer captures an open, empty baseline (version 7 by default and 12 in the alternate walkthrough). The trusted fixture may append zero or more effects and call `lab_api.seal_window`. Updating the same row orders sealing and appending. A stale scope or late append fails with SQLSTATE 44000.

The observer reads the header and keyset pages (`change_id > after ORDER BY change_id LIMIT pageSize + 1`) inside a single read-only repeatable-read transaction, joining `lab_api.observed_changes` on `run_id` alone so background and masked-attribution rows cannot be silently dropped. Default bounds are 8 rows per page, 8 pages, 64 unique IDs and 64 KiB of raw and serialized input bytes. Proven background changes count toward the window's authoritative `recordCount` but not the journal's attributed `changes` count. When `mask_attribution` is enabled through `lab_api.start_attributed_window`, both `source` and `operation_id` read as `NULL` for every row. The controller can advance the active scope, in which case old readers lose access. This lab does not model a target with no authoritative seal.

## When the Docker socket is unavailable

Run `docker context show` and `docker info` from your own terminal. If the client works there but a managed session reports permission denied, use `make db-check` in the managed session. On a Mac where both fail, check that Docker Desktop is running and the selected context points to the intended local engine. Do not loosen socket permissions. A successful `make db-config` checks configuration only.

The selector requires a local Unix socket, Compose and a responding engine. It avoids remote endpoints. When a preflight check fails it prints the reason and selects `db-isolated`. The first guest run needs downloads. Once a runner starts, any failure propagates to Make. CI always runs `make db-smoke` twice against distinct fresh volumes, so the alternative cannot mask a broken container setup.

## Local isolated test

The optional runner in `db/isolated` uses v86 to boot an Alpine Linux x86 guest in WebAssembly. It verifies 25 SHA-256 pins for the firmware, kernel and packages. The first build needs network access. Downloaded assets and guest binaries stay under `.local/ww-linux`. If a pinned upstream file changes or disappears the build fails. Review the new source and version before changing the manifest.

The guest uses 512 MiB of virtual RAM, no host mounts and no network relay. Its image contains an explicit list of test scripts, SQL files, package files and two Go binaries. The PostgreSQL process runs as the unprivileged postgres user over a private Unix socket. Two consecutive clusters execute the same SQL and native smoke scripts. Embedded PGlite, native guest and Docker are distinct test environments.

The gateway has no right to call `journal.decide`. The CLI authenticates using a separate temporary login with a workspace assignment. Each immutable proposal has version 1 until a decision is stored. The first decision moves it to version 2. An approval binds to the proposal handle and exact enrollment, the authenticated reviewer, assignment and active policy epoch. The cutoff is the earliest of task expiry, assignment expiry and 300 seconds. This build restricts approval to the exact synthetic note. A policy change or loss of the reviewer assignment prevents continued use. No claim is created here.
