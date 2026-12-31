#!/usr/bin/env node
// Standalone dual-context Chromium E2E test for WW-18 (automated browser test, NOT human UX testing).
// Uses an isolated ephemeral --user-data-dir and Target.createBrowserContext (never touches any
// existing user browser profile or DevToolsActivePort). Zero screenshots, videos, or traces are saved
// so enrollment tokens cannot leak into artifacts. Zero extra npm dependencies (uses Node native WebSocket CDP).

import { diagnostic } from "./demo-diagnostic.mjs"
import { randomBytes } from "node:crypto"
import assert from "node:assert/strict"
import { execFileSync, spawn, spawnSync } from "node:child_process"
import fs from "node:fs"
import net from "node:net"
import os from "node:os"
import path from "node:path"

const root = path.resolve(path.dirname(new URL(import.meta.url).pathname), "..")
const launcher = path.join(root, "scripts", "demo-lab.sh")
const requireChromium = process.argv.includes("--require-chromium")
const summaryPath = process.env.WW_CHROMIUM_SUMMARY || ""

function findChromium() {
  const explicit = process.env.WW_CHROMIUM_BIN
  if (explicit && fs.existsSync(explicit)) return explicit
  for (const bin of ["chromium", "chromium-browser", "google-chrome"]) {
    const res = spawnSync("which", [bin], { encoding: "utf8" })
    if (res.status === 0 && res.stdout.trim()) return res.stdout.trim()
  }
  const pwDir = path.join(os.homedir(), "Library", "Caches", "ms-playwright")
  if (fs.existsSync(pwDir)) {
    const dirs = fs.readdirSync(pwDir).filter((d) => d.startsWith("chromium_headless_shell-")).sort().reverse()
    for (const d of dirs) {
      const candidate = path.join(pwDir, d, "chrome-headless-shell-mac-arm64", "chrome-headless-shell")
      if (fs.existsSync(candidate)) return candidate
    }
    const linuxDirs = fs.readdirSync(pwDir).filter((d) => d.startsWith("chromium_headless_shell-")).sort().reverse()
    for (const d of linuxDirs) {
      const candidate = path.join(pwDir, d, "chrome-linux", "headless_shell")
      if (fs.existsSync(candidate)) return candidate
    }
  }
  return ""
}

function getFreePort() {
  return new Promise((resolve, reject) => {
    const srv = net.createServer()
    srv.once("error", reject)
    srv.listen(0, "127.0.0.1", () => {
      const addr = srv.address()
      const port = typeof addr === "object" && addr ? addr.port : 0
      srv.close((err) => (err ? reject(err) : resolve(port)))
    })
  })
}

class CDPClient {
  constructor(wsUrl) {
    this.wsUrl = wsUrl
    this.nextId = 1
    this.pending = new Map()
    this.listeners = new Map()
  }
  async connect() {
    this.ws = new WebSocket(this.wsUrl)
    await new Promise((resolve, reject) => {
      this.ws.addEventListener("open", resolve, { once: true })
      this.ws.addEventListener("error", (e) => reject(e.error || new Error("WebSocket error")), { once: true })
    })
    this.ws.addEventListener("message", (ev) => {
      const msg = JSON.parse(String(ev.data))
      if (msg.id && this.pending.has(msg.id)) {
        const { resolve, reject } = this.pending.get(msg.id)
        this.pending.delete(msg.id)
        if (msg.error) reject(new Error(msg.error.message || JSON.stringify(msg.error)))
        else resolve(msg.result)
        return
      }
      if (msg.method) {
        for (const fn of this.listeners.get(msg.method) || []) fn(msg)
      }
    })
  }
  on(method, fn) {
    if (!this.listeners.has(method)) this.listeners.set(method, [])
    this.listeners.get(method).push(fn)
  }
  send(method, params = {}, sessionId = undefined) {
    const id = this.nextId++
    const payload = sessionId ? { id, method, params, sessionId } : { id, method, params }
    return new Promise((resolve, reject) => {
      const timer = setTimeout(() => {
        if (this.pending.has(id)) {
          this.pending.delete(id)
          reject(new Error(`CDP timeout: ${method}`))
        }
      }, 15000)
      this.pending.set(id, {
        resolve: (v) => { clearTimeout(timer); resolve(v) },
        reject: (e) => { clearTimeout(timer); reject(e) },
      })
      this.ws.send(JSON.stringify(payload))
    })
  }
  close() {
    try { this.ws.close() } catch {}
  }
}

