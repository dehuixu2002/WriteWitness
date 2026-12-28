import { test } from "node:test"
import assert from "node:assert/strict"
import { execFileSync } from "node:child_process"
import { existsSync } from "node:fs"
import { readFile } from "node:fs/promises"
import { performance } from "node:perf_hooks"
import { setTimeout as wait } from "node:timers/promises"
import { JSDOM } from "jsdom"
import {
  EMPTY_FILTER,
  MAX_IMPORT_EVENTS,
  analyzeTimeline,
  computeWindow,
  explainReason,
  filterTimelineEvents,
  formatDeepLink,
  parseDeepLink,
  parseJournalExport,
  resolveDeepLink,
  runReadOnlyRecheck,
} from "../src/timeline/model.ts"
import { TIMELINE_SAMPLES } from "../src/timeline/sample.ts"

function buildSyntheticJournal(rows) {
  const events = []
  const cycle = [
    { stage: 1, kind: "proposal.created", window: "", changes: -1, reason: "" },
    { stage: 2, kind: "policy.review_required", window: "", changes: -1, reason: "" },
    { stage: 3, kind: "review.approved", window: "", changes: -1, reason: "" },
    { stage: 4, kind: "dispatch.claimed", window: "", changes: -1, reason: "" },
    { stage: 5, kind: "readback.observed", window: "closed", changes: 1, reason: "" },
    { stage: 6, kind: "verdict.CONFIRMED", window: "", changes: -1, reason: "exact_change" },
  ]
  for (let i = 0; i < rows; i++) {
    const opNum = Math.floor(i / 6) + 1
    const c = cycle[i % 6]
    const op = `11111111-1111-4111-8111-${String(opNum).padStart(12, "0")}`
    const ev = {
      seq: i + 1,
      operation: op,
      stage: c.stage,
      kind: c.kind,
      occurredUs: 1798440000000000 + i * 1000,
      deadlineUs: c.kind === "proposal.created" ? 1798440300000000 : c.kind === "review.approved" ? 1798440200000000 : 0,
      window: c.window,
      changes: c.changes,
      reason: c.reason,
    }
    if (opNum % 5 === 0 && c.stage === 6) {
      ev.kind = "verdict.UNKNOWN"
      ev.reason = "missing_visibility"
    }
    events.push(ev)
  }
  return {
    schema: "ww.journal.v1",
    stream: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
    head: rows,
    asOfUs: 1798440000000000 + rows * 1000,
    checksum: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
    events,
  }
}

async function mountTimeline(t, hash = "") {
  const html = await readFile(new URL("../dist-timeline/timeline.html", import.meta.url), "utf8")
  const dom = new JSDOM(html, {
    url: `http://127.0.0.1:8080/timeline.html${hash}`,
    runScripts: "outside-only",
  })
  t.after(() => dom.window.close())
  const script = dom.window.document.querySelector("script[type=module]")
  dom.window.eval(script.textContent)
  const doc = dom.window.document
  const waitFor = async (fn, label, maxTries = 80) => {
    for (let i = 0; i < maxTries; i++) {
      const v = fn()
      if (v) return v
      await wait(10)
    }
    throw new Error("Timed out waiting for " + label)
  }
  await waitFor(() => doc.querySelector("main"), "timeline mounted")
  const setValue = (el, value) => {
    const proto = el.tagName === "TEXTAREA"
      ? dom.window.HTMLTextAreaElement.prototype
      : el.tagName === "SELECT"
        ? dom.window.HTMLSelectElement.prototype
        : dom.window.HTMLInputElement.prototype
    const setter = Object.getOwnPropertyDescriptor(proto, "value").set
    setter.call(el, value)
    el.dispatchEvent(new dom.window.Event(el.tagName === "SELECT" ? "change" : "input", { bubbles: true }))
  }
  return { dom, doc, waitFor, setValue }
}

