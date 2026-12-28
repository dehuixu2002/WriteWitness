import { test } from "node:test"
import assert from "node:assert/strict"
import {
  applyBatch,
  applyInitialSync,
  applyReset,
  applySnapshotCursor,
  emptyStreamState,
  formatLastEventID,
} from "../src/operator/stream.ts"
import { ApiError, parseRetryAfterMs, subscribeRunEvents } from "../src/operator/api.ts"

const S1 = "11111111-1111-4111-8111-111111111111"
const S2 = "22222222-2222-4222-8222-222222222222"

const ev = (seq, kind = "proposal.created") => ({
  seq, operation: "33333333-3333-4333-8333-333333333333", stage: seq, kind,
  occurredUs: seq * 10, window: "", changes: -1, reason: "",
})

test("stream reducer separates appliedCursor from pendingCursor and handles duplicate, gap, cross-stream and reset", () => {
  let step = applySnapshotCursor(emptyStreamState(), S1, 2)
  assert.equal(step.state.appliedCursor, 2)
  assert.equal(step.state.pendingCursor, 2)
  assert.equal(step.state.needsSync, false)
  assert.equal(formatLastEventID(step.state), `${S1}:2`)

  // Duplicate batch at or below appliedCursor when caught up is ignored.
  step = applyBatch(step.state, { stream: S1, fromSeq: 1, toSeq: 2, events: [ev(1), ev(2)] })
  assert.equal(step.action, "ignore")
  assert.equal(step.reason, "duplicate")
  assert.equal(step.state.appliedCursor, 2)

  // Receiving batch 3..4 marks needsSync=true and moves pendingCursor to 4 while keeping appliedCursor at 2.
  const b1 = applyBatch(step.state, { stream: S1, fromSeq: 2, toSeq: 4, events: [ev(2), ev(3, "review.approved"), ev(4, "dispatch.claimed")] })
  assert.equal(b1.action, "refresh")
  assert.deepEqual(b1.newEvents.map(e => e.seq), [3, 4])
  assert.equal(b1.state.appliedCursor, 2)
  assert.equal(b1.state.pendingCursor, 4)
  assert.equal(b1.state.needsSync, true)
  assert.equal(formatLastEventID(b1.state), `${S1}:2`)

  // Replayed batch 3..4 while still at appliedCursor=2 MUST request refresh (never ignore as duplicate).
  const replayed = applyBatch(b1.state, { stream: S1, fromSeq: 3, toSeq: 4, events: [ev(3, "review.approved"), ev(4, "dispatch.claimed")] })
  assert.equal(replayed.action, "refresh")
  assert.equal(replayed.state.needsSync, true)
  assert.equal(replayed.state.appliedCursor, 2)

  // Burst batch 5 advances pendingCursor to 5 while appliedCursor remains 2.
  const b2 = applyBatch(b1.state, { stream: S1, fromSeq: 5, toSeq: 5, events: [ev(5, "readback.observed")] })
  assert.equal(b2.action, "refresh")
  assert.equal(b2.state.appliedCursor, 2)
  assert.equal(b2.state.pendingCursor, 5)

  // Partial catch-up snapshot at 4 updates appliedCursor to 4 but keeps needsSync=true until 5.
  const partial = applySnapshotCursor(b2.state, S1, 4)
  assert.equal(partial.action, "refresh")
  assert.equal(partial.state.appliedCursor, 4)
  assert.equal(partial.state.pendingCursor, 5)
  assert.equal(partial.state.needsSync, true)
  assert.equal(formatLastEventID(partial.state), `${S1}:4`)

  // Stale snapshot from watermark 3 (< appliedCursor 4) on the same stream is ignored.
  const stale = applySnapshotCursor(partial.state, S1, 3)
  assert.equal(stale.action, "ignore")
  assert.equal(stale.reason, "stale_revision")
  assert.equal(stale.state.appliedCursor, 4)

  // Catch-up snapshot at 5 clears needsSync.
  const caught = applySnapshotCursor(partial.state, S1, 5)
  assert.equal(caught.state.appliedCursor, 5)
  assert.equal(caught.state.needsSync, false)

  // Cross-stream snapshot switch resets sequence without comparing against old stream seq.
  const crossSnap = applySnapshotCursor(caught.state, S2, 1)
  assert.equal(crossSnap.action, "refresh")
  assert.equal(crossSnap.state.stream, S2)
  assert.equal(crossSnap.state.appliedCursor, 1)
  assert.equal(crossSnap.state.needsSync, false)

  // Gap (fromSeq 3 > 2) triggers reset and clears appliedCursor.
  const gap = applyBatch(crossSnap.state, { stream: S2, fromSeq: 3, toSeq: 3, events: [ev(3)] })
  assert.equal(gap.action, "reset")
  assert.equal(gap.reason, "gap")
  assert.equal(gap.state.stream, "")
  assert.equal(gap.state.needsSync, true)

  // Stream change on batch triggers reset.
  const switched = applyBatch(crossSnap.state, { stream: S1, fromSeq: 1, toSeq: 1, events: [ev(1)] })
  assert.equal(switched.action, "reset")
  assert.equal(switched.reason, "stream_changed")

  // initial_sync never advances appliedCursor without a complete snapshot.
  const initStep = applyInitialSync(emptyStreamState(), S1, 9)
  assert.equal(initStep.action, "refresh")
  assert.equal(initStep.state.appliedCursor, 0)
  assert.equal(initStep.state.pendingCursor, 9)
  assert.equal(initStep.state.needsSync, true)

  // Explicit reset clears cursor and sets needsSync=true.
  const reset = applyReset({ reason: "cursor_expired", stream: S1, watermark: 120 })
  assert.equal(reset.action, "reset")
  assert.equal(reset.reason, "cursor_expired")
  assert.equal(reset.state.appliedCursor, 0)
  assert.equal(reset.state.needsSync, true)
})

