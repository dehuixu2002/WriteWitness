import assert from "node:assert/strict"
import { randomUUID } from "node:crypto"
import test from "node:test"
import { parseRuns } from "./walkthrough.mjs"
import { verifySummary } from "./verify-ci-runs.mjs"

const sample = () => Array.from({ length: 16 }, (_, i) => ({
  scenario: "sample-" + String.fromCharCode(97 + i), operation: randomUUID(), attempts: 2, reply: "accepted",
  state: "CONFIRMED", reason: "exact_change", fixtureCalls: 1, graderEffects: 1,
}))
const line = rows => "WW_WALK " + JSON.stringify(rows) + "\n"

test("strip unrelated output and compare runs without operation IDs", () => {
  const a = sample(), b = sample()
  assert.deepEqual(parseRuns("unrelated output\n" + line(a) + line(b)), [a, b])
  b[0].fixtureCalls++
  assert.throws(() => parseRuns(line(a) + line(b)))
})

test("reject partial, duplicated and unexpected report data", () => {
  assert.throws(() => parseRuns("PASS\n"))
  assert.throws(() => parseRuns(line(sample().slice(1))))
  for (const change of [{ private: "secret" }, { operation: "no" }, { scenario: "sample-b" }, { attempts: -1 }]) {
    const rows = sample()
    Object.assign(rows[0], change)
    assert.throws(() => parseRuns(line(rows)))
  }
})

test("verifySummary requires two runs, 32 snapshots and two passes for each gate", () => {
  const a = sample(), b = sample()
  const histories = [...a, ...b].map(r => "WW_HISTORY " + JSON.stringify({ op: r.operation, st: r.state }) + "\n").join("")
  const markers = [
    "--- PASS: TestOperatorAPI (1.0s)",
    "--- PASS: TestAttributionAndFinality (4.0s)",
    "--- PASS: TestCrashRecovery (4.0s)",
    "PASS: WW-14 late-reader fencing across two independent connections",
    "PASS: live TypeScript client against Go HTTP listener and PostgreSQL 17",
  ]
  const replay = input => {
    const parsed = JSON.parse(input)
    return JSON.stringify({ operations: [{ operation: parsed.op, state: parsed.st }] })
  }
  const full = line(a) + line(b) + histories + [...markers, ...markers].join("\n") + "\n"
  assert.deepEqual(verifySummary(full, replay), { operatorAPI: 2, attribution: 2, recovery: 2, fencing: 2, liveTS: 2 })
  assert.throws(() => verifySummary(line(a) + histories + [...markers, ...markers].join("\n"), replay))
  assert.throws(() => verifySummary(line(a) + line(b) + histories.split("\n").slice(1).join("\n") + [...markers, ...markers].join("\n"), replay))
  for (const m of markers) {
    assert.throws(() => verifySummary(full.replace(m, "SKIPPED"), replay))
  }
})
