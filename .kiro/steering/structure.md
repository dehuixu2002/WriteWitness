---
inclusion: always
---

# Repository conventions

- `cmd/ww` owns the CLI. `internal/lab` owns the controlled process harness. `internal/verify` owns input checks and deterministic verdicts. Keep benchmark truth out of the latter.
- `bench/visibility/inputs` holds projected observations. Only an independent test harness may open `bench/visibility/grader`. Never send a scenario name or path to the checker.
- `db` contains the storage contract. `web` renders sanitized report fields. `docs` contains reference material and the original issue estimates.
- For each change name the WW issue, acceptance criteria and tests. Change the linked specification before widening a boundary. Mark a task complete only after collecting evidence. Do not modify the grader merely to make a test pass.
