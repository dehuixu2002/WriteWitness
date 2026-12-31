# PostgreSQL recovery under contention

Run `make db-recovery` from the repository root with the same dependencies as `make db-smoke`. It performs the existing smoke checks on a new disposable Compose project and requires an explicit pass from TestRecoveryStudy. Only this variant sets PostgreSQL max_connections to 160, enough for 64 gateway and 64 independent observer sessions plus the fixture. The ordinary smoke run retains its original configuration. The second Compose run in CI exercises the study.

## Three checks

1. **Late commit.** A child gateway commits a claim and sends one complete request through a pipe. The parent fixture inserts and seals the target in an open transaction, kills the child with SIGKILL, and waits for the recovery lease. The first recovery sees zero committed changes and records UNKNOWN. Retrying execution must not send. After the parent commits, the next recovery must record CONFIRMED with one physical change. A separate session then tries to submit old UNKNOWN evidence for generation 1. The test requires rejection and unchanged version 5 replay. The existing two-session fence test also attempts the stale write while generation 2 is uncommitted.
2. **Reader race.** For each worker count, kill the sender after the target commit. Release independent gateway/observer pairs together against one due operation. Exactly one observation must be recorded. After the sweep every gateway session must see CONFIRMED. Retry execution, count rows with the separate grader and replay the journal. A new operation is used for each count.
3. **Mixed load.** Run 20 waves. In each wave prepare one crashed sender with an already committed change and wait 1.1 seconds for lease eligibility. Release three bursts of three approved normal operations, adding the recovery to one burst in rotation. Two gateway connections serve the burst. The target fixture deliberately supports one active observation window per database. Three private copies of the ticket database isolate the ordinary lanes from the recovery lane. All share one journal. Each copy denies gateway login. Each operation is checked again after its burst for claim, terminal version, send count and exactly one target row.

The initial mixed design opened all windows up front on a single target database. The first recovery returned UNKNOWN because creating another window replaces the singleton active scope. That run failed and is excluded from performance statistics. The corrected fixture keeps each window active through verification. No production SQL, privilege rules, dispatch or recovery algorithms were changed.

## Local trials on fresh PostgreSQL 17 clusters

Four independent `make db-recovery` runs were executed on Apple M5 (macOS `arm64`, Go `1.27.5`) with PostgreSQL 17 in Docker (three initial trial rounds plus one final handoff verification run). In every run, the late-commit check moved from `UNKNOWN` to `CONFIRMED`, rejected the stale generation-1 observation, and kept `effects=1` and `redispatches=0`. All four reader races (`1`, `8`, `32`, and `64` independent gateway/observer pairs) recorded exactly `1` observation each and converged (`1/1`, `8/8`, `32/32`, `64/64`) with `effects=1` and `redispatches=0`.

| Run | Duration | Normal | Recovery | Effects | Redispatches | Service p95 (ms) | Burst p95 (ms) | Gateway wait p95 (ms) | Contended | Lock wait samples | Peak waiting locks |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| Trial 1 | 31.89s | 180/180 | 20/20 | 200 | 0 | 6.472 | 10.416 | 8.002 | 80/200 | 0/480 | 0 |
| Trial 2 | 31.66s | 180/180 | 20/20 | 200 | 0 | 4.724 | 11.433 | 6.719 | 80/200 | 0/421 | 0 |
| Trial 3 | 30.74s | 180/180 | 20/20 | 200 | 0 | 3.167 | 9.351 | 5.792 | 80/200 | 0/346 | 0 |
| Handoff | 30.70s | 180/180 | 20/20 | 200 | 0 | 5.341 | 11.647 | 5.775 | 80/200 | 0/339 | 0 |

Across the four independent runs, all 16 reader races (`1`/`8`/`32`/`64` per run) recorded one winner each, and the mixed bursts completed `720/720` normal and `80/80` recovery operations with `800` target effects and `0` redispatches. Variation across rounds reflects normal run-to-run variance on small samples, not a performance trend or improvement.

Percentiles use nearest rank (for 20 recovery samples per run, p95 is the 19th order statistic). Service time starts after acquiring the gateway connection. Burst latency includes scheduling and connection wait. Neither includes setup, review, the crash, the 1.1-second lease delay, or post-run grading. The harness samples ungranted `pg_locks` entries for the participating sessions on a 1 ms ticker. No waits were visible in `1,586` samples across the four runs (`480`, `421`, `346`, and `339`), though sub-millisecond waits can be missed. The two-session gateway pool is a test constraint. These small bursts measure recovery correctness and local latency, not a sustained production SLO.

On GitHub Actions (`cdc8bef`), [Verify run #53055335850](https://github.com/dehuixu2002/WriteWitness/actions/runs/53055335850) passed all 3/3 jobs (`demo-smoke`, `verify-report`, `local-lab`), including the second Compose run executing `TestRecoveryStudy`.
