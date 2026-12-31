# Post-RC checks

## H01 baseline

Save `artifacts/perf-reduced/report.json` after each clean `make bench-reduced`. Compare with `python3 scripts/compare-perf.py before.json after.json` on the same hardware. At d7cb5e7 on M5, 16 GiB, Go 1.27.5, Node 25.2.1, macOS arm64, the two 500/s full verification cells completed 231 and 219 of 500 with p95 464.73 and 498.88 ms. At 50/s both completed 50 with p95 8.12 and 9.02 ms. Eight workers, queue 64, 256 bytes, local fsync, no connection pool. The Docker engine reported 10 CPUs and 8217448448 bytes. Thermal state was not controlled. These are descriptive measurements. Keep RC1 intact.

## WW-23 local journal study

See the [paired measurements and durability boundaries](journal-study.md) for the five-rate synthetic comparison.

## WW-11 concurrent recovery

Run `make db-recovery` for the [PostgreSQL recovery study](recovery-study.md), including late commits, independent reader races and mixed workloads.
