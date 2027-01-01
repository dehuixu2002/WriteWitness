# Release review

## GitHub pre-release · [v0.1.0-rc.3](https://github.com/dehuixu2002/WriteWitness/releases/tag/v0.1.0-rc.3) · 2027-01-01

WriteWitness checks whether a synthetic MCP write matches the operation a reviewer approved. This candidate preserves failed agent trials after dispatch, separates model decisions from target effects and independently replays recorded transitions. The revised guide connects the simulator, PostgreSQL recovery and local model results to their individual limits. Source verification checks the archive against the exact Git revision, MIT license, dependency locks and schema.

Use the [quick start](https://github.com/dehuixu2002/WriteWitness/blob/v0.1.0-rc.3/README.md#quick-start) without model credentials. The [source candidate](https://github.com/dehuixu2002/WriteWitness/blob/v0.1.0-rc.3/docs/candidate.md) includes deterministic evidence. Local model trials are optional. Use disposable data on a trusted host. No production connector is included.

## WW-29 release rehearsal

**Method.** Automated Chromium and engineering self-review only. No peer feedback or human timing was collected. The task was to find the approval, verify its scope, observe exactly one effect and explain why a reply can disappear without requiring another send. Success required a 360 CSS pixel overview with no document overflow, a usable keyboard path, a stale reviewer warning and replay agreement.

1. Start a new labeled project. The launcher submits a synthetic internal T-42 proposal. Review the immutable note in one browser context, approve it, try a stale reject from another, then inspect that operation's export. Check 1 call, 1 effect and CONFIRMED.
2. Inspect the separate `dropped` operation from the same environment. Its scripted independent review and single dispatch precede simulated loss of the response. Closed readback and CLI replay agree on CONFIRMED / exact_change. Compare `before`, where missing observation requires UNKNOWN. Neither case authorizes retry.
3. Import evidence in the offline timeline. Use End, Home and ArrowDown, confirm the checksum limitation and verify that the timeline made no API calls. Stop and reset only the generated test project.

**Finding.** Wide tables containing UUIDs pushed the entire page sideways. A 360×800 emulated viewport on HeadlessChrome 160.0.8195.19 measured 339 CSS pixels of overflow before and 0 after, one completed run each. The tables now have separate keyboard-focusable, named scroll regions. Added guidance distinguishes a lost reply from an unobserved effect. The original page-wide confirmation assertion could read a scripted row, and one intermediate test hit a missing document body during navigation. The new assertion waits for the live handle and checks its row. This is not a full assistive-technology audit.

**Setup.** Overlapping Docker projects exhausted the small local engine disk. The harness now registers cleanup before launching, uses random project suffixes and releases the second database before the partial-startup test. Installation and startup time depend on caches. Peer validation remains pending.

Reproduce with `node scripts/demo-chromium-e2e.mjs --require-chromium` and then `node scripts/demo-lab-smoke.mjs`.
