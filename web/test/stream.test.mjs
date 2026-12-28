import { test } from "node:test"
import assert from "node:assert/strict"
import {
  applyBatch,
  applyReset,
  applySnapshotCursor,
  emptyStreamState,
  formatLastEventID,
} from "../src/operator/stream.ts"

const S1 = "11111111-1111-4111-8111-111111111111"
const S2 = "22222222-2222-4222-8222-222222222222"

const ev = (seq, kind = "proposal.created") => ({
  seq, operation: "33333333-3333-4333-8333-333333333333", stage: seq, kind,
  occurredUs: seq * 10, window: "", changes: -1, reason: "",
})

test("stream reducer handles duplicate, overlap, gap, stream change, stale snapshot and reset", () => {
  let step = applySnapshotCursor(emptyStreamState(), S1, 2)
  assert.equal(step.state.cursor, 2)
  assert.equal(formatLastEventID(step.state), `${S1}:2`)

  // Duplicate batch (already seen up to 2).
  step = applyBatch(step.state, { stream: S1, fromSeq: 1, toSeq: 2, events: [ev(1), ev(2)] })
  assert.equal(step.action, "ignore")
  assert.equal(step.reason, "duplicate")
  assert.equal(step.state.cursor, 2)

  // Overlapping batch delivering 2..4 advances cursor to 4 and keeps only unseen 3..4.
  step = applyBatch(step.state, { stream: S1, fromSeq: 2, toSeq: 4, events: [ev(2), ev(3, "review.approved"), ev(4, "dispatch.claimed")] })
  assert.equal(step.action, "refresh")
  assert.deepEqual(step.newEvents.map(e => e.seq), [3, 4])
  assert.equal(step.state.cursor, 4)

  // Stale snapshot from earlier watermark 3 on the same stream is ignored.
  const stale = applySnapshotCursor(step.state, S1, 3)
  assert.equal(stale.action, "ignore")
  assert.equal(stale.reason, "stale_revision")
  assert.equal(stale.state.cursor, 4)

  // Gap (fromSeq 6 > 5) triggers reset and clears cursor.
  const gap = applyBatch(step.state, { stream: S1, fromSeq: 6, toSeq: 6, events: [ev(6)] })
  assert.equal(gap.action, "reset")
  assert.equal(gap.reason, "gap")
  assert.equal(gap.state.stream, "")

  // Stream change triggers reset.
  const switched = applyBatch(step.state, { stream: S2, fromSeq: 1, toSeq: 1, events: [ev(1)] })
  assert.equal(switched.action, "reset")
  assert.equal(switched.reason, "stream_changed")

  // Explicit reset (e.g. cursor_expired / snapshot_truncated) clears cursor.
  const reset = applyReset({ reason: "cursor_expired", stream: S1, watermark: 120 })
  assert.equal(reset.action, "reset")
  assert.equal(reset.reason, "cursor_expired")
  assert.equal(reset.state.cursor, 0)
})
