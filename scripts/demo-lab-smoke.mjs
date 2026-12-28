#!/usr/bin/env node
// Automated end-to-end smoke test for WW-18 (make demo-lab).
// Exercises:
//  1. Port conflict detection
//  2. Label-guard refusal on foreign Compose volumes
//  3. Fresh launch #1 (no host 5432, 0600 tokens, no token leak, dual ww_reviewer,
//     stale 412 race, live dispatch once, 6/6 bin/ww replay, mutation report, CSP)
//  4. Ordinary stop + retained-volume restart (mode=resumed, zero duplicate seed/writes)
//  5. Fresh launch #2 (fresh UUIDs, 5/5 case replay, clean scoped reset)
//
// Pass --keep-second to leave the second launch running for manual/Chromium inspection.

import assert from "node:assert/strict"
import { execFileSync, spawnSync } from "node:child_process"
import fs from "node:fs"
import net from "node:net"
import path from "node:path"

const root = path.resolve(path.dirname(new URL(import.meta.url).pathname), "..")
const wwBin = path.join(root, "bin", "ww")
const launcher = path.join(root, "scripts", "demo-lab.sh")
const keepSecond = process.argv.includes("--keep-second")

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

function runLauncher(action, project, port, allowFail = false) {
  const res = spawnSync("sh", [launcher, action], {
    cwd: root,
    env: { ...process.env, WW_DEMO_PROJECT: project, WW_DEMO_PORT: String(port) },
    encoding: "utf8",
  })
  if (!allowFail && res.status !== 0) {
    throw new Error(`demo-lab.sh ${action} (${project}) failed (${res.status}):\n${res.stdout}\n${res.stderr}`)
  }
  return res
}

function replayExport(jsonText, label) {
  const res = spawnSync(wwBin, ["replay"], { input: jsonText, encoding: "utf8" })
  assert.equal(res.status, 0, `bin/ww replay failed for ${label}: ${res.stderr}`)
  return JSON.parse(res.stdout)
}

function assertNoTokenLeak(text, tokA, tokB, where) {
  assert.ok(!text.includes(tokA), `enroll-a token leaked in ${where}`)
  assert.ok(!text.includes(tokB), `enroll-b token leaked in ${where}`)
}

async function fetchText(base, urlPath, init = {}) {
  const headers = { Connection: "close", ...(init.headers || {}) }
  const res = await fetch(base + urlPath, { ...init, headers })
  const text = await res.text()
  return { res, text }
}

function readToken0600(filePath) {
  const st = fs.statSync(filePath)
  const mode = st.mode & 0o777
  assert.equal(mode, 0o600, `expected 0600 on ${filePath}, got ${mode.toString(8)}`)
  const tok = fs.readFileSync(filePath, "utf8").trim()
  assert.ok(tok.length >= 20, `token too short in ${filePath}`)
  return tok
}

function parseCookie(header) {
  assert.ok(header, "missing Set-Cookie")
  return header.split(";")[0]
}

async function enroll(base, tok) {
  const { res, text } = await fetchText(base, "/api/v1/session", {
    method: "POST",
    headers: { "Content-Type": "application/json", Origin: base },
    body: JSON.stringify({ token: tok }),
  })
  assert.equal(res.status, 201, `enroll failed: ${res.status} ${text}`)
  const data = JSON.parse(text)
  return { cookie: parseCookie(res.headers.get("set-cookie")), csrf: data.csrfToken, operator: data.operator }
}

async function waitForLiveSettled(base) {
  for (let i = 0; i < 60; i++) {
    const { res, text } = await fetchText(base, "/demo/status")
    assert.equal(res.status, 200)
    const status = JSON.parse(text)
    if (status.live.verdict === "CONFIRMED" && status.live.claimed && status.live.head >= 6) {
      return status
    }
    await new Promise((r) => setTimeout(r, 250))
  }
  throw new Error("Timed out waiting for approved ww18-live-approval to dispatch and confirm")
}

