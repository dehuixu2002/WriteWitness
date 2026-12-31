import { execFileSync } from "node:child_process"
import assert from "node:assert/strict"
import { test } from "node:test"
import { diagnostic } from "./demo-diagnostic.mjs"

test("failed child diagnostics exclude command arguments and output", () => {
  const marker = "PGPASSWORD=sk-ww-private-control"
  assert.throws(() => execFileSync(process.execPath,
    ["-e", "process.exit(1)", marker], {stdio:"ignore"}), error => {
    assert.ok(error.message.includes(marker))
    assert.equal(diagnostic(error), "Demo execution failed at unknown location")
    return true
  })
})
test("assertion diagnostics retain only script position", () => {
  const err = { code: "ERR_ASSERTION", stack: "secret\n    at fn (file:///private/demo-lab-smoke.mjs:42:9)" }
  assert.equal(diagnostic(err), "Demo assertion failed at demo-lab-smoke.mjs:42:9")
})
