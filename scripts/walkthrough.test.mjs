import assert from "node:assert/strict"
import { randomUUID } from "node:crypto"
import test from "node:test"
import { parseRuns } from "./walkthrough.mjs"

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
