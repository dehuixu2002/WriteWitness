import { test } from "node:test"
import assert from "node:assert/strict"
import { readFile } from "node:fs/promises"
import { setTimeout as wait } from "node:timers/promises"
import { JSDOM } from "jsdom"

const OP1 = "11111111-1111-4111-8111-111111111111"
const OP2 = "22222222-2222-4222-8222-222222222222"
const OP3 = "33333333-3333-4333-8333-333333333333"
const OP4 = "44444444-4444-4444-8444-444444444444"
const OP5 = "55555555-5555-4555-8555-555555555555"

function makeBackend() {
  const ops = new Map([
    [OP1, {
      operation: OP1, version: 1, state: "PENDING", disposition: "",
      task: "slot-a", slot: "one", ticket: "T-42", visibility: "internal", body: "Checked ",
      expiresAt: "2026-12-28T05:00:00Z", activePolicy: 7,
    }],
    [OP2, {
      operation: OP2, version: 1, state: "PENDING", disposition: "",
      task: "slot-b", slot: "one", ticket: "T-42", visibility: "internal", body: "Checked",
      expiresAt: "2026-12-28T05:00:00Z", activePolicy: 7,
    }],
    [OP3, {
      operation: OP3, version: 1, state: "EXPIRED", disposition: "",
      task: "slot-c", slot: "one", ticket: "T-42", visibility: "internal", body: "OldNote",
      expiresAt: "2026-12-27T01:00:00Z", activePolicy: 7,
    }],
    [OP4, {
      operation: OP4, version: 2, state: "DENIED", disposition: "",
      task: "slot-d", slot: "one", ticket: "T-99", visibility: "public", body: "Bad",
      expiresAt: "2026-12-28T05:00:00Z", activePolicy: 7,
    }],
    [OP5, {
      operation: OP5, version: 5, state: "UNKNOWN", disposition: "required",
      task: "slot-e", slot: "one", ticket: "T-42", visibility: "internal", body: "Unclear",
      expiresAt: "2026-12-28T05:00:00Z", activePolicy: 7,
    }],
  ])
  const enrollments = new Map([
    ["tok-a", { operator: "alice", workspace: "demo" }],
    ["tok-b", { operator: "bob", workspace: "demo" }],
  ])
  const sessions = new Map()
  let postDecisions = 0
  let dropNextDecision = false
  let forceUnavailable = ""

  const detailOf = op => ({
    operation: op.operation,
    version: op.version,
    state: op.state,
    disposition: op.disposition || undefined,
    sessionExpires: "2026-12-28T05:00:00Z",
    taskExpires: op.expiresAt,
    activePolicy: op.activePolicy,
    enrollment: {
      workspace: "demo", subject: "alice", role: "assistant", run: "ww13-demo",
      task: op.task, slot: op.slot, route: "ticket.add_note", toolRevision: "note.v1",
      verifier: "verifier.v1", targetVersion: 7, policyEpoch: 7, expiresAt: 1798434000,
    },
    ticket: op.ticket,
    visibility: op.visibility,
    body: op.body,
    bodyQuoted: JSON.stringify(op.body),
    bodyBytes: Buffer.byteLength(op.body, "utf8"),
  })

  const jsonRes = (status, body, extra = {}) =>
    new Response(JSON.stringify(body), {
      status,
      headers: { "Content-Type": "application/json", ...extra },
    })

  function client(label) {
    let sessionId = ""
    const fetchImpl = async (url, init = {}) => {
      const path = String(url)
      const method = (init.method || "GET").toUpperCase()
      const headers = new Headers(init.headers || {})

      if (path === "/api/v1/session" && method === "POST") {
        const { token } = JSON.parse(String(init.body || "{}"))
        const en = enrollments.get(token)
        if (!en) return jsonRes(401, { error: "unauthorized" })
        enrollments.delete(token)
        sessionId = `sess-${label}`
        const csrf = `csrf-${label}`
        sessions.set(sessionId, { ...en, csrf })
        return jsonRes(201, { csrfToken: csrf, operator: en.operator, workspace: en.workspace, expiresAt: "2026-12-28T05:00:00Z" })
      }
      const sess = sessions.get(sessionId)
      if (!sess) return jsonRes(401, { error: "unauthorized" })

      if (path === "/api/v1/session" && method === "DELETE") {
        if (headers.get("X-CSRF-Token") !== sess.csrf) return jsonRes(403, { error: "invalid_csrf" })
        sessions.delete(sessionId)
        sessionId = ""
        return new Response(null, { status: 204 })
      }
      if (path === "/api/v1/runs/ww13-demo/snapshot" && method === "GET") {
        const items = [...ops.values()].map(o => ({
          operation: o.operation, version: o.version, state: o.state,
          disposition: o.disposition || undefined, task: o.task, slot: o.slot,
          expiresAt: o.expiresAt, activePolicy: o.activePolicy,
        }))
        return jsonRes(200, {
          run: "ww13-demo", workspace: "demo", stream: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", watermark: 12,
          totalCount: items.length, limit: 64, complete: true,
          sessionExpires: "2026-12-28T05:00:00Z", items,
        })
      }
      const opMatch = path.match(/^\/api\/v1\/operations\/([^/]+)$/)
      if (opMatch && method === "GET") {
        const h = decodeURIComponent(opMatch[1])
        if (h === forceUnavailable || !ops.has(h)) return jsonRes(404, { error: "unavailable" })
        const op = ops.get(h)
        return jsonRes(200, detailOf(op), { ETag: `"${op.version}"` })
      }
      const decMatch = path.match(/^\/api\/v1\/operations\/([^/]+)\/decision$/)
      if (decMatch && method === "POST") {
        if (headers.get("X-CSRF-Token") !== sess.csrf) return jsonRes(403, { error: "invalid_csrf" })
        postDecisions++
        const h = decodeURIComponent(decMatch[1])
        const op = ops.get(h)
        if (!op) return jsonRes(404, { error: "unavailable" })
        if (headers.get("If-Match") !== `"${op.version}"` || op.state !== "PENDING") {
          return jsonRes(412, { error: "stale" })
        }
        const { action } = JSON.parse(String(init.body || "{}"))
        op.version = 2
        op.state = action === "approve" ? "APPROVED" : "DENIED"
        if (dropNextDecision) {
          dropNextDecision = false
          throw new TypeError("simulated dropped response after commit")
        }
        return jsonRes(200, { operation: h, version: op.version, state: op.state }, { ETag: `"${op.version}"` })
      }
      const ackMatch = path.match(/^\/api\/v1\/operations\/([^/]+)\/acknowledgement$/)
      if (ackMatch && method === "POST") {
        if (headers.get("X-CSRF-Token") !== sess.csrf) return jsonRes(403, { error: "invalid_csrf" })
        const h = decodeURIComponent(ackMatch[1])
        const op = ops.get(h)
        if (!op) return jsonRes(404, { error: "unavailable" })
        if (headers.get("If-Match") !== `"${op.version}"` || op.disposition !== "required") {
          return jsonRes(412, { error: "stale" })
        }
        op.version++
        op.disposition = "acknowledged"
        return jsonRes(200, { operation: h, version: op.version, state: "UNKNOWN", disposition: "acknowledged" }, { ETag: `"${op.version}"` })
      }
      return jsonRes(404, { error: "not_found" })
    }
    return { fetchImpl, revoke: () => sessions.delete(sessionId) }
  }

  return {
    ops,
    client,
    stats: () => ({ postDecisions }),
    dropNext: () => { dropNextDecision = true },
    setUnavailable: h => { forceUnavailable = h },
  }
}