test("SSE parser handles LF, split CRLF, split UTF-8, multi-frame chunks, discards incomplete EOF, validates payloads and bounds buffer", async () => {
  const origFetch = globalThis.fetch
  const enc = new TextEncoder()
  const json = '{"reason":"snapshot_truncated","totalCount":65,"limit":64}'
  try {
    // 1. LF, 2. split CRLF (Appendix C), 3. no-end discarded on EOF, 4. multi-frame in one chunk.
    for (const [label, chunks, want] of [
      ["lf", [enc.encode("event: reset\ndata: " + json + "\n\n")], ["snapshot_truncated"]],
      ["crlf-split", [enc.encode("event: reset\r\ndata: " + json + "\r\n\r"), enc.encode("\nevent: reset\r\ndata: " + json + "\r\n\r\n")], ["snapshot_truncated", "snapshot_truncated"]],
      ["no-end", [enc.encode("event: reset\ndata: " + json)], []],
      ["multi-frame", [enc.encode(": hb\n\nevent: reset\ndata: " + json + "\n\nevent: reset\ndata: {\"reason\":\"gap\"}\n\n")], ["snapshot_truncated", "gap"]],
    ]) {
      const replies = []
      let hbs = 0
      globalThis.fetch = async () => new Response(new ReadableStream({
        start(c) {
          for (const ch of chunks) c.enqueue(ch)
          c.close()
        },
      }), { headers: { "content-type": "text/event-stream; charset=utf-8" } })
      await subscribeRunEvents("demo", "", new AbortController().signal, {
        onHeartbeat() { hbs++ },
        onBatch() { replies.push("unexpected_batch") },
        onReset(r) { replies.push(r.reason) },
      })
      assert.deepEqual(replies, want, label)
      if (label === "multi-frame") assert.equal(hbs, 1)
    }

    // Split UTF-8 multi-byte character inside JSON string field.
    const utf8Bytes = enc.encode('event: reset\ndata: {"reason":"ok_✓"}\n\n')
    const splitAt = utf8Bytes.indexOf(0xe2) + 1
    const utf8Replies = []
    globalThis.fetch = async () => new Response(new ReadableStream({
      start(c) {
        c.enqueue(utf8Bytes.slice(0, splitAt))
        c.enqueue(utf8Bytes.slice(splitAt))
        c.close()
      },
    }), { headers: { "content-type": "text/event-stream" } })
    await subscribeRunEvents("demo", "", new AbortController().signal, {
      onBatch() {},
      onReset(r) { utf8Replies.push(r.reason) },
    })
    assert.deepEqual(utf8Replies, ["ok_✓"])

    // Invalid content-type rejected before parsing.
    globalThis.fetch = async () => new Response("nope", { headers: { "content-type": "text/plain" } })
    await assert.rejects(
      () => subscribeRunEvents("demo", "", new AbortController().signal, { onBatch() {}, onReset() {} }),
      err => err instanceof ApiError && err.code === "invalid_content_type",
    )

    // Invalid batch missing required fields emits invalid_frame reset without calling onBatch.
    const badReplies = []
    let sawBatch = false
    globalThis.fetch = async () => new Response(new ReadableStream({
      start(c) {
        c.enqueue(enc.encode('event: batch\ndata: {"stream":"s","fromSeq":1,"toSeq":1,"events":[{"seq":1}]}\n\n'))
        c.close()
      },
    }), { headers: { "content-type": "text/event-stream" } })
    await subscribeRunEvents("demo", "", new AbortController().signal, {
      onBatch() { sawBatch = true },
      onReset(r) { badReplies.push(r.reason) },
    })
    assert.equal(sawBatch, false)
    assert.deepEqual(badReplies, ["invalid_frame"])

    // Oversized unterminated frame triggers frame_too_large reset and exits.
    const bigReplies = []
    globalThis.fetch = async () => new Response(new ReadableStream({
      start(c) {
        c.enqueue(enc.encode("data: " + "x".repeat(260 * 1024)))
        c.close()
      },
    }), { headers: { "content-type": "text/event-stream" } })
    await subscribeRunEvents("demo", "", new AbortController().signal, {
      onBatch() {},
      onReset(r) { bigReplies.push(r.reason) },
    })
    assert.deepEqual(bigReplies, ["frame_too_large"])

    // Retry-After parsing (numeric seconds, HTTP date, clamping).
    assert.equal(parseRetryAfterMs("5"), 5000)
    assert.equal(parseRetryAfterMs("120"), 30_000)
    assert.equal(parseRetryAfterMs("invalid"), undefined)
    const now = Date.parse("2026-12-27T22:00:00Z")
    assert.equal(parseRetryAfterMs("Sun, 27 Dec 2026 22:00:03 GMT", now), 3000)
  } finally {
    globalThis.fetch = origFetch
  }
})
