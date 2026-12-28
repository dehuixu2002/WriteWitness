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
  subscribeRunEvents,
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

    const beforeSnap = await fetchSnapshot(meta.tsDemoRun)
    assert.equal(beforeSnap.complete, true)
    assert.equal(beforeSnap.watermark, 2)
    assert.ok(beforeSnap.stream)

    // Session B (distinct DB reviewer login) subscribes from snapshot watermark 2
    // while Session A approves meta.demoOp; assert live batch delivery, reconnect
    // backfill equality, and 65-item snapshot_truncated reset over real TCP SSE.
    globalThis.fetch = ctxB
    const sessB = await createSession(meta.tokB)
    const liveAC = new AbortController()
    let resolveLiveBatch
    const liveBatchSeen = new Promise((resolve, reject) => {
      const t = setTimeout(() => reject(new Error("timed out waiting for live SSE batch")), 5000)
      resolveLiveBatch = batch => {
        clearTimeout(t)
        resolve(batch)
      }
    })
    const liveTask = subscribeRunEvents(
      meta.tsDemoRun,
      `${beforeSnap.stream}:${beforeSnap.watermark}`,
      liveAC.signal,
      {
        onBatch: batch => resolveLiveBatch(batch),
        onReset: reset => resolveLiveBatch({ unexpectedReset: reset }),
      },
    ).catch(err => {
      if (!liveAC.signal.aborted) throw err
    })

    let liveBatch
    try {
      globalThis.fetch = ctxA
      const decided = await submitDecision(meta.demoOp, 1, "approve", sessA.csrfToken)
      assert.equal(decided.result.state, "APPROVED")
      assert.equal(decided.result.version, 2)
      assert.equal(decided.etag, '"2"')

      liveBatch = await liveBatchSeen
    } finally {
      liveAC.abort()
      await liveTask
    }
    assert.equal(liveBatch.stream, beforeSnap.stream)
    assert.equal(liveBatch.fromSeq, 3)
    assert.equal(liveBatch.toSeq, 3)
    assert.equal(liveBatch.events.length, 1)
    assert.equal(liveBatch.events[0].operation, meta.demoOp)
    assert.equal(liveBatch.events[0].kind, "review.approved")
    assert.doesNotMatch(JSON.stringify(liveBatch), /Reviewed/)

    // Reconnect using the pre-decision snapshot watermark and verify backfill matches fresh snapshot.
    globalThis.fetch = ctxB
    const replayAC = new AbortController()
    let resolveReplay
    const replaySeen = new Promise((resolve, reject) => {
      const t = setTimeout(() => reject(new Error("timed out waiting for reconnect backfill")), 5000)
      resolveReplay = batch => {
        clearTimeout(t)
        resolve(batch)
      }
    })
    const replayTask = subscribeRunEvents(
      meta.tsDemoRun,
      `${beforeSnap.stream}:${beforeSnap.watermark}`,
      replayAC.signal,
      {
        onBatch: batch => resolveReplay(batch),
        onReset: reset => resolveReplay({ unexpectedReset: reset }),
      },
    ).catch(err => {
      if (!replayAC.signal.aborted) throw err
    })
    let replayBatch
    try {
      replayBatch = await replaySeen
    } finally {
      replayAC.abort()
      await replayTask
    }
    assert.deepEqual(replayBatch, liveBatch)
    const afterSnap = await fetchSnapshot(meta.tsDemoRun)
    assert.equal(afterSnap.watermark, replayBatch.toSeq)
    assert.equal(afterSnap.items[0].operation, meta.demoOp)
    assert.equal(afterSnap.items[0].state, "APPROVED")
    assert.equal(afterSnap.items[0].version, 2)

    await assert.rejects(
      () => submitDecision(meta.demoOp, 1, "reject", sessB.csrfToken),
      err => err instanceof ApiError && err.status === 412 && err.code === "stale",
    )

    // Real 65-item run over SSE must emit snapshot_truncated reset without watermark.
    globalThis.fetch = ctxA
    const overAC = new AbortController()
    const overResets = []
    const overTimer = setTimeout(() => overAC.abort(), 5000)
    try {
      await subscribeRunEvents(meta.run65, "", overAC.signal, {
        onBatch: batch => overResets.push({ unexpectedBatch: batch }),
        onReset: reset => overResets.push(reset),
      })
    } finally {
      clearTimeout(overTimer)
      overAC.abort()
    }
    assert.equal(overResets.length, 1)
    assert.equal(overResets[0].reason, "snapshot_truncated")
    assert.equal(overResets[0].totalCount, 65)
    assert.equal(overResets[0].limit, 64)
    assert.equal(overResets[0].watermark, undefined)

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