async function mount(t, html, fetchImpl) {
  const dom = new JSDOM(html, {
    url: "http://127.0.0.1:8080/operator.html",
    runScripts: "outside-only",
  })
  t.after(() => dom.window.close())
  dom.window.fetch = fetchImpl
  // Avoid React act noise from missing Request/Response globals in older jsdom contexts.
  const script = dom.window.document.querySelector("script[type=module]")
  dom.window.eval(script.textContent)
  const doc = dom.window.document
  const waitFor = async (fn, label, maxTries = 60) => {
    for (let i = 0; i < maxTries; i++) {
      const val = fn()
      if (val) return val
      await wait(10)
    }
    throw new Error("Timed out waiting for " + label)
  }
  const setInput = (el, value) => {
    const setter = Object.getOwnPropertyDescriptor(dom.window.HTMLInputElement.prototype, "value").set
    setter.call(el, value)
    el.dispatchEvent(new dom.window.Event("input", { bubbles: true }))
  }
  const click = async el => {
    el.click()
    await wait(25)
  }
  const signIn = async token => {
    const tokEl = await waitFor(() => doc.querySelector("#enrollment-token"), "token input")
    setInput(tokEl, token)
    const form = doc.querySelector("form")
    form.dispatchEvent(new dom.window.Event("submit", { bubbles: true, cancelable: true }))
    await waitFor(() => doc.querySelector(".queue-list button"), "queue items")
    await waitFor(() => doc.querySelector('[data-testid="note-body"]'), "detail body")
  }
  return { dom, doc, waitFor, click, signIn }
}

