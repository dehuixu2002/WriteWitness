export interface StreamEventItem {
  seq: number
  operation: string
  stage: number
  kind: string
  occurredUs: number
  window: string
  changes: number
  reason: string
}

export interface StreamBatch {
  stream: string
  fromSeq: number
  toSeq: number
  events: StreamEventItem[]
}

export interface StreamReset {
  reason: string
  stream?: string
  watermark?: number
  totalCount?: number
  limit?: number
}

export interface StreamCursorState {
  stream: string
  cursor: number
  seen: number[]
}

export type StreamStep =
  | { action: "ignore"; reason: "duplicate" | "stale_revision"; state: StreamCursorState }
  | { action: "refresh"; newEvents: StreamEventItem[]; state: StreamCursorState }
  | { action: "reset"; reason: string; state: StreamCursorState }

export function emptyStreamState(): StreamCursorState {
  return { stream: "", cursor: 0, seen: [] }
}

export function formatLastEventID(state: StreamCursorState): string {
  return state.stream ? `${state.stream}:${state.cursor}` : ""
}

// applySnapshot advances the cursor only when the snapshot matches or starts a
// new stream; older watermarks on the same stream are ignored as stale.
export function applySnapshotCursor(
  state: StreamCursorState,
  stream: string,
  watermark: number,
): StreamStep {
  if (!stream) {
    return { action: "refresh", newEvents: [], state: { stream: "", cursor: 0, seen: [] } }
  }
  if (state.stream === stream && watermark < state.cursor) {
    return { action: "ignore", reason: "stale_revision", state }
  }
  const next: StreamCursorState = {
    stream,
    cursor: watermark,
    seen: state.stream === stream ? state.seen.filter(s => s <= watermark) : [],
  }
  return { action: "refresh", newEvents: [], state: next }
}

// applyBatch merges one atomic server batch, ignoring duplicate/replayed frames
// and forcing a snapshot reset on stream changes, gaps or invalid sequence ordering.
export function applyBatch(state: StreamCursorState, batch: StreamBatch): StreamStep {
  if (!batch.stream || !Array.isArray(batch.events) || batch.events.length === 0) {
    return { action: "reset", reason: "invalid_batch", state: emptyStreamState() }
  }
  if (state.stream && batch.stream !== state.stream) {
    return { action: "reset", reason: "stream_changed", state: emptyStreamState() }
  }
  if (state.stream === batch.stream && batch.toSeq <= state.cursor) {
    return { action: "ignore", reason: "duplicate", state }
  }
  const startSeq = state.stream === batch.stream ? state.cursor + 1 : 1
  if (batch.fromSeq > startSeq) {
    return { action: "reset", reason: "gap", state: emptyStreamState() }
  }
  let expected = batch.fromSeq
  const unseen: StreamEventItem[] = []
  const nextSeen = new Set(state.stream === batch.stream ? state.seen : [])
  for (const ev of batch.events) {
    if (ev.seq !== expected) {
      return { action: "reset", reason: "gap", state: emptyStreamState() }
    }
    expected++
    if (state.stream !== batch.stream || ev.seq > state.cursor) {
      if (!nextSeen.has(ev.seq)) {
        nextSeen.add(ev.seq)
        unseen.push(ev)
      }
    }
  }
  if (expected - 1 !== batch.toSeq) {
    return { action: "reset", reason: "gap", state: emptyStreamState() }
  }
  const trimmed = [...nextSeen].sort((a, b) => a - b).slice(-128)
  return {
    action: "refresh",
    newEvents: unseen,
    state: { stream: batch.stream, cursor: batch.toSeq, seen: trimmed },
  }
}

export function applyReset(reset: StreamReset): StreamStep {
  return {
    action: "reset",
    reason: reset.reason || "reset",
    state: emptyStreamState(),
  }
}
