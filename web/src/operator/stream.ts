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

// StreamCursorState separates the last complete snapshot applied to the UI
// (stream / appliedCursor, used for Last-Event-ID) from the highest contiguous
// SSE watermark observed while a snapshot refresh is still pending.
export interface StreamCursorState {
  stream: string
  appliedCursor: number
  pendingStream: string
  pendingCursor: number
  needsSync: boolean
  seen: number[]
}

export type StreamStep =
  | { action: "ignore"; reason: "duplicate" | "stale_revision"; state: StreamCursorState }
  | { action: "refresh"; newEvents: StreamEventItem[]; state: StreamCursorState }
  | { action: "reset"; reason: string; state: StreamCursorState }

export function emptyStreamState(): StreamCursorState {
  return {
    stream: "",
    appliedCursor: 0,
    pendingStream: "",
    pendingCursor: 0,
    needsSync: false,
    seen: [],
  }
}

export function formatLastEventID(state: StreamCursorState): string {
  return state.stream ? `${state.stream}:${state.appliedCursor}` : ""
}

// applySnapshotCursor advances appliedCursor only for a complete snapshot
// belonging to the active stream (or a newly declared stream after reset/switch).
// Older watermarks on the same stream are ignored as stale. Never compare seqs
// across different stream UUIDs.
export function applySnapshotCursor(
  state: StreamCursorState,
  stream: string,
  watermark: number,
): StreamStep {
  if (!Number.isSafeInteger(watermark) || watermark < 0) {
    return { action: "reset", reason: "invalid_snapshot", state: { ...emptyStreamState(), needsSync: true } }
  }
  if (!stream) {
    if (state.pendingStream !== "" || (state.stream !== "" && state.appliedCursor > 0)) {
      return { action: "ignore", reason: "stale_revision", state }
    }
    return { action: "refresh", newEvents: [], state: emptyStreamState() }
  }
  if (state.stream === stream && watermark < state.appliedCursor) {
    return { action: "ignore", reason: "stale_revision", state }
  }
  const samePending = state.pendingStream === stream
  const nextPendingCursor = samePending ? Math.max(state.pendingCursor, watermark) : watermark
  const stillBehind = samePending && watermark < state.pendingCursor
  const next: StreamCursorState = {
    stream,
    appliedCursor: watermark,
    pendingStream: stream,
    pendingCursor: nextPendingCursor,
    needsSync: stillBehind,
    seen: state.stream === stream ? state.seen.filter(s => s <= nextPendingCursor) : [],
  }
  return { action: "refresh", newEvents: [], state: next }
}

// applyBatch tracks received SSE events without advancing appliedCursor.
// Replayed events above appliedCursor still request a snapshot refresh until
// a complete snapshot confirms them. Gaps or stream changes force reset.
export function applyBatch(state: StreamCursorState, batch: StreamBatch): StreamStep {
  if (
    !batch.stream ||
    !Array.isArray(batch.events) ||
    batch.events.length === 0 ||
    !Number.isSafeInteger(batch.fromSeq) ||
    !Number.isSafeInteger(batch.toSeq) ||
    batch.fromSeq < 1 ||
    batch.toSeq < batch.fromSeq
  ) {
    return { action: "reset", reason: "invalid_batch", state: { ...emptyStreamState(), needsSync: true } }
  }
  const effectiveStream = state.pendingStream || state.stream
  if (effectiveStream && batch.stream !== effectiveStream) {
    return { action: "reset", reason: "stream_changed", state: { ...emptyStreamState(), needsSync: true } }
  }
  if (state.stream === batch.stream && batch.toSeq <= state.appliedCursor && !state.needsSync) {
    return { action: "ignore", reason: "duplicate", state }
  }
  let expected = batch.fromSeq
  const nextSeen = new Set(state.pendingStream === batch.stream || state.stream === batch.stream ? state.seen : [])
  for (const ev of batch.events) {
    if (!ev || !Number.isSafeInteger(ev.seq) || ev.seq !== expected) {
      return { action: "reset", reason: "gap", state: { ...emptyStreamState(), needsSync: true } }
    }
    expected++
  }
  if (expected - 1 !== batch.toSeq) {
    return { action: "reset", reason: "gap", state: { ...emptyStreamState(), needsSync: true } }
  }
  // If we reconnected using appliedCursor after a failed refresh, the server may
  // legitimately replay events up to pendingCursor. Ensure we keep needsSync=true
  // and request a snapshot refresh instead of ignoring them as duplicates.
  const effectiveCursor = state.pendingStream === batch.stream ? state.pendingCursor : state.stream === batch.stream ? state.appliedCursor : 0
  if (batch.toSeq <= effectiveCursor) {
    if (state.stream === batch.stream && batch.toSeq <= state.appliedCursor) {
      return { action: "ignore", reason: "duplicate", state }
    }
    return { action: "refresh", newEvents: [], state: { ...state, needsSync: true } }
  }
  const startSeq = effectiveCursor + 1
  if (batch.fromSeq > startSeq) {
    return { action: "reset", reason: "gap", state: { ...emptyStreamState(), needsSync: true } }
  }
  const unseen: StreamEventItem[] = []
  for (const ev of batch.events) {
    if (ev.seq > effectiveCursor && !nextSeen.has(ev.seq)) {
      nextSeen.add(ev.seq)
      unseen.push(ev)
    }
  }
  const trimmed = [...nextSeen].sort((a, b) => a - b).slice(-128)
  return {
    action: "refresh",
    newEvents: unseen,
    state: {
      stream: state.stream,
      appliedCursor: state.appliedCursor,
      pendingStream: batch.stream,
      pendingCursor: batch.toSeq,
      needsSync: true,
      seen: trimmed,
    },
  }
}

export function applyInitialSync(
  state: StreamCursorState,
  stream: string,
  watermark: number,
): StreamStep {
  if (!Number.isSafeInteger(watermark) || watermark < 0) {
    return { action: "reset", reason: "invalid_initial_sync", state: { ...emptyStreamState(), needsSync: true } }
  }
  if (!stream) {
    if (state.stream !== "" || state.pendingStream !== "") {
      return { action: "reset", reason: "stream_changed", state: { ...emptyStreamState(), needsSync: true } }
    }
    return { action: "ignore", reason: "duplicate", state }
  }
  if (state.stream && state.stream !== stream) {
    return { action: "reset", reason: "stream_changed", state: { ...emptyStreamState(), needsSync: true } }
  }
  if (state.stream === stream && watermark <= state.appliedCursor && !state.needsSync) {
    return { action: "ignore", reason: "duplicate", state }
  }
  // Never advance appliedCursor from initial_sync alone; require a full snapshot.
  const nextPending = state.pendingStream === stream ? Math.max(state.pendingCursor, watermark) : watermark
  return {
    action: "refresh",
    newEvents: [],
    state: {
      stream: state.stream,
      appliedCursor: state.appliedCursor,
      pendingStream: stream,
      pendingCursor: nextPending,
      needsSync: true,
      seen: state.stream === stream ? state.seen : [],
    },
  }
}

export function applyReset(reset: StreamReset): StreamStep {
  return {
    action: "reset",
    reason: reset.reason || "reset",
    state: { ...emptyStreamState(), needsSync: true },
  }
}