async function main() {
  const suffix = Math.random().toString(16).slice(2, 8)
  const projA = `ww-demo-sa-${suffix}`
  const projB = `ww-demo-sb-${suffix}`
  const projConflict = `ww-demo-cf-${suffix}`
  const projForeign = `ww-demo-fg-${suffix}`
  const portA = await getFreePort()
  const portB = await getFreePort()
  const foreignVol = `${projForeign}_ww_demo_pg`
  let createdForeign = false
  let startedA = false
  let startedB = false

  try {
    // 1. Port conflict check.
    const busySrv = net.createServer()
    await new Promise((resolve) => busySrv.listen(0, "127.0.0.1", resolve))
    const busyPort = busySrv.address().port
    try {
      const cf = runLauncher("up", projConflict, busyPort, true)
      assert.notEqual(cf.status, 0, "expected port conflict failure")
      assert.match(cf.stderr, /already in use/i)
      console.log("PASS: port conflict rejected cleanly")
    } finally {
      await new Promise((resolve) => busySrv.close(resolve))
    }

    // 2. Scoped reset refuses volume missing ownership label.
    execFileSync("docker", [
      "volume", "create",
      "--label", `com.docker.compose.project=${projForeign}`,
      foreignVol,
    ], { stdio: "ignore" })
    createdForeign = true
    const fg = runLauncher("reset", projForeign, portB, true)
    assert.notEqual(fg.status, 0, "expected reset refusal on unlabeled foreign volume")
    assert.match(fg.stderr, /REFUSING RESET/)
    const volCheck = execFileSync("docker", ["volume", "inspect", foreignVol], { encoding: "utf8" })
    assert.ok(volCheck.includes(foreignVol))
    console.log("PASS: reset refused foreign volume lacking ownership label")

    // 3. Fresh launch #1.
    const t0 = Date.now()
    runLauncher("up", projA, portA)
    startedA = true
    const coldMsA = Date.now() - t0
    const baseA = `http://127.0.0.1:${portA}`

    // Verify postgres has NO published host ports at all (specifically no 5432 binding).
    const pgId = execFileSync("docker", [
      "compose", "--project-name", projA, "-f", path.join(root, "compose.demo.yaml"), "ps", "-q", "postgres",
    ], {
      cwd: root,
      env: { ...process.env, WW_DEMO_PROJECT: projA, WW_DEMO_PORT: String(portA), WW_DB_PASSWORD: "x", WW_DEMO_ENV_FILE: "/dev/null", WW_DEMO_BIN: wwBin, WW_DEMO_STATE_DIR_HOST: root },
      encoding: "utf8",
    }).trim()
    assert.ok(pgId, "expected running postgres container")
    const pgPorts = JSON.parse(execFileSync("docker", [
      "inspect", "--format", "{{json .NetworkSettings.Ports}}", pgId,
    ], { encoding: "utf8" }))
    for (const [k, bindings] of Object.entries(pgPorts || {})) {
      assert.equal(bindings, null, `postgres must not publish host port for ${k}: ${JSON.stringify(bindings)}`)
    }

    const stateA = path.join(root, ".local", "demo-lab", projA, "state")
    const tokA1 = readToken0600(path.join(stateA, "enroll-a.token"))
    const tokB1 = readToken0600(path.join(stateA, "enroll-b.token"))

    const health1 = JSON.parse((await fetchText(baseA, "/healthz")).text)
    assert.equal(health1.ok, true)
    assert.equal(health1.mode, "fresh")

    const overviewHtml = await fetchText(baseA, "/")
    assert.equal(overviewHtml.res.status, 200)
    assertNoTokenLeak(overviewHtml.text, tokA1, tokB1, "/")

    const status1Res = await fetchText(baseA, "/demo/status")
    assert.equal(status1Res.res.status, 200)
    assertNoTokenLeak(status1Res.text, tokA1, tokB1, "/demo/status")
    const status1 = JSON.parse(status1Res.text)
    assert.equal(status1.mode, "fresh")
    assert.equal(status1.externalModelCalls, false)
    assert.equal(status1.live.state, "PENDING")
    assert.equal(status1.live.version, 1)
    assert.equal(status1.live.claimed, false)
    assert.equal(status1.cases.length, 5)
    assert.equal(status1.mutation.status, "pass")
    assert.equal(status1.mutation.ok, true)
    assert.equal(status1.mutation.cases, 28)

    // Verify CSP headers and Host rejection.
    const tl = await fetchText(baseA, "/timeline.html")
    assert.equal(tl.res.status, 200)
    assert.match(tl.res.headers.get("content-security-policy") || "", /connect-src 'none'/)
    const rp = await fetchText(baseA, "/report.html")
    assert.equal(rp.res.status, 200)
    assert.match(rp.res.headers.get("content-security-policy") || "", /connect-src 'none'/)
    const opHtml = await fetchText(baseA, "/operator.html")
    assert.equal(opHtml.res.status, 200)

    const badHost = await new Promise((resolve, reject) => {
      const sock = net.connect(portA, "127.0.0.1", () => {
        sock.write("GET /healthz HTTP/1.1\r\nHost: evil.example\r\nConnection: close\r\n\r\n")
      })
      let out = ""
      sock.on("data", (d) => (out += d.toString()))
      sock.on("end", () => resolve(out))
      sock.on("error", reject)
    })
    assert.match(badHost, /^HTTP\/1\.1 400 /)

    // Verify logs never leak enrollment tokens.
    const logsA = execFileSync("docker", [
      "compose", "--project-name", projA, "-f", path.join(root, "compose.demo.yaml"), "logs", "demo",
    ], {
      cwd: root,
      env: { ...process.env, WW_DEMO_PROJECT: projA, WW_DEMO_PORT: String(portA), WW_DB_PASSWORD: "x", WW_DEMO_ENV_FILE: "/dev/null", WW_DEMO_BIN: wwBin, WW_DEMO_STATE_DIR_HOST: root },
      encoding: "utf8",
    })
    assertNoTokenLeak(logsA, tokA1, tokB1, "docker logs demo")

    // Dual distinct ww_reviewer sessions.
    const sessA = await enroll(baseA, tokA1)
    const sessB = await enroll(baseA, tokB1)
    assert.equal(sessA.operator, "review_a")
    assert.equal(sessB.operator, "review_b")

    const snap = JSON.parse((await fetchText(baseA, "/api/v1/runs/ww18-live-approval/snapshot", {
      headers: { Origin: baseA, Cookie: sessA.cookie },
    })).text)
    assert.equal(snap.items.length, 1)
    assert.equal(snap.items[0].operation, status1.live.operation)
    assert.equal(snap.items[0].state, "PENDING")

    const detail = JSON.parse((await fetchText(baseA, `/api/v1/operations/${status1.live.operation}`, {
      headers: { Origin: baseA, Cookie: sessA.cookie },
    })).text)
    assert.equal(detail.ticket, "T-42")
    assert.equal(detail.visibility, "internal")
    assert.equal(detail.body, "Reviewed")

    // Approve once with review_a, reject stale with review_b -> 412.
    const decA = await fetchText(baseA, `/api/v1/operations/${status1.live.operation}/decision`, {
      method: "POST",
      headers: { "Content-Type": "application/json", Origin: baseA, Cookie: sessA.cookie, "X-CSRF-Token": sessA.csrf, "If-Match": '"1"' },
      body: JSON.stringify({ action: "approve" }),
    })
    assert.equal(decA.res.status, 200, `approve failed: ${decA.text}`)
    const decB = await fetchText(baseA, `/api/v1/operations/${status1.live.operation}/decision`, {
      method: "POST",
      headers: { "Content-Type": "application/json", Origin: baseA, Cookie: sessB.cookie, "X-CSRF-Token": sessB.csrf, "If-Match": '"1"' },
      body: JSON.stringify({ action: "reject" }),
    })
    assert.equal(decB.res.status, 412, `stale reject expected 412, got ${decB.res.status} ${decB.text}`)

    const settled = await waitForLiveSettled(baseA)
    assert.equal(settled.live.calls, 1)
    assert.equal(settled.live.effects, 1)
    assert.equal(settled.live.verdict, "CONFIRMED")
    assert.equal(settled.live.reason, "exact_change")

    // Replay all 6 journal exports via bin/ww replay.
    const expectedCases = {
      "exact.json": ["CONFIRMED", "exact_change"],
      "public.json": ["CONFLICT", "wrong_visibility"],
      "masked-internal.json": ["UNKNOWN", "missing_visibility"],
      "dropped.json": ["CONFIRMED", "exact_change"],
      "before.json": ["UNKNOWN", "observation_unavailable"],
      "live-approval.json": ["CONFIRMED", "exact_change"],
    }
    for (const [name, [wantState, wantReason]] of Object.entries(expectedCases)) {
      const exp = await fetchText(baseA, `/demo/exports/${name}`)
      assert.equal(exp.res.status, 200, `export ${name} missing`)
      assertNoTokenLeak(exp.text, tokA1, tokB1, name)
      const replayed = replayExport(exp.text, name)
      assert.equal(replayed.operations.length, 1)
      assert.equal(replayed.operations[0].state, wantState, `${name} verdict mismatch`)
      assert.equal(replayed.operations[0].reason, wantReason, `${name} reason mismatch`)
    }
    console.log(`PASS: fresh launch #1 (${coldMsA}ms) live approval, 412 race, 6/6 replay, no token leaks, no port 5432`)

    // 4. Ordinary stop + retained-volume restart.
    runLauncher("stop", projA, portA)
    const stoppedVol = execFileSync("docker", ["volume", "ls", "-q", "--filter", `label=com.docker.compose.project=${projA}`], { encoding: "utf8" }).trim()
    assert.ok(stoppedVol.length > 0, "ordinary stop must preserve volume")

    const t1 = Date.now()
    runLauncher("up", projA, portA)
    const resumeMsA = Date.now() - t1

    const healthR = JSON.parse((await fetchText(baseA, "/healthz")).text)
    assert.equal(healthR.mode, "resumed")
    const resumed = JSON.parse((await fetchText(baseA, "/demo/status")).text)
    assert.equal(resumed.mode, "resumed")
    assert.equal(resumed.live.operation, settled.live.operation)
    assert.equal(resumed.live.stream, settled.live.stream)
    assert.equal(resumed.live.head, settled.live.head)
    assert.equal(resumed.live.version, settled.live.version)
    assert.equal(resumed.live.state, "CONFIRMED")
    assert.equal(resumed.live.calls, 1)
    assert.equal(resumed.live.effects, 1)
    for (let i = 0; i < settled.cases.length; i++) {
      assert.equal(resumed.cases[i].operation, settled.cases[i].operation)
      assert.equal(resumed.cases[i].stream, settled.cases[i].stream)
      assert.equal(resumed.cases[i].head, settled.cases[i].head)
    }

    const tokA2 = readToken0600(path.join(stateA, "enroll-a.token"))
    const sessA2 = await enroll(baseA, tokA2)
    const snapR = JSON.parse((await fetchText(baseA, "/api/v1/runs/ww18-live-approval/snapshot", {
      headers: { Origin: baseA, Cookie: sessA2.cookie },
    })).text)
    assert.equal(snapR.items.length, 1)
    assert.equal(snapR.items[0].state, "CONFIRMED")
    assert.equal(snapR.items[0].version, settled.live.version)
    console.log(`PASS: retained-volume restart (${resumeMsA}ms) mode=resumed, zero duplicates/resends`)

    runLauncher("reset", projA, portA)
    startedA = false
    const goneVolA = execFileSync("docker", ["volume", "ls", "-q", "--filter", `label=com.docker.compose.project=${projA}`], { encoding: "utf8" }).trim()
    assert.equal(goneVolA, "", "reset should delete projA volume")
    assert.equal(fs.existsSync(path.join(root, ".local", "demo-lab", projA)), false)

    // 5. Fresh launch #2.
    const t2 = Date.now()
    runLauncher("up", projB, portB)
    startedB = true
    const coldMsB = Date.now() - t2
    const baseB = `http://127.0.0.1:${portB}`
    const statusB = JSON.parse((await fetchText(baseB, "/demo/status")).text)
    assert.equal(statusB.mode, "fresh")
    assert.notEqual(statusB.live.operation, settled.live.operation)
    assert.equal(statusB.live.state, "PENDING")
    assert.equal(statusB.cases.length, 5)
    for (const c of statusB.cases) {
      const exp = await fetchText(baseB, c.exportUrl)
      assert.equal(exp.res.status, 200)
      replayExport(exp.text, `projB/${c.name}`)
    }
    console.log(`PASS: fresh launch #2 (${coldMsB}ms) distinct UUIDs, 5/5 case replay`)

    if (keepSecond) {
      console.log(`KEPT_FOR_BROWSER project=${projB} port=${portB} url=${baseB} run=ww18-live-approval op=${statusB.live.operation}`)
    } else {
      runLauncher("reset", projB, portB)
      startedB = false
    }
  } finally {
    if (startedA) runLauncher("reset", projA, portA, true)
    if (startedB && !keepSecond) runLauncher("reset", projB, portB, true)
    if (createdForeign) {
      spawnSync("docker", ["volume", "rm", "-f", foreignVol], { stdio: "ignore" })
    }
  }
}

main().catch((err) => {
  console.error(err)
  process.exit(1)
})