test("offline report and operator bundles stay cleanly separated", async () => {
  const reportHtml = await readFile(new URL("../dist/index.html", import.meta.url), "utf8")
  const opHtml = await readFile(new URL("../dist-operator/operator.html", import.meta.url), "utf8")
  assert.doesNotMatch(reportHtml, /\/api\/v1\/|\/events|Last-Event-ID|ww_session|csrfToken|enrollment-token/)
  assert.doesNotMatch(opHtml, /ww_secret_sentinel|tok-a|csrf-a|Reviewed/)
  const dom = new JSDOM(opHtml, { runScripts: "outside-only" })
  try {
    assert.equal(dom.window.document.querySelectorAll("script[src], link[href], img[src]").length, 0)
  } finally {
    dom.window.close()
  }
})

test("two browser contexts compete safely, lost reply verifies via GET, keyboard and mobile states work", async t => {
  const html = await readFile(new URL("../dist-operator/operator.html", import.meta.url), "utf8")
  const backend = makeBackend()
  const cA = backend.client("a")
  const cB = backend.client("b")
  const a = await mount(t, html, cA.fetchImpl)
  const b = await mount(t, html, cB.fetchImpl)

  await a.signIn("tok-a")
  await b.signIn("tok-b")

  // Trailing whitespace is surfaced explicitly alongside exact body and byte count.
  assert.equal(a.doc.querySelector('[data-testid="note-body"]').textContent, "Checked ")
  assert.match(a.doc.querySelector(".note-box").textContent, /Checked·/)
  assert.match(a.doc.querySelector(".note-box").textContent, /8 bytes/)
  assert.equal(a.dom.window.localStorage.length, 0)
  assert.equal(a.dom.window.sessionStorage.length, 0)

  // Both contexts hold v1. A approves; B submits stale reject and sees 412 refresh to APPROVED v2.
  const approveA = [...a.doc.querySelectorAll(".actions button")].find(el => el.textContent.includes("Approve"))
  await a.click(approveA)
  await a.waitFor(() => a.doc.querySelector(".detail-head").textContent.includes("APPROVED"), "A approved")
  assert.equal(a.doc.querySelectorAll(".actions button").length, 0)

  const rejectB = [...b.doc.querySelectorAll(".actions button")].find(el => el.textContent.includes("Reject"))
  await b.click(rejectB)
  await b.waitFor(() => b.doc.querySelector('[data-testid="status-banner"]')?.textContent.includes("changed in another session"), "B stale alert")
  assert.match(b.doc.querySelector(".detail-head").textContent, /APPROVED/)
  assert.equal(backend.ops.get(OP1).state, "APPROVED")

  // Failed response after saved approval: NEVER resend POST, recover via GET.
  const beforePosts = backend.stats().postDecisions
  await a.click(a.doc.querySelectorAll(".queue-list button")[1])
  await a.waitFor(() => a.doc.querySelector('[data-testid="note-body"]')?.textContent === "Checked", "OP2 loaded")
  backend.dropNext()
  const approveOp2 = [...a.doc.querySelectorAll(".actions button")].find(el => el.textContent.includes("Approve"))
  await a.click(approveOp2)
  await a.waitFor(() => a.doc.querySelector('[data-testid="status-banner"]')?.textContent.includes("No retry was sent"), "verified after drop")
  assert.equal(backend.stats().postDecisions, beforePosts + 1)
  assert.match(a.doc.querySelector(".detail-head").textContent, /APPROVED/)

  // Narrow-screen view toggle + keyboard ArrowDown + Escape focus restoration preserving filter.
  const pendingFilter = [...a.doc.querySelectorAll(".filter-btn")].find(el => el.textContent === "Pending")
  await a.click(pendingFilter)
  assert.equal(pendingFilter.getAttribute("aria-pressed"), "true")
  const allFilter = [...a.doc.querySelectorAll(".filter-btn")].find(el => el.textContent === "All")
  await a.click(allFilter)
  const queueButtons = [...a.doc.querySelectorAll(".queue-list button")]
  queueButtons[0].focus()
  queueButtons[0].dispatchEvent(new a.dom.window.KeyboardEvent("keydown", { key: "ArrowDown", bubbles: true }))
  await a.waitFor(() => a.doc.activeElement === queueButtons[1], "ArrowDown focus")
  await a.click(queueButtons[2])
  await a.waitFor(() => a.doc.querySelector(".console").getAttribute("data-mobile-view") === "detail", "detail view")
  assert.match(a.doc.querySelector(".detail-head").textContent, /EXPIRED/)
  assert.equal(a.doc.querySelectorAll(".actions button").length, 0)
  a.doc.querySelector(".detail").dispatchEvent(new a.dom.window.KeyboardEvent("keydown", { key: "Escape", bubbles: true }))
  await a.waitFor(() => a.doc.querySelector(".console").getAttribute("data-mobile-view") === "queue", "queue view")
  assert.equal(a.doc.activeElement, queueButtons[2])
  assert.equal(allFilter.getAttribute("aria-pressed"), "true")

  // Denied card is immutable; review-required card acknowledges once while preserving UNKNOWN.
  await a.click(queueButtons[3])
  await a.waitFor(() => a.doc.querySelector(".detail-head").textContent.includes("DENIED"), "denied card")
  assert.equal(a.doc.querySelectorAll(".actions button").length, 0)

  await a.click(queueButtons[4])
  await a.waitFor(() => a.doc.querySelector(".detail-head").textContent.includes("REVIEW REQUIRED"), "review required")
  const ackBtn = [...a.doc.querySelectorAll(".actions button")].find(el => el.textContent.includes("Acknowledge"))
  await a.click(ackBtn)
  await a.waitFor(() => a.doc.querySelector(".detail-head").textContent.includes("ACKNOWLEDGED"), "acknowledged")
  assert.match(a.doc.querySelector(".detail-head").textContent, /UNKNOWN/)
  assert.match(a.doc.querySelector(".detail-head").textContent, /v6/)

  // Unavailable (404) hides prior private card content.
  backend.setUnavailable(OP4)
  await a.click(queueButtons[3])
  await a.waitFor(() => a.doc.querySelector("#op-title")?.textContent === "Operation unavailable", "unavailable state")
  assert.equal(a.doc.querySelector('[data-testid="note-body"]'), null)

  // Server-side revocation clears session and private content on next request.
  cB.revoke()
  await b.click(b.doc.querySelectorAll(".queue-list button")[0])
  await b.waitFor(() => b.doc.querySelector("#enrollment-token"), "B revoked sign-in")
  assert.equal(b.doc.querySelector('[data-testid="note-body"]'), null)

  // Explicit sign-out clears A's session and private content.
  const signOut = [...a.doc.querySelectorAll("header button")].find(el => el.textContent === "Sign out")
  await a.click(signOut)
  await a.waitFor(() => a.doc.querySelector("#enrollment-token"), "A signed out")
  assert.equal(a.doc.querySelector('[data-testid="note-body"]'), null)
})