async function evalJS(cdp, sessionId, expression) {
  const res = await cdp.send("Runtime.evaluate", {
    expression,
    returnByValue: true,
    awaitPromise: true,
  }, sessionId)
  if (res.exceptionDetails) {
    throw new Error(`Page JS error: ${res.exceptionDetails.text} ${res.exceptionDetails.exception?.description || ""}`)
  }
  return res.result?.value
}

async function waitForExpr(cdp, sessionId, expression, label, timeoutMs = 15000) {
  const deadline = Date.now() + timeoutMs
  while (Date.now() < deadline) {
    const val = await evalJS(cdp, sessionId, expression)
    if (val) return val
    await new Promise((r) => setTimeout(r, 150))
  }
  const body = await evalJS(cdp, sessionId, "document.body ? document.body.innerText.slice(0, 600) : ''")
  throw new Error(`Timed out waiting for ${label}. Page text: ${body}`)
}

async function setInputValue(cdp, sessionId, selector, value) {
  const ok = await evalJS(cdp, sessionId, `(() => {
    const el = document.querySelector(${JSON.stringify(selector)});
    if (!el) return false;
    const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set;
    setter.call(el, ${JSON.stringify(value)});
    el.dispatchEvent(new Event('input', { bubbles: true }));
    el.dispatchEvent(new Event('change', { bubbles: true }));
    return true;
  })()`)
  assert.equal(ok, true, `input not found: ${selector}`)
}

async function setTextareaValue(cdp, sessionId, selector, value) {
  const ok = await evalJS(cdp, sessionId, `(() => {
    const el = document.querySelector(${JSON.stringify(selector)});
    if (!el) return false;
    const setter = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value').set;
    setter.call(el, ${JSON.stringify(value)});
    el.dispatchEvent(new Event('input', { bubbles: true }));
    el.dispatchEvent(new Event('change', { bubbles: true }));
    return true;
  })()`)
  assert.equal(ok, true, `textarea not found: ${selector}`)
}

async function clickByText(cdp, sessionId, selector, textMatch) {
  const ok = await evalJS(cdp, sessionId, `(() => {
    const els = Array.from(document.querySelectorAll(${JSON.stringify(selector)}));
    const el = els.find((e) => (e.textContent || '').includes(${JSON.stringify(textMatch)}) && !e.disabled);
    if (!el) return false;
    el.click();
    return true;
  })()`)
  assert.equal(ok, true, `clickable element not found: ${selector} containing "${textMatch}"`)
}

async function pressKey(cdp, sessionId, key, code, vk) {
  await cdp.send("Input.dispatchKeyEvent", { type: "keyDown", key, code, windowsVirtualKeyCode: vk }, sessionId)
  await cdp.send("Input.dispatchKeyEvent", { type: "keyUp", key, code, windowsVirtualKeyCode: vk }, sessionId)
}

async function waitForWsUrl(proc) {
  return new Promise((resolve, reject) => {
    let buf = ""
    const timer = setTimeout(() => reject(new Error("Timed out waiting for Chromium DevTools WS URL")), 15000)
    const onData = (chunk) => {
      buf += chunk.toString()
      const m = buf.match(/DevTools listening on (ws:\/\/127\.0\.0\.1:\d+\/devtools\/browser\/[^\s]+)/)
      if (m) {
        clearTimeout(timer)
        proc.stderr.off("data", onData)
        resolve(m[1])
      }
    }
    proc.stderr.on("data", onData)
    proc.once("exit", (code) => {
      clearTimeout(timer)
      reject(new Error(`Chromium exited early with code ${code}: ${buf.slice(0, 400)}`))
    })
  })
}

