import { test } from "node:test"
import assert from "node:assert/strict"
import { readFileSync } from "node:fs"
import {
  ApiError,
  createSession,
  deleteSession,
  fetchOperation,
  fetchSnapshot,
  submitAcknowledgement,
  submitDecision,
} from "../src/operator/api.ts"

const metaFile = process.env.WW_LIVE_META_FILE

test("live TypeScript client drives real Go HTTP operator API and PostgreSQL 17", { skip: !metaFile }, async () => {
  const meta = JSON.parse(readFileSync(metaFile, "utf8"))
  const baseURL = meta.url
  const origin = new URL(baseURL).origin

  // Wrap fetch per simulated browser context with a same-origin cookie jar and Origin header
  // so web/src/operator/api.ts executes unmodified against the real TCP HTTP listener.
  const makeContext = () => {
    const cookies = new Map()
    const origFetch = globalThis.fetch
    return async (path, init = {}) => {
      const headers = new Headers(init.headers || {})
      headers.set("Origin", origin)
      if (cookies.size > 0) {
        headers.set("Cookie", [...cookies.entries()].map(([k, v]) => `${k}=${v}`).join("; "))
      }
      const res = await origFetch(new URL(path, baseURL), { ...init, headers })
      const setCookies = typeof res.headers.getSetCookie === "function" ? res.headers.getSetCookie() : []
      for (const line of setCookies) {
        const pair = line.split(";")[0]
        const eq = pair.indexOf("=")
        if (eq > 0) {
          const name = pair.slice(0, eq).trim()
          const val = pair.slice(eq + 1).trim()
          if (val === "" || /Max-Age=-1/i.test(line)) cookies.delete(name)
          else cookies.set(name, val)
        }
      }
      return res
    }
  }

  const origFetch = globalThis.fetch
  const ctxA = makeContext()
  const ctxB = makeContext()
  try {
    globalThis.fetch = ctxA
    const sessA = await createSession(meta.tokA)
    assert.equal(sessA.workspace, "demo")

    const snap64 = await fetchSnapshot(meta.run64)
    assert.equal(snap64.complete, true)
    assert.equal(snap64.totalCount, 64)
    assert.equal(snap64.items.length, 64)
    assert.equal(snap64.watermark, 128)

    await assert.rejects(
      () => fetchSnapshot(meta.run65),
      err => err instanceof ApiError && err.status === 409 && err.code === "snapshot_truncated",
    )

    const cardA = await fetchOperation(meta.demoOp)
    assert.equal(cardA.detail.state, "PENDING")
    assert.equal(cardA.detail.version, 1)
    assert.equal(cardA.etag, '"1"')

    const decided = await submitDecision(meta.demoOp, 1, "approve", sessA.csrfToken)
    assert.equal(decided.result.state, "APPROVED")
    assert.equal(decided.result.version, 2)
    assert.equal(decided.etag, '"2"')

    globalThis.fetch = ctxB
    const sessB = await createSession(meta.tokB)
    await assert.rejects(
      () => submitDecision(meta.demoOp, 1, "reject", sessB.csrfToken),
      err => err instanceof ApiError && err.status === 412 && err.code === "stale",
    )

    globalThis.fetch = ctxA
    const ackCard = await fetchOperation(meta.ackOp)
    assert.equal(ackCard.detail.state, "UNKNOWN")
    assert.equal(ackCard.detail.disposition, "required")
    assert.equal(ackCard.detail.version, 4)

    const acked = await submitAcknowledgement(meta.ackOp, 4, sessA.csrfToken)
    assert.equal(acked.result.state, "UNKNOWN")
    assert.equal(acked.result.disposition, "acknowledged")
    assert.equal(acked.result.version, 5)
    assert.equal(acked.etag, '"5"')

    await assert.rejects(
      () => submitAcknowledgement(meta.ackOp, 4, sessA.csrfToken),
      err => err instanceof ApiError && err.status === 412 && err.code === "stale",
    )

    await deleteSession(sessA.csrfToken)
    await assert.rejects(
      () => fetchOperation(meta.demoOp),
      err => err instanceof ApiError && err.status === 401,
    )
  } finally {
    globalThis.fetch = origFetch
  }
})