test("switching selection, fetch errors, empty run or refreshed status never posts to a stale card", async t => {
  const html = await readFile(new URL("../dist-operator/operator.html", import.meta.url), "utf8")
  const runCases = [
    { name: "slow-detail-B", mode: "slow" },
    { name: "detail-B-503", mode: "error503" },
    { name: "empty-run", mode: "emptyRun" },
    { name: "refreshed-denied-A", mode: "deniedA" },
  ]
  for (const tc of runCases) {
    await t.test(tc.name, async st => {
      const backend = makeBackend()
      backend.ops.get(OP1).body = "Reviewed"
      const base = backend.client("a")
      const postsToA = []
      let releaseB
      let blockB = false
      let failB503 = false
      const fetchWrap = async (url, init = {}) => {
        const path = String(url)
        const method = (init.method || "GET").toUpperCase()
        if (method === "POST" && path === `/api/v1/operations/${OP1}/decision`) {
          postsToA.push(init.body)
        }
        if (method === "GET" && path === `/api/v1/operations/${OP2}` && blockB) {
          await new Promise(resolve => { releaseB = resolve })
        }
        if (method === "GET" && path === `/api/v1/operations/${OP2}` && failB503) {
          return new Response(JSON.stringify({ error: "store_error" }), {
            status: 503,
            headers: { "Content-Type": "application/json" },
          })
        }
        if (method === "GET" && path === "/api/v1/runs/ww13-empty/snapshot") {
          return new Response(JSON.stringify({
            run: "ww13-empty", workspace: "demo", stream: "", watermark: 0,
            totalCount: 0, limit: 64, complete: true,
            sessionExpires: "2026-12-28T05:00:00Z", items: [],
          }), { status: 200, headers: { "Content-Type": "application/json" } })
        }
        return base.fetchImpl(url, init)
      }
      const ui = await mount(st, html, fetchWrap)
      await ui.signIn("tok-a")
      assert.equal(ui.doc.querySelector('[data-testid="note-body"]').textContent, "Reviewed")

      const approveBtn = () => [...ui.doc.querySelectorAll(".actions button")].find(el => el.textContent.includes("Approve"))
      if (tc.mode === "slow") {
        blockB = true
        ui.doc.querySelectorAll(".queue-list button")[1].click()
        await wait(20)
        approveBtn()?.click()
        await wait(20)
        releaseB?.()
        await wait(30)
      } else if (tc.mode === "error503") {
        failB503 = true
        await ui.click(ui.doc.querySelectorAll(".queue-list button")[1])
        await wait(20)
        approveBtn()?.click()
        await wait(30)
      } else if (tc.mode === "emptyRun") {
        const runEl = ui.doc.querySelector("#run-filter")
        const setter = Object.getOwnPropertyDescriptor(ui.dom.window.HTMLInputElement.prototype, "value").set
        setter.call(runEl, "ww13-empty")
        runEl.dispatchEvent(new ui.dom.window.Event("input", { bubbles: true }))
        ui.doc.querySelector(".run-form").dispatchEvent(new ui.dom.window.Event("submit", { bubbles: true, cancelable: true }))
        await ui.waitFor(() => ui.doc.querySelector(".empty"), "empty run queue")
        approveBtn()?.click()
        await wait(30)
      } else if (tc.mode === "deniedA") {
        backend.ops.get(OP1).version = 2
        backend.ops.get(OP1).state = "DENIED"
        const refreshBtn = [...ui.doc.querySelectorAll(".run-form button")].find(el => el.textContent === "Refresh")
        await ui.click(refreshBtn)
        await wait(10)
        approveBtn()?.click()
        await wait(30)
      }
      assert.equal(postsToA.length, 0, `${tc.name} sent ${postsToA.length} unexpected POST(s) to OP1`)
    })
  }
})