async function main() {
  const chromeBin = findChromium()
  if (!chromeBin) {
    if (requireChromium) {
      console.error("FAIL: standalone Chromium binary required (--require-chromium) but not found")
      if (summaryPath) {
        fs.mkdirSync(path.dirname(summaryPath), { recursive: true })
        fs.writeFileSync(summaryPath, JSON.stringify({ schema: "ww.demo-chromium.v1", status: "missing", reason: "chromium_unavailable" }, null, 2) + "\n")
      }
      process.exit(1)
    }
    console.log("SKIPPED: standalone Chromium binary not found (set WW_CHROMIUM_BIN to enable)")
    if (summaryPath) {
      fs.mkdirSync(path.dirname(summaryPath), { recursive: true })
      fs.writeFileSync(summaryPath, JSON.stringify({ schema: "ww.demo-chromium.v1", status: "skipped", reason: "chromium_unavailable" }, null, 2) + "\n")
    }
    process.exit(0)
  }

  const runTag = (process.env.WW_DEMO_RUN_ID || "").replace(/[^a-z0-9]/gi, "").toLowerCase().slice(-8)
  const suffix = (runTag ? `${runTag}-` : "") + randomBytes(6).toString("hex")
  const project = `ww-demo-cr-${suffix}`
  const port = await getFreePort()
  const base = `http://127.0.0.1:${port}`
  const profileDir = fs.mkdtempSync(path.join(os.tmpdir(), "ww18-chrome-"))
  let startedDemo = false
  let proc = null
  let cdp = null
  const result = {
    schema: "ww.demo-chromium.v1",
    automated: true,
    humanUserTest: false,
    status: "fail",
    browserVersion: "",
    checks: {},
    timingsMs: {},
  }

  const runLauncher = (action, allowFail = false) => {
    const res = spawnSync("sh", [launcher, action], {
      cwd: root,
      env: { ...process.env, WW_DEMO_PROJECT: project, WW_DEMO_PORT: String(port) },
      encoding: "utf8",
    })
    if (!allowFail && res.status !== 0) {
      throw new Error(`demo-lab.sh ${action} failed: ${res.stderr}`)
    }
    return res
  }

  const onSignal = () => {
    try { cdp?.close() } catch {}
    try { proc?.kill("SIGTERM") } catch {}
    if (startedDemo) runLauncher("reset")
    try { fs.rmSync(profileDir, { recursive: true, force: true }) } catch {}
    process.exit(130)
  }
  process.once("SIGINT", onSignal)
  process.once("SIGTERM", onSignal)

  try {
    const tSetup = Date.now()
    startedDemo = true
    runLauncher("up")
    result.timingsMs.setup = Date.now() - tSetup

    const stateDir = path.join(root, ".local", "demo-lab", project, "state")
    const tokA = fs.readFileSync(path.join(stateDir, "enroll-a.token"), "utf8").trim()
    const tokB = fs.readFileSync(path.join(stateDir, "enroll-b.token"), "utf8").trim()

    const tAuto = Date.now()
    const args = [
      "--headless",
      "--disable-gpu",
      "--disable-dev-shm-usage",
      "--remote-debugging-port=0",
      `--user-data-dir=${profileDir}`,
      "about:blank",
    ]
    if (process.platform === "linux") args.unshift("--no-sandbox")
    proc = spawn(chromeBin, args, { stdio: ["ignore", "ignore", "pipe"] })
    const wsUrl = await waitForWsUrl(proc)
    cdp = new CDPClient(wsUrl)
    await cdp.connect()

    const ver = await cdp.send("Browser.getVersion")
    result.browserVersion = ver.product || "chromium"

    const ctxA = (await cdp.send("Target.createBrowserContext")).browserContextId
    const ctxB = (await cdp.send("Target.createBrowserContext")).browserContextId
    const targetA = (await cdp.send("Target.createTarget", { url: "about:blank", browserContextId: ctxA })).targetId
    const targetB = (await cdp.send("Target.createTarget", { url: "about:blank", browserContextId: ctxB })).targetId
    const sessA = (await cdp.send("Target.attachToTarget", { targetId: targetA, flatten: true })).sessionId
    const sessB = (await cdp.send("Target.attachToTarget", { targetId: targetB, flatten: true })).sessionId

    const consoleErrors = []
    const timelineRequests = []
    let trackTimeline = false
    for (const sid of [sessA, sessB]) {
      await cdp.send("Page.enable", {}, sid)
      await cdp.send("Runtime.enable", {}, sid)
      await cdp.send("Network.enable", {}, sid)
    }
    cdp.on("Runtime.exceptionThrown", (m) => consoleErrors.push(m.params?.exceptionDetails?.text || "exception"))
    cdp.on("Network.requestWillBeSent", (m) => {
      if (trackTimeline && m.sessionId === sessA) {
        timelineRequests.push(m.params?.request?.url || "")
      }
    })

    // 1. Overview hub check in Context A.
    await cdp.send("Page.navigate", { url: `${base}/` }, sessA)
    await waitForExpr(cdp, sessA, "document.body && document.body.innerText.includes('External model calls: 0')", "overview banner")
    const opHref = await evalJS(cdp, sessA, "document.querySelector('a[href*=\"operator.html\"]')?.getAttribute('href')")
    assert.equal(opHref, "/operator.html#run=ww18-live-approval")
    const opID = await evalJS(cdp, sessA, "document.querySelector('table code')?.textContent?.trim()")
    assert.match(opID || "", /^[0-9a-f-]{36}$/)
    await cdp.send("Emulation.setDeviceMetricsOverride", {width:360,height:800,deviceScaleFactor:1,mobile:true},sessA)
    const overhang = await evalJS(cdp,sessA,"document.documentElement.scrollWidth - document.documentElement.clientWidth")
    console.log("Overview overflow at 360px =",overhang)
    await cdp.send("Emulation.clearDeviceMetricsOverride",{},sessA)
    assert.equal(overhang,0)
    result.checks.overviewHub = true

    // 2. Context A opens prefilled operator console and enrolls.
    await cdp.send("Page.navigate", { url: `${base}${opHref}` }, sessA)
    await waitForExpr(cdp, sessA, "document.querySelector('#initial-run')?.value === 'ww18-live-approval'", "prefilled run input A")
    await setInputValue(cdp, sessA, "#enrollment-token", tokA)
    await clickByText(cdp, sessA, "button", "Start review session")
    await waitForExpr(cdp, sessA, "document.body.innerText.includes('note-42 / only') && document.body.innerText.includes('PENDING')", "queue item loaded A")
    await clickByText(cdp, sessA, "button", "note-42 / only")
    await waitForExpr(cdp, sessA, "document.body.innerText.includes('Reviewed') && document.body.innerText.includes('T-42')", "card loaded A")
    const storageA = await evalJS(cdp, sessA, "localStorage.length + sessionStorage.length")
    assert.equal(storageA, 0, "browser storage must remain empty in A")

    // 3. Context B (completely isolated browser context) enrolls and loads same v1 with live updates paused.
    await cdp.send("Page.navigate", { url: `${base}${opHref}` }, sessB)
    await waitForExpr(cdp, sessB, "document.querySelector('#initial-run')?.value === 'ww18-live-approval'", "prefilled run input B")
    await setInputValue(cdp, sessB, "#enrollment-token", tokB)
    await clickByText(cdp, sessB, "button", "Start review session")
    await waitForExpr(cdp, sessB, "document.body.innerText.includes('note-42 / only') && document.body.innerText.includes('PENDING')", "queue item loaded B")
    await clickByText(cdp, sessB, "button", "note-42 / only")
    await waitForExpr(cdp, sessB, "document.body.innerText.includes('Reviewed') && document.body.innerText.includes('PENDING')", "card loaded B")
    result.checks.dualContextEnrolled = true

    // 4. Context A approves once -> APPROVED v2.
    await clickByText(cdp, sessA, "button", "Approve once")
    await waitForExpr(cdp, sessA, "document.body.innerText.includes('Decision saved: APPROVED (v2)')", "A approval saved")
    result.checks.contextAApproved = true

    // 5. Context B submits stale v1 Reject -> 412 alert & refreshes to latest state (never reverts to DENIED).
    await clickByText(cdp, sessB, "button", "Reject")
    await waitForExpr(cdp, sessB, "document.body.innerText.includes('changed in another session')", "B stale 412 notice")
    await waitForExpr(cdp, sessB, "!document.body.innerText.includes('PENDING') && (document.body.innerText.includes('APPROVED') || document.body.innerText.includes('CONFIRMED'))", "B refreshed after 412")
    result.checks.contextBStale412Refreshed = true

    // Wait for this operation. Reference rows can also contain CONFIRMED 1/1.
    const deadline=Date.now()+15000
    while (true) {
      const live=(await (await fetch(`${base}/demo/status`,{signal: AbortSignal.timeout(3000)})).json()).live
      assert.equal(live.operation,opID)
      if (live.verdict==="CONFIRMED") break
      assert.ok(Date.now()<deadline,"live confirmation timed out")
      await new Promise(resolve=>setTimeout(resolve,100))
    }
    await cdp.send("Page.navigate", { url: `${base}/` }, sessA)
    await waitForExpr(cdp, sessA, `(() => {
      const row=document.querySelector("table tbody tr")?.innerText || ""
      return row.includes("${opID}") && row.includes("CONFIRMED") && row.includes("exact_change") && row.includes("1 / 1")
    })()`, "live operation CONFIRMED 1/1")
    // Download the export via Node (overview hub enforces CSP connect-src 'none', so page JS cannot fetch).
    const expRes = await fetch(`${base}/demo/exports/live-approval.json`, { headers: { Connection: "close" } })
    assert.equal(expRes.status, 200)
    const exportJSON = await expRes.text()
    assert.ok(exportJSON && exportJSON.includes(opID))
    assert.ok(!exportJSON.includes(tokA) && !exportJSON.includes(tokB))
    const lost = await fetch(`${base}/demo/exports/dropped.json`)
    assert.equal(lost.status,200)
    const lostReplay = JSON.parse(execFileSync(path.join(root,"bin","ww"),["replay"],{stdio:"pipe",input:await lost.text(),encoding:"utf8"}))
    assert.equal(lostReplay.operations.length,1)
    assert.equal(lostReplay.operations[0].state,"CONFIRMED")
    assert.equal(lostReplay.operations[0].reason,"exact_change")
    const status = await (await fetch(`${base}/demo/status`)).json()
    const dropped = status.cases.find(c=>c.name==="dropped")
    assert.equal(dropped.calls,1)
    assert.equal(dropped.effects,1)
    assert.equal(status.live.operation,opID)
    assert.equal(status.live.verdict,"CONFIRMED")
    assert.equal(status.live.calls,1)
    assert.equal(status.live.effects,1)
    result.checks.liveConfirmedAndExported = true

    // 7. Navigate to offline /timeline.html, assert zero /api/v1/ or external requests, import live JSON, check seq 6 & keyboard nav.
    trackTimeline = true
    await cdp.send("Page.navigate", { url: `${base}/timeline.html` }, sessA)
    await waitForExpr(cdp, sessA, "document.querySelector('main') !== null", "timeline loaded")
    await clickByText(cdp, sessA, "button", "Load JSON")
    await waitForExpr(cdp, sessA, "document.querySelector('textarea[aria-label=\"Journal JSON text\"]') !== null", "import panel open")
    await setTextareaValue(cdp, sessA, 'textarea[aria-label="Journal JSON text"]', exportJSON)
    await clickByText(cdp, sessA, "button", "Parse & inspect")
    await waitForExpr(cdp, sessA, "document.body.innerText.includes('Structure only · checksum not verified')", "honest checksum notice")
    await waitForExpr(cdp, sessA, "document.body.innerText.includes('verdict.CONFIRMED') && document.body.innerText.includes('exact_change')", "imported live verdict")

    // Keyboard navigation on timeline listbox (End / Home / ArrowDown).
    await evalJS(cdp, sessA, "document.querySelector('[role=\"listbox\"]')?.focus()")
    await pressKey(cdp, sessA, "End", "End", 35)
    await waitForExpr(cdp, sessA, "(document.querySelector('[role=\"option\"][aria-selected=\"true\"]')?.textContent || '').includes('verdict.CONFIRMED')", "End selects verdict.CONFIRMED")
    await pressKey(cdp, sessA, "Home", "Home", 36)
    await waitForExpr(cdp, sessA, "(document.querySelector('[role=\"option\"][aria-selected=\"true\"]')?.textContent || '').includes('proposal.created')", "Home selects proposal.created")
    await pressKey(cdp, sessA, "ArrowDown", "ArrowDown", 40)
    await waitForExpr(cdp, sessA, "(document.querySelector('[role=\"option\"][aria-selected=\"true\"]')?.textContent || '').includes('policy.review_required')", "ArrowDown selects policy.review_required")

    const badTimelineReqs = timelineRequests.filter((u) => !u.startsWith(`${base}/timeline.html`) && !u.startsWith("data:") && !u.startsWith("blob:"))
    assert.equal(badTimelineReqs.length, 0, `timeline made unexpected network requests: ${badTimelineReqs}`)
    assert.equal(consoleErrors.length, 0, `unexpected browser exceptions: ${consoleErrors}`)
    result.checks.offlineTimelineImportAndKeyboard = true

    result.timingsMs.automatedBrowserFlow = Date.now() - tAuto
    result.status = "pass"
    console.log(`PASS: automated standalone Chromium dual-context E2E (${result.browserVersion}, setup=${result.timingsMs.setup}ms, browser=${result.timingsMs.automatedBrowserFlow}ms)`)
  } finally {
    process.removeListener("SIGINT", onSignal)
    process.removeListener("SIGTERM", onSignal)
    try { cdp?.close() } catch {}
    try { proc?.kill("SIGTERM") } catch {}
    if (startedDemo) runLauncher("reset")
    try { fs.rmSync(profileDir, { recursive: true, force: true }) } catch {}
    if (summaryPath) {
      fs.mkdirSync(path.dirname(summaryPath), { recursive: true })
      fs.writeFileSync(summaryPath, JSON.stringify(result, null, 2) + "\n", { mode: 0o644 })
    }
  }
}

main().catch((err) => {
  console.error(diagnostic(err))
  process.exit(1)
})
