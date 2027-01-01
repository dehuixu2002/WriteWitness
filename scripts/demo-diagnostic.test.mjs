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

import { EventEmitter } from "node:events"
import { waitForWsUrl } from "./demo-browser.mjs"

test("browser readiness requires a complete child loopback endpoint", async () => {
  const child = Object.assign(new EventEmitter(), {stderr: new EventEmitter()})
  const ready = waitForWsUrl(child)
  child.stderr.emit("data", "DevTools listening on ws://192.0.2.1:80/devtools/browser/other\n")
  child.stderr.emit("data", "DevTools listening on ws://127.0.0.1:3456/devtools/browser/abc")
  child.stderr.emit("data", "-123\n")
  assert.equal(await ready, "ws://127.0.0.1:3456/devtools/browser/abc-123")
  await assert.rejects(waitForWsUrl(child, 5), /No local Chromium endpoint/)
  const exited = waitForWsUrl(child)
  child.emit("exit", 1)
  await assert.rejects(exited, /No local Chromium endpoint/)
  assert.equal(child.stderr.listenerCount("data"), 0)
})