test("stale-context guard blocks acknowledgement posts and handles snapshot_truncated", async t => {
  const html = await readFile(new URL("../dist-operator/operator.html", import.meta.url), "utf8")
  const backend = makeBackend()
  const base = backend.client("a")
  const ackPosts = []
  let failNextB = false
  let truncateRun = false
  const fetchWrap = async (url, init = {}) => {
    const path = String(url)
    const method = (init.method || "GET").toUpperCase()
    if (method === "POST" && path.endsWith("/acknowledgement")) ackPosts.push(path)
    if (method === "GET" && path === `/api/v1/operations/${OP2}` && failNextB) {
      return new Response(JSON.stringify({ error: "store_error" }), { status: 503, headers: { "Content-Type": "application/json" } })
    }
    if (method === "GET" && path === "/api/v1/runs/ww13-over/snapshot" && truncateRun) {
      return new Response(JSON.stringify({ error: "snapshot_truncated", totalCount: 65, limit: 64, complete: false }), {
        status: 409, headers: { "Content-Type": "application/json" },
      })
    }
    return base.fetchImpl(url, init)
  }
  const ui = await mount(t, html, fetchWrap)
  await ui.signIn("tok-a")
  await ui.click(ui.doc.querySelectorAll(".queue-list button")[4])
  await ui.waitFor(() => ui.doc.querySelector(".detail-head")?.textContent.includes("REVIEW REQUIRED"), "OP5 loaded")
  failNextB = true
  await ui.click(ui.doc.querySelectorAll(".queue-list button")[1])
  await ui.waitFor(() => ui.doc.querySelector("#op-title")?.textContent === "Unable to load operation details", "OP2 error")
  assert.equal(ui.doc.querySelectorAll(".actions button").length, 0)
  assert.equal(ackPosts.length, 0)

  truncateRun = true
  const runEl = ui.doc.querySelector("#run-filter")
  const setter = Object.getOwnPropertyDescriptor(ui.dom.window.HTMLInputElement.prototype, "value").set
  setter.call(runEl, "ww13-over")
  runEl.dispatchEvent(new ui.dom.window.Event("input", { bubbles: true }))
  ui.doc.querySelector(".run-form").dispatchEvent(new ui.dom.window.Event("submit", { bubbles: true, cancelable: true }))
  await ui.waitFor(() => ui.doc.querySelector('[data-testid="status-banner"]')?.textContent.includes("64-item snapshot limit"), "truncated banner")
  assert.equal(ui.doc.querySelectorAll(".queue-list button").length, 0)
  assert.equal(ui.doc.querySelector('[data-testid="note-body"]'), null)
  assert.equal(ackPosts.length, 0)
})

