import { test } from "node:test"
import assert from "node:assert/strict"
import { readFile } from "node:fs/promises"
import { setTimeout as wait } from "node:timers/promises"
import { JSDOM } from "jsdom"

test("offline reader separates verdicts, replies and the grader in all nine cases", async t => {
  const html = await readFile(new URL("../dist/index.html", import.meta.url), "utf8")
  const report = JSON.parse(await readFile(new URL("../src/report.json", import.meta.url), "utf8"))
  const dom = new JSDOM(html, { runScripts: "outside-only" })
  t.after(() => dom.window.close())
  const { document } = dom.window
  assert.equal(document.querySelectorAll("script[src], link[href], img[src]").length, 0)
  assert.doesNotMatch(html, /ww_secret_sentinel|Reviewed/)
  const script = document.querySelector("script[type=module]")
  // The build is a self-contained local module with no imports.
  dom.window.eval(script.textContent)
  for (let n = 0; n < 50 && !document.querySelector("nav"); n++) await wait(10)
  const buttons = [...document.querySelectorAll("nav button")]
  const get = s => document.querySelector(s)
  const click = async b => { b.click(); await wait(0) }
  assert.equal(buttons.length, 9)
  assert.match(get("header").textContent, /Synthetic data/)
  assert.match(get("h2").textContent, /public/)
  await click(get(".compare"))
  assert.equal(buttons[0].getAttribute("aria-pressed"), "true")
  for (const [i, r] of report.runs.entries()) {
    if (buttons[i].getAttribute("aria-pressed") !== "true") await click(buttons[i])
    assert.equal(get(".detail .badge").textContent, r.decision.result.verdict.replaceAll("_", " "))
    assert.ok(get(".evidence").textContent.includes(r.decision.result.reason))
    assert.equal(get(".truth").open, false)
    await click(get(".truth summary"))
    assert.equal(get(".truth").open, true)
    assert.deepEqual([...document.querySelectorAll(".facts dd")].map(e => e.textContent),
      [String(r.targetCalls), String(r.targetRows), r.truthVisibility])
    await click(get(".trace summary"))
    assert.match(get(".trace").textContent, /2026-07-28/)
  }
})
