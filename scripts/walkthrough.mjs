import assert from "node:assert/strict"
import { mkdirSync, readFileSync, renameSync, writeFileSync } from "node:fs"
import { fileURLToPath } from "node:url"

const fields = ["attempts", "fixtureCalls", "graderEffects", "operation", "reason", "reply", "scenario", "state"]
const uuid = /^[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$/

// Retain only typed summary rows, never the surrounding database log.
export function parseRuns(log) {
  const runs = log.split(/\r?\n/).filter(line => line.startsWith("WW_WALK ")).map(line => JSON.parse(line.slice(8)))
  assert.ok(runs.length > 0, "Missing walkthrough report")
  for (const rows of runs) {
    assert.equal(rows.length, 16, "Incomplete walkthrough")
    for (const row of rows) {
      assert.deepEqual(Object.keys(row).sort(), fields)
      assert.match(row.operation, uuid)
      for (const key of ["scenario", "reply", "state", "reason"]) assert.match(row[key], /^[a-zA-Z_-]{1,48}$/)
      for (const key of ["attempts", "fixtureCalls", "graderEffects"]) assert.ok(Number.isSafeInteger(row[key]) && row[key] >= 0)
    }
    for (const key of ["operation", "scenario"]) assert.equal(new Set(rows.map(r => r[key])).size, rows.length)
    const stable = items => items.map(({ operation, ...rest }) => rest)
    assert.deepEqual(stable(rows), stable(runs[0]), "Independent runs disagree")
  }
  return runs
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  const runs = parseRuns(readFileSync(process.argv[2], "utf8"))
  const rows = runs[0]
  mkdirSync("artifacts", { recursive: true })
  const tmp = "artifacts/walkthrough." + process.pid + ".tmp"
  writeFileSync(tmp, JSON.stringify({ schema: "ww.walkthrough.v1", scriptedReview: true, runs }, null, 2) + "\n", { flag: "wx" })
  renameSync(tmp, "artifacts/walkthrough.json")
  console.log("Synthetic tickets · scripted review · " + runs.length + " fresh database run(s)")
  console.log("Scenario          Reply         Outcome      Reason                      Tries  Calls  Rows*")
  for (const r of rows) {
    console.log(r.scenario.padEnd(17), r.reply.padEnd(13), r.state.padEnd(12), r.reason.padEnd(28),
      ...[r.attempts, r.fixtureCalls, r.graderEffects].map(n => String(n).padStart(5)))
  }
  console.log("* Grader-only rows are counted after verification. DENIED remains the review decision.")
  console.log("Saved all runs in artifacts/walkthrough.json")
}