test("live updates backfill on reconnect, reset on expiry and pause on snapshot_truncated", async t => {
  const html = await readFile(new URL("../dist-operator/operator.html", import.meta.url), "utf8")
  const backend = makeBackend()
  const base = backend.client("a")
  const STREAM = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
  const lastIDs = []
  let watermark = 12
  let streamCall = 0
  let postCount = 0
  const enc = new TextEncoder()
  const sseRes = chunks => {
    const body = new ReadableStream({
      start(ctrl) {
        for (const c of chunks) ctrl.enqueue(enc.encode(c))
        ctrl.close()
      },
    })
    return new Response(body, { status: 200, headers: { "Content-Type": "text/event-stream; charset=utf-8" } })
  }
  const fetchWrap = async (url, init = {}) => {
    const path = String(url)
    const method = (init.method || "GET").toUpperCase()
    const headers = new Headers(init.headers || {})
    if (method === "POST" && path.includes("/operations/")) postCount++
    if (method === "GET" && path === "/api/v1/runs/ww13-demo/snapshot") {
      const r = await base.fetchImpl(url, init)
      const data = await r.json()
      data.watermark = watermark
      return new Response(JSON.stringify(data), { status: 200, headers: { "Content-Type": "application/json" } })
    }
    if (method === "GET" && path === "/api/v1/runs/ww13-demo/events") {
      lastIDs.push(headers.get("Last-Event-ID") || "")
      streamCall++
      if (streamCall === 1) {
        watermark = 13
        backend.ops.get(OP1).version = 2
        backend.ops.get(OP1).state = "APPROVED"
        return sseRes([
          `id: ${STREAM}:13\nevent: batch\ndata: ${JSON.stringify({ stream: STREAM, fromSeq: 13, toSeq: 13, events: [{ seq: 13, operation: OP1, stage: 3, kind: "review.approved", occurredUs: 100, window: "", changes: -1, reason: "" }] })}\n\n`,
        ])
      }
      if (streamCall === 2) {
        return sseRes([
          `event: reset\ndata: ${JSON.stringify({ reason: "cursor_expired", stream: STREAM, watermark: 13 })}\n\n`,
        ])
      }
      return sseRes([
        `event: reset\ndata: ${JSON.stringify({ reason: "snapshot_truncated", totalCount: 65, limit: 64 })}\n\n`,
      ])
    }
    return base.fetchImpl(url, init)
  }
  const ui = await mount(t, html, fetchWrap)
  await ui.signIn("tok-a")
  assert.match(ui.doc.querySelector(".watermark").textContent, /seq 12 · paused/)
  assert.equal(streamCall, 0)

  const liveBtn = [...ui.doc.querySelectorAll(".run-form button")].find(el => el.textContent === "Live updates")
  await ui.click(liveBtn)
  await ui.waitFor(() => ui.doc.querySelector('[data-testid="status-banner"]')?.textContent.includes("Live updates paused"), "truncated live pause", 200)
  assert.equal(lastIDs[0], `${STREAM}:12`)
  assert.equal(lastIDs[1], `${STREAM}:13`)
  assert.equal(lastIDs[2], `${STREAM}:13`)
  assert.equal(ui.doc.querySelectorAll(".queue-list button").length, 0)
  assert.equal(ui.doc.querySelector('[data-testid="note-body"]'), null)
  assert.equal(postCount, 0)
})