test("timeline bundle stays strictly offline, read-only and isolated", async () => {
  const html = await readFile(new URL("../dist-timeline/timeline.html", import.meta.url), "utf8")
  const reportHtml = await readFile(new URL("../dist/index.html", import.meta.url), "utf8")
  assert.doesNotMatch(html, /\/api\/v1\/|\/events|Last-Event-ID|ww_session|csrfToken|enrollment-token|localStorage|sessionStorage/)
  assert.doesNotMatch(reportHtml, /\/api\/v1\/|\/events|Last-Event-ID|ww_session|csrfToken|enrollment-token/)
  for (const src of ["model.ts", "sample.ts", "main.tsx"]) {
    const code = await readFile(new URL(`../src/timeline/${src}`, import.meta.url), "utf8")
    assert.doesNotMatch(code, /\bfetch\s*\(|XMLHttpRequest|EventSource|WebSocket|localStorage|sessionStorage/, src)
  }
  const dom = new JSDOM(html, { runScripts: "outside-only" })
  try {
    assert.equal(dom.window.document.querySelectorAll("script[src], link[href], img[src]").length, 0)
  } finally {
    dom.window.close()
  }
})

test("timeline enforces replay.go semantics, separates evidence dimensions, counts sparse gaps safely and validates links", () => {
  // Reject secret/unredacted fields and import bounds.
  const withSecret = parseJournalExport(JSON.stringify({
    ...buildSyntheticJournal(1),
    events: [{ seq: 1, operation: "op-1", stage: 1, kind: "proposal.created", body: "TOP_SECRET" }],
  }))
  assert.equal(withSecret.ok, false)
  assert.match(withSecret.error, /unredacted field "body"/)
  assert.doesNotMatch(withSecret.error, /TOP_SECRET/)
  assert.equal(parseJournalExport('{"schema":"other"}').ok, false)
  assert.equal(parseJournalExport(JSON.stringify({
    ...buildSyntheticJournal(1),
    events: new Array(MAX_IMPORT_EVENTS + 1).fill(null),
  })).ok, false)

  // Orphan verdict.CONFIRMED (seq=1, head=1) MUST fail structure validation.
  const orphan = {
    schema: "ww.journal.v1",
    stream: "9f71af46-8037-4c67-80eb-e906cd44cc89",
    head: 1,
    asOfUs: 1798439737224590,
    checksum: "ed161f07cd7db9898007c0639a1caf816bdd7b70d709c7f71e7d551040f4763d",
    events: [{ seq: 1, operation: "61b507f7-4caf-434d-b7c1-5522c798e18e", stage: 6, kind: "verdict.CONFIRMED", occurredUs: 1, deadlineUs: 0, window: "", changes: -1, reason: "exact_change" }],
  }
  const orphanCheck = runReadOnlyRecheck(orphan)
  assert.equal(orphanCheck.structureValid, false)
  assert.equal(orphanCheck.checksumVerified, false)
  assert.equal(orphanCheck.ok, false)
  assert.ok(orphanCheck.issues.some(i => i.code === "invalid_stage"))

  // Unknown kind MUST fail structure validation.
  const unknown = {
    ...orphan,
    events: [{ ...orphan.events[0], stage: 1, kind: "bogus.unknown", reason: "" }],
  }
  const unknownCheck = runReadOnlyRecheck(unknown)
  assert.equal(unknownCheck.structureValid, false)
  assert.ok(unknownCheck.issues.some(i => i.code === "unknown_kind"))

  // Wrong operation interrupting atomic pair (proposal.created followed by different op).
  const splitPair = buildSyntheticJournal(4)
  splitPair.events[1].operation = "22222222-2222-4222-8222-000000000009"
  assert.ok(analyzeTimeline(splitPair).issues.some(i => i.code === "incomplete_pair"))

  // Unavailable read sample ("before") has VALID structure yet INSUFFICIENT observation evidence.
  const before = TIMELINE_SAMPLES.find(s => s.id === "before").journal
  const beforeCheck = runReadOnlyRecheck(before, "interrupted")
  assert.equal(beforeCheck.structureStatus, "valid")
  assert.equal(beforeCheck.evidenceStatus, "insufficient")
  assert.equal(beforeCheck.checksumVerified, false)
  assert.equal(beforeCheck.ok, false)
  assert.match(beforeCheck.checksumNote, /Structure only · checksum not verified/)

  // Gap + duplicate + out-of-order + sparse interval counting without iterating 1..maxSeq.
  const sparse = {
    schema: "ww.journal.v1",
    stream: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
    head: 5_000_000_000,
    asOfUs: 1798440000000000,
    checksum: "",
    events: [
      { seq: 1, operation: "11111111-1111-4111-8111-000000000001", stage: 1, kind: "proposal.created", occurredUs: 1000, deadlineUs: 2000, window: "", changes: -1, reason: "" },
      { seq: 5_000_000_000, operation: "11111111-1111-4111-8111-000000000001", stage: 2, kind: "policy.review_required", occurredUs: 1001, deadlineUs: 0, window: "", changes: -1, reason: "" },
    ],
  }
  const tSparse0 = performance.now()
  const sparseAn = analyzeTimeline(sparse)
  const sparseMs = performance.now() - tSparse0
  assert.equal(sparseAn.coverage, "gap")
  assert.equal(sparseAn.missingSeqTotal, 4_999_999_998)
  assert.equal(sparseAn.missingSeqs.length, 12)
  assert.ok(sparseMs < 100, `sparse gap took too long: ${sparseMs}ms`)

  // Duplicate + out-of-order.
  const dup = buildSyntheticJournal(4)
  dup.events.push({ ...dup.events[2] })
  dup.events.push({ ...dup.events[0] })
  const dupAn = analyzeTimeline(dup)
  assert.equal(dupAn.structureStatus, "invalid")
  assert.equal(dupAn.duplicateCount, 2)
  assert.ok(dupAn.coverageReasons.includes("out_of_order"))

  // Joint deep-link validation (stream + op + seq).
  const masked = TIMELINE_SAMPLES.find(s => s.id === "masked-internal").journal
  assert.equal(resolveDeepLink(parseDeepLink("#stream=9f71af46-8037-4c67-80eb-e906cd44cc89&op=fca7c0c3-9e9a-47b0-9c1f-4237959fb832&seq=6"), masked).ok, false)
  assert.equal(resolveDeepLink(parseDeepLink("#stream=9f71af46-8037-4c67-80eb-e906cd44cc89&op=61b507f7-4caf-434d-b7c1-5522c798e18e&seq=6"), masked).ok, true)
  assert.equal(resolveDeepLink(parseDeepLink("#seq=0"), masked).ok, false)
  assert.equal(resolveDeepLink(parseDeepLink("#stream=bad<>&seq=1"), masked).ok, false)
  assert.match(resolveDeepLink(parseDeepLink("#seq=1"), dup).message, /Ambiguous link/)
  const link = formatDeepLink({ stream: "s-1", operation: "op-1", seq: 6 })
  assert.deepEqual(parseDeepLink(link), { stream: "s-1", operation: "op-1", seq: 6, invalidParams: [] })

  // Virtualization bounds for 0 and 10,000 rows.
  assert.deepEqual(computeWindow(0, 0, 432, 48, 6), { startIndex: 0, endIndex: 0, topSpacerPx: 0, bottomSpacerPx: 0 })
  const mid = computeWindow(10000, 5000 * 48, 432, 48, 6)
  assert.equal(mid.startIndex, 4994)
  assert.equal(mid.endIndex, 5015)
  assert.ok(mid.endIndex - mid.startIndex <= 30)
  assert.match(explainReason("UNKNOWN", "missing_visibility", "accepted"), /tool reported accepted.*withheld/i)
})

test("built-in exported timeline fixtures agree with bin/ww replay without relying on untracked artifacts", () => {
  const cli = new URL("../../bin/ww", import.meta.url).pathname
  assert.ok(existsSync(cli), "bin/ww must be built before web tests")
  const exported = TIMELINE_SAMPLES.filter(s => s.cliReplayable)
  assert.ok(exported.length >= 4)
  for (const s of exported) {
    const out = execFileSync(cli, ["replay"], { input: JSON.stringify(s.journal), encoding: "utf8" })
    const parsed = JSON.parse(out)
    assert.equal(parsed.mode, "replay", s.id)
    const recheck = runReadOnlyRecheck(s.journal, s.reportedReply)
    assert.equal(recheck.structureStatus, "valid", s.id)
  }
  const nonReplayable = TIMELINE_SAMPLES.filter(s => !s.cliReplayable)
  assert.ok(nonReplayable.length >= 2)
  for (const s of nonReplayable) {
    assert.throws(() => execFileSync(cli, ["replay"], { input: JSON.stringify(s.journal), stdio: "pipe" }), s.id)
  }
})

test("timeline UI enforces exact deep links, shows honest checksum notice, handles pause/resume and rejects secrets", async t => {
  // Exact negative repro: mismatched operation on masked-internal seq 6 must warn, not claim Opened.
  const badLinkUI = await mountTimeline(t, "#stream=9f71af46-8037-4c67-80eb-e906cd44cc89&op=fca7c0c3-9e9a-47b0-9c1f-4237959fb832&seq=6")
  const badBanner = await badLinkUI.waitFor(() => badLinkUI.doc.querySelector('[data-testid="status-banner"]'), "mismatch banner")
  assert.match(badBanner.textContent, /mismatch/i)
  assert.doesNotMatch(badBanner.textContent, /Opened linked observation/)

  // Positive control: matching stream + op + seq opens exact verdict.UNKNOWN.
  const ui = await mountTimeline(t, "#stream=9f71af46-8037-4c67-80eb-e906cd44cc89&op=61b507f7-4caf-434d-b7c1-5522c798e18e&seq=6")
  assert.match(ui.doc.querySelector("#predicate-title").textContent, /verdict\.UNKNOWN/)
  assert.match(ui.doc.querySelector('[data-testid="checksum-status"]').textContent, /Structure only · checksum not verified/)
  assert.match(ui.doc.querySelector('[data-testid="predicate-explanation"]').textContent, /Even though the tool reported accepted.*visibility was withheld/i)

  // Missing deep link reports explicit warning.
  ui.dom.window.location.hash = "#stream=9f71af46-8037-4c67-80eb-e906cd44cc89&seq=999"
  ui.dom.window.dispatchEvent(new ui.dom.window.HashChangeEvent("hashchange"))
  await ui.waitFor(() => ui.doc.querySelector('[data-testid="status-banner"]')?.textContent.includes("seq 999 was not found"), "missing deep link warning")

  // Keyboard navigation Home -> ArrowDown -> End.
  const viewport = ui.doc.querySelector(".viewport")
  viewport.dispatchEvent(new ui.dom.window.KeyboardEvent("keydown", { key: "Home", bubbles: true }))
  await ui.waitFor(() => ui.doc.querySelector("#predicate-title").textContent === "proposal.created", "Home moved to seq 1")
  viewport.dispatchEvent(new ui.dom.window.KeyboardEvent("keydown", { key: "ArrowDown", bubbles: true }))
  await ui.waitFor(() => ui.doc.querySelector("#predicate-title").textContent === "policy.review_required", "ArrowDown moved to seq 2")
  viewport.dispatchEvent(new ui.dom.window.KeyboardEvent("keydown", { key: "End", bubbles: true }))
  await ui.waitFor(() => ui.doc.querySelector("#predicate-title").textContent === "verdict.UNKNOWN", "End moved to seq 6")

  // Pause buffers incoming synthetic events without moving active selection or row count.
  const pauseBtn = [...ui.doc.querySelectorAll(".toolbar button")].find(b => b.textContent === "Pause updates")
  pauseBtn.click()
  await ui.waitFor(() => pauseBtn.getAttribute("aria-pressed") === "true", "paused")
  const queueBtn = [...ui.doc.querySelectorAll(".toolbar button")].find(b => b.textContent === "Queue sample event")
  queueBtn.click()
  queueBtn.click()
  await ui.waitFor(() => ui.doc.querySelector('[data-testid="pending-badge"]')?.textContent === "2 buffered", "2 buffered")
  assert.equal(ui.doc.querySelector('[data-testid="row-count"]').textContent, "6 / 6")
  assert.equal(ui.doc.querySelector("#predicate-title").textContent, "verdict.UNKNOWN")

  // Resume flushes buffered events and marks checksum stale/missing.
  pauseBtn.click()
  await ui.waitFor(() => ui.doc.querySelector('[data-testid="row-count"]').textContent === "8 / 8", "flushed to 8")
  assert.equal(ui.doc.querySelector('[data-testid="pending-badge"]'), null)
  assert.match(ui.doc.querySelector('[data-testid="checksum-status"]').textContent, /Missing · not verified/)

  // Search no-results state and Clear filters.
  const search = ui.doc.querySelector("#timeline-search")
  ui.setValue(search, "nonexistent-needle-xyz")
  await ui.waitFor(() => ui.doc.querySelector('[data-testid="no-results"]'), "no-results state")
  ui.doc.querySelector('[data-testid="no-results"] button').click()
  await ui.waitFor(() => ui.doc.querySelector('[data-testid="row-count"]').textContent === "8 / 8", "filters cleared")

  // Switch to partial-gap sample and verify coverage warning + read-only recheck.
  const sel = ui.doc.querySelector("#sample-select")
  ui.setValue(sel, "partial-gap")
  await ui.waitFor(() => ui.doc.querySelector('[data-testid="coverage-warning"]'), "partial coverage alert")
  const recheckBtn = [...ui.doc.querySelectorAll(".toolbar button")].find(b => b.textContent === "Read-only recheck")
  recheckBtn.click()
  await ui.waitFor(() => ui.doc.querySelector('[data-testid="recheck-panel"]'), "recheck panel")
  assert.match(ui.doc.querySelector('[data-testid="recheck-panel"]').textContent, /sequence_gap/)
  assert.match(ui.doc.querySelector('[data-testid="recheck-panel"]').textContent, /incomplete_pair/)
  assert.match(ui.doc.querySelector('[data-testid="recheck-panel"]').textContent, /INVALID/)

  // Reject unredacted JSON import without echoing secret value.
  const loadBtn = [...ui.doc.querySelectorAll(".toolbar button")].find(b => b.textContent === "Load JSON")
  loadBtn.click()
  await ui.waitFor(() => ui.doc.querySelector('[data-testid="import-panel"]'), "import panel")
  ui.setValue(ui.doc.querySelector('[data-testid="import-panel"] textarea'), JSON.stringify({
    schema: "ww.journal.v1", stream: "s-1", head: 1, asOfUs: 0, checksum: "",
    events: [{ seq: 1, operation: "op-1", stage: 1, kind: "proposal.created", token: "SUPER_SECRET_TOK" }],
  }))
  ui.doc.querySelector('[data-testid="import-panel"]').dispatchEvent(new ui.dom.window.Event("submit", { bubbles: true, cancelable: true }))
  await ui.waitFor(() => ui.doc.querySelector('[data-testid="status-banner"]')?.textContent.includes('unredacted field "token"'), "rejected unredacted import")
  assert.doesNotMatch(ui.doc.body.textContent, /SUPER_SECRET_TOK/)
})

test("timeline replays 10,000 synthetic rows offline with virtualized DOM (frontend-only perf)", async t => {
  const rawObj = buildSyntheticJournal(10000)
  const rawJSON = JSON.stringify(rawObj)

  const t0 = performance.now()
  const parsed = parseJournalExport(rawJSON)
  const t1 = performance.now()
  assert.equal(parsed.ok, true)
  const analyzed = analyzeTimeline(parsed.journal)
  const t2 = performance.now()
  const filtered = filterTimelineEvents(analyzed.indexedEvents, { ...EMPTY_FILTER, query: "missing_visibility" })
  const t3 = performance.now()
  const recheck = runReadOnlyRecheck(parsed.journal, "accepted")
  const t4 = performance.now()

  assert.equal(analyzed.observedCount, 10000)
  assert.equal(analyzed.replayCapExceeded, true)
  assert.equal(recheck.structureStatus, "valid")
  assert.equal(recheck.evidenceStatus, "insufficient") // every 5th op uses missing_visibility UNKNOWN
  assert.ok(filtered.length > 300)

  const ui = await mountTimeline(t)
  const loadBtn = [...ui.doc.querySelectorAll(".toolbar button")].find(b => b.textContent === "Load JSON")
  loadBtn.click()
  await ui.waitFor(() => ui.doc.querySelector('[data-testid="import-panel"]'), "import panel")
  ui.setValue(ui.doc.querySelector('[data-testid="import-panel"] textarea'), rawJSON)
  ui.doc.querySelector('[data-testid="import-panel"]').dispatchEvent(new ui.dom.window.Event("submit", { bubbles: true, cancelable: true }))
  await ui.waitFor(() => ui.doc.querySelector('[data-testid="row-count"]')?.textContent === "10000 / 10000", "10,000 rows loaded", 200)

  const domRows = ui.doc.querySelectorAll(".row-btn").length
  assert.ok(domRows > 0 && domRows <= 30, `expected virtualized DOM rows <= 30, got ${domRows}`)

  const search = ui.doc.querySelector("#timeline-search")
  const opTarget = "11111111-1111-4111-8111-000000000500"
  ui.setValue(search, opTarget)
  await ui.waitFor(() => ui.doc.querySelector('[data-testid="row-count"]')?.textContent === "6 / 10000", "filtered to 6 rows")

  t.diagnostic(`10k synthetic perf (Node jsdom): parse=${(t1 - t0).toFixed(1)}ms analyze=${(t2 - t1).toFixed(1)}ms filter=${(t3 - t2).toFixed(1)}ms recheck=${(t4 - t3).toFixed(1)}ms domRows=${domRows}/10000`)
})
