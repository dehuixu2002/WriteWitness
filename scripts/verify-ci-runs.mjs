import assert from "node:assert/strict"
import { execFileSync } from "node:child_process"
import { readFileSync } from "node:fs"
import { fileURLToPath } from "node:url"
import { parseRuns } from "./walkthrough.mjs"

// Validate the whitelisted summary captured from two fresh db-smoke runs without
// retaining or uploading raw database logs.
export function verifySummary(text, replayFn) {
  const runs = parseRuns(text)
  assert.equal(runs.length, 2, `Expected 2 walkthrough runs, got ${runs.length}`)
  const lines = text.split(/\r?\n/)
  const histories = lines.filter(line => line.startsWith("WW_HISTORY "))
  assert.equal(histories.length, 32, `Expected 32 journal snapshots, got ${histories.length}`)
  const flat = runs.flat()
  for (const [i, row] of flat.entries()) {
    const input = histories[i].slice("WW_HISTORY ".length)
    const { operations } = JSON.parse(replayFn(input))
    assert.equal(operations.length, 1)
    assert.equal(operations[0].operation, row.operation)
    assert.equal(operations[0].state, row.scenario === "denied" ? "DENIED" : row.state)
  }
  const counts = {
    operatorAPI: lines.filter(l => l.startsWith("--- PASS: TestOperatorAPI ")).length,
    attribution: lines.filter(l => l.startsWith("--- PASS: TestAttributionAndFinality ")).length,
    recovery: lines.filter(l => l.startsWith("--- PASS: TestCrashRecovery ")).length,
    fencing: lines.filter(l => l.startsWith("PASS: WW-14 late-reader fencing")).length,
    liveTS: lines.filter(l => l.startsWith("PASS: live TypeScript client")).length,
  }
  for (const [name, got] of Object.entries(counts)) {
    assert.equal(got, 2, `Expected 2 ${name} passes, got ${got}`)
  }
  return counts
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  const text = readFileSync(process.argv[2], "utf8")
  const counts = verifySummary(text, input => execFileSync("bin/ww", ["replay"], { input, encoding: "utf8" }))
  console.log("PASS: 2 Compose walkthrough runs agree, 32 snapshots replayed, counts=" + JSON.stringify(counts))
}