test("WW-15 convergence: failed snapshot keeps applied Last-Event-ID, disables writes, recovers on reconnect or heartbeat, and ignores late responses", async t => {
  const html = await readFile(new URL("../dist-operator/operator.html", import.meta.url), "utf8")
  const STREAM = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
  const batch13 = JSON.stringify({
    stream: STREAM, fromSeq: 13, toSeq: 13,
    events: [{ seq: 13, operation: OP1, stage: 3, kind: "review.approved", occurredUs: 100, window: "", changes: -1, reason: "" }],
  })
  const sseBody = text => new Response(text, { status: 200, headers: { "Content-Type": "text/event-stream" } })

  for (const mode of ["reconnect", "open-heartbeat"]) {
    await t.test(mode, async st => {
      const backend = makeBackend()
      const base = backend.client("a")
      const ids = []
      let reads = 0
      let appliedSeq = 0
      let posts = 0
      let closeOpen
      const ui = await mount(st, html, async (url, init = {}) => {
        const path = String(url)
        if ((init.method || "GET").toUpperCase() === "POST" && path.includes("/operations/")) posts++
        if (path.endsWith("/snapshot")) {
          reads++
          if (reads === 2) return new Response(JSON.stringify({ error: "store_error" }), { status: 503, headers: { "Content-Type": "application/json" } })
          const d = await (await base.fetchImpl(url, init)).json()
          if (reads >= 3) d.watermark = 13
          appliedSeq = d.watermark
          return Response.json(d)
        }
        if (path.endsWith("/events")) {
          ids.push({ id: new Headers(init.headers).get("Last-Event-ID") || "", appliedAtSend: appliedSeq })
          if (ids.length === 1) {
            backend.ops.get(OP1).version = 2
            backend.ops.get(OP1).state = "APPROVED"
            if (mode === "reconnect") {
              return sseBody(`event: batch\ndata: ${batch13}\n\n`)
            }
            const enc = new TextEncoder()
            const stream = new ReadableStream({
              start(ctrl) {
                ctrl.enqueue(enc.encode(`event: batch\ndata: ${batch13}\n\n`))
                const iv = setInterval(() => {
                  try { ctrl.enqueue(enc.encode(": heartbeat\n\n")) } catch { clearInterval(iv) }
                }, 40)
                closeOpen = () => { clearInterval(iv); try { ctrl.close() } catch {} }
              },
              cancel() { closeOpen?.() },
            })
            return new Response(stream, { status: 200, headers: { "Content-Type": "text/event-stream" } })
          }
          return sseBody(": heartbeat\n\n")
        }
        return base.fetchImpl(url, init)
      })
      st.after(() => closeOpen?.())
      await ui.signIn("tok-a")
      await ui.click([...ui.doc.querySelectorAll(".run-form button")].find(el => el.textContent === "Live updates"))
      await ui.waitFor(() => reads >= 2, "failed snapshot read", 200)
      const enabledDuring503 = [...ui.doc.querySelectorAll(".actions button")].filter(el => !el.disabled)
      assert.equal(enabledDuring503.length, 0, "stale card buttons must be disabled while pending sync")
      await ui.waitFor(() => ui.doc.querySelector(".watermark")?.textContent.includes("seq 13"), "converged to seq 13", 250)
      assert.ok(ids.every(entry => entry.id === `${STREAM}:${entry.appliedAtSend}`), `Last-Event-ID jumped ahead of applied snapshot: ${JSON.stringify(ids)}`)
      if (mode === "open-heartbeat") assert.equal(ids.length, 1, "open heartbeat stream must recover without disconnecting")
      assert.equal(posts, 0)
    })
  }

  await t.test("persistent-503-pauses-then-manual-refresh", async st => {
    const backend = makeBackend()
    const base = backend.client("a")
    let reads = 0
    let recover = false
    let posts = 0
    const ui = await mount(st, html, async (url, init = {}) => {
      const path = String(url)
      if ((init.method || "GET").toUpperCase() === "POST" && path.includes("/operations/")) posts++
      if (path.endsWith("/snapshot")) {
        reads++
        if (reads >= 2 && !recover) return new Response(JSON.stringify({ error: "store_error" }), { status: 503, headers: { "Content-Type": "application/json" } })
        const d = await (await base.fetchImpl(url, init)).json()
        if (recover) d.watermark = 13
        return Response.json(d)
      }
      if (path.endsWith("/events")) {
        backend.ops.get(OP1).version = 2
        backend.ops.get(OP1).state = "APPROVED"
        return sseBody(`event: batch\ndata: ${batch13}\n\n`)
      }
      return base.fetchImpl(url, init)
    })
    await ui.signIn("tok-a")
    await ui.click([...ui.doc.querySelectorAll(".run-form button")].find(el => el.textContent === "Live updates"))
    await ui.waitFor(() => ui.doc.querySelector(".watermark")?.textContent.includes("sync_failed"), "sync_failed state", 400)
    assert.equal([...ui.doc.querySelectorAll(".actions button")].filter(el => !el.disabled).length, 0)
    assert.match(ui.doc.querySelector('[data-testid="status-banner"]').textContent, /Unable to synchronize/)
    recover = true
    await ui.click([...ui.doc.querySelectorAll(".run-form button")].find(el => el.textContent === "Refresh"))
    await ui.waitFor(() => ui.doc.querySelector(".watermark")?.textContent.includes("seq 13"), "manual refresh recovered", 200)
    assert.equal(posts, 0)
  })

  await t.test("late-snapshot-after-truncation-cannot-resurrect-ui", async st => {
    const backend = makeBackend()
    const base = backend.client("a")
    let reads = 0
    let release
    const hold = new Promise(resolve => { release = resolve })
    let posts = 0
    const ui = await mount(st, html, async (url, init = {}) => {
      const path = String(url)
      if ((init.method || "GET").toUpperCase() === "POST" && path.includes("/operations/")) posts++
      if (path.endsWith("/snapshot")) {
        reads++
        const d = await (await base.fetchImpl(url, init)).json()
        if (reads > 1) { d.watermark = 13; await hold }
        return Response.json(d)
      }
      if (path.endsWith("/events")) {
        backend.ops.get(OP1).version = 2
        backend.ops.get(OP1).state = "APPROVED"
        return sseBody(`event: batch\ndata: ${batch13}\n\nevent: reset\ndata: {"reason":"snapshot_truncated","totalCount":65,"limit":64}\n\n`)
      }
      return base.fetchImpl(url, init)
    })
    await ui.signIn("tok-a")
    await ui.click([...ui.doc.querySelectorAll(".run-form button")].find(el => el.textContent === "Live updates"))
    await ui.waitFor(() => ui.doc.querySelector(".queue-list button") == null, "cleared on truncation", 200)
    release()
    await wait(80)
    assert.equal(ui.doc.querySelectorAll(".queue-list button").length, 0)
    assert.equal(ui.doc.querySelector('[data-testid="note-body"]'), null)
    assert.match(ui.doc.querySelector('[data-testid="status-banner"]').textContent, /64-item snapshot limit/)
    assert.equal(posts, 0)
  })

  await t.test("late-401-from-old-stream-does-not-clear-new-session", async st => {
    const backend = makeBackend()
    const baseA = backend.client("a")
    const baseB = backend.client("b")
    let activeBase = baseA
    let releaseOld401
    const old401Hold = new Promise(resolve => { releaseOld401 = resolve })
    let streamCalls = 0
    const ui = await mount(st, html, async (url, init = {}) => {
      const path = String(url)
      if (path.endsWith("/events")) {
        streamCalls++
        if (streamCalls === 1) {
          // Intentionally ignore AbortSignal to verify epoch gating blocks stale 401.
          await old401Hold
          return new Response(JSON.stringify({ error: "unauthorized" }), { status: 401, headers: { "Content-Type": "application/json" } })
        }
        return sseBody(": heartbeat\n\n")
      }
      return activeBase.fetchImpl(url, init)
    })
    await ui.signIn("tok-a")
    await ui.click([...ui.doc.querySelectorAll(".run-form button")].find(el => el.textContent === "Live updates"))
    await ui.waitFor(() => streamCalls === 1, "first stream opened")
    await ui.click([...ui.doc.querySelectorAll("header button")].find(el => el.textContent === "Sign out"))
    await ui.waitFor(() => ui.doc.querySelector("#enrollment-token"), "signed out")
    activeBase = baseB
    await ui.signIn("tok-b")
    releaseOld401()
    await wait(60)
    assert.equal(ui.doc.querySelector("#enrollment-token"), null, "stale 401 must not log out new session")
    assert.equal(ui.doc.querySelectorAll(".queue-list button").length, 5)
  })

  await t.test("burst-coalesces-snapshots-and-429-retry-after-stops-on-pause", async st => {
    const backend = makeBackend()
    const base = backend.client("a")
    let snapReads = 0
    let releaseSnap
    const holdSnap = new Promise(resolve => { releaseSnap = resolve })
    let streamCalls = 0
    const batch14 = JSON.stringify({
      stream: STREAM, fromSeq: 14, toSeq: 14,
      events: [{ seq: 14, operation: OP1, stage: 4, kind: "dispatch.claimed", occurredUs: 110, window: "", changes: -1, reason: "" }],
    })
    const ui = await mount(st, html, async (url, init = {}) => {
      const path = String(url)
      if (path.endsWith("/snapshot")) {
        snapReads++
        const d = await (await base.fetchImpl(url, init)).json()
        if (snapReads === 2) {
          await holdSnap
          d.watermark = 13
        } else if (snapReads >= 3) {
          d.watermark = 14
        }
        return Response.json(d)
      }
      if (path.endsWith("/events")) {
        streamCalls++
        if (streamCalls === 1) {
          const enc = new TextEncoder()
          const s = new ReadableStream({
            start(ctrl) {
              ctrl.enqueue(enc.encode(`event: batch\ndata: ${batch13}\n\n`))
              setTimeout(() => {
                try { ctrl.enqueue(enc.encode(`event: batch\ndata: ${batch14}\n\n`)) } catch {}
              }, 20)
            },
          })
          return new Response(s, { status: 200, headers: { "Content-Type": "text/event-stream" } })
        }
        return new Response(JSON.stringify({ error: "too_many_streams" }), {
          status: 429,
          headers: { "Content-Type": "application/json", "Retry-After": "10" },
        })
      }
      return base.fetchImpl(url, init)
    })
    await ui.signIn("tok-a")
    await ui.click([...ui.doc.querySelectorAll(".run-form button")].find(el => el.textContent === "Live updates"))
    await ui.waitFor(() => snapReads === 2, "first refresh in flight", 150)
    await wait(50)
    // While snapReads===2 is hung, batch14 arrived and MUST coalesce instead of issuing a concurrent read.
    assert.equal(snapReads, 2)
    releaseSnap()
    await ui.waitFor(() => ui.doc.querySelector(".watermark")?.textContent.includes("seq 14"), "caught up to seq 14", 200)
    assert.equal(snapReads, 3)

    // Toggle Pause -> Live updates to hit 429 with Retry-After: 10, then Pause to cancel retry timer.
    await ui.click([...ui.doc.querySelectorAll(".run-form button")].find(el => el.textContent === "Pause live"))
    await ui.click([...ui.doc.querySelectorAll(".run-form button")].find(el => el.textContent === "Live updates"))
    await ui.waitFor(() => streamCalls === 2, "429 stream attempt", 150)
    await ui.click([...ui.doc.querySelectorAll(".run-form button")].find(el => el.textContent === "Pause live"))
    await wait(120)
    assert.equal(streamCalls, 2, "paused stream must not reconnect during Retry-After backoff")
  })
})
