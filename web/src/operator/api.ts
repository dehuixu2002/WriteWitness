import type { StreamBatch, StreamReset } from "./stream"

export interface SessionInfo {
  csrfToken: string
  operator: string
  workspace: string
  expiresAt: string
}

export interface SnapshotItem {
  operation: string
  version: number
  state: string
  disposition?: string
  task: string
  slot: string
  expiresAt: string
  activePolicy: number
}

export interface RunSnapshot {
  run: string
  workspace: string
  stream: string
  watermark: number
  totalCount: number
  limit: number
  complete: boolean
  sessionExpires: string
  items: SnapshotItem[]
}

export interface Enrollment {
  workspace: string
  subject: string
  role: string
  run: string
  task: string
  slot: string
  route: string
  toolRevision: string
  verifier: string
  targetVersion: number
  policyEpoch: number
  expiresAt: number
}

export interface OperationDetail {
  operation: string
  version: number
  state: string
  disposition?: string
  sessionExpires: string
  taskExpires: string
  activePolicy: number
  enrollment: Enrollment
  ticket: string
  visibility: string
  body: string
  bodyQuoted: string
  bodyBytes: number
}

export interface DecisionResult {
  operation: string
  version: number
  state: string
}

export interface AcknowledgementResult {
  operation: string
  version: number
  state: string
  disposition: string
}

export class ApiError extends Error {
  status: number
  code: string
  retryAfterMs?: number
  constructor(status: number, code: string, retryAfterMs?: number) {
    super(code)
    this.name = "ApiError"
    this.status = status
    this.code = code
    if (retryAfterMs !== undefined) this.retryAfterMs = retryAfterMs
  }
}

export function parseRetryAfterMs(header: string | null, nowMs: number = Date.now()): number | undefined {
  if (!header) return undefined
  const trimmed = header.trim()
  if (/^[0-9]{1,6}$/.test(trimmed)) {
    return Math.min(30_000, Math.max(0, Number(trimmed) * 1000))
  }
  const dateMs = Date.parse(trimmed)
  if (!Number.isNaN(dateMs)) {
    return Math.min(30_000, Math.max(0, dateMs - nowMs))
  }
  return undefined
}

async function readErrorCode(res: Response): Promise<string> {
  try {
    const parsed = (await res.json()) as { error?: unknown }
    if (typeof parsed?.error === "string" && parsed.error.length > 0 && parsed.error.length <= 64) {
      return parsed.error
    }
  } catch {
    // Response may be empty or non-JSON on proxy/network faults.
  }
  return "request_failed"
}

async function request(path: string, init: RequestInit): Promise<Response> {
  const res = await fetch(path, {
    ...init,
    credentials: "same-origin",
    cache: "no-store",
  })
  if (!res.ok) {
    throw new ApiError(res.status, await readErrorCode(res), parseRetryAfterMs(res.headers.get("Retry-After")))
  }
  return res
}

export async function createSession(token: string): Promise<SessionInfo> {
  const res = await request("/api/v1/session", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ token }),
  })
  return (await res.json()) as SessionInfo
}

export async function deleteSession(csrfToken: string): Promise<void> {
  await request("/api/v1/session", {
    method: "DELETE",
    headers: { "X-CSRF-Token": csrfToken },
  })
}

export async function fetchSnapshot(run: string): Promise<RunSnapshot> {
  const res = await request(`/api/v1/runs/${encodeURIComponent(run)}/snapshot`, {
    method: "GET",
  })
  return (await res.json()) as RunSnapshot
}

export async function fetchOperation(handle: string): Promise<{ detail: OperationDetail; etag: string }> {
  const res = await request(`/api/v1/operations/${encodeURIComponent(handle)}`, {
    method: "GET",
  })
  const detail = (await res.json()) as OperationDetail
  const etag = res.headers.get("ETag") || `"${detail.version}"`
  return { detail, etag }
}

export async function submitDecision(
  handle: string,
  version: number,
  action: "approve" | "reject",
  csrfToken: string,
): Promise<{ result: DecisionResult; etag: string }> {
  const res = await request(`/api/v1/operations/${encodeURIComponent(handle)}/decision`, {
    method: "POST",
    headers: {
      "Content-Type": "application/json",
      "X-CSRF-Token": csrfToken,
      "If-Match": `"${version}"`,
    },
    body: JSON.stringify({ action }),
  })
  const result = (await res.json()) as DecisionResult
  return { result, etag: res.headers.get("ETag") || `"${result.version}"` }
}

export async function submitAcknowledgement(
  handle: string,
  version: number,
  csrfToken: string,
): Promise<{ result: AcknowledgementResult; etag: string }> {
  const res = await request(`/api/v1/operations/${encodeURIComponent(handle)}/acknowledgement`, {
    method: "POST",
    headers: {
      "Content-Type": "application/json",
      "X-CSRF-Token": csrfToken,
      "If-Match": `"${version}"`,
    },
    body: "{}",
  })
  const result = (await res.json()) as AcknowledgementResult
  return { result, etag: res.headers.get("ETag") || `"${result.version}"` }
}

export interface StreamHandlers {
  onBatch: (batch: StreamBatch) => void
  onReset: (reset: StreamReset) => void
  onHeartbeat?: () => void
}

const MAX_SSE_BUFFER_CHARS = 256 * 1024

function isValidBatch(value: unknown): value is StreamBatch {
  if (!value || typeof value !== "object") return false
  const b = value as Record<string, unknown>
  if (typeof b.stream !== "string" || b.stream.length === 0) return false
  if (typeof b.fromSeq !== "number" || !Number.isSafeInteger(b.fromSeq) || b.fromSeq < 1) return false
  if (typeof b.toSeq !== "number" || !Number.isSafeInteger(b.toSeq) || b.toSeq < b.fromSeq) return false
  if (!Array.isArray(b.events) || b.events.length === 0) return false
  for (const item of b.events) {
    if (!item || typeof item !== "object") return false
    const ev = item as Record<string, unknown>
    if (typeof ev.seq !== "number" || !Number.isSafeInteger(ev.seq) || ev.seq < 1) return false
    if (typeof ev.operation !== "string" || ev.operation.length === 0) return false
    if (typeof ev.kind !== "string" || ev.kind.length === 0) return false
  }
  return true
}

function isValidReset(value: unknown): value is StreamReset {
  if (!value || typeof value !== "object") return false
  const r = value as Record<string, unknown>
  if (typeof r.reason !== "string" || r.reason.length === 0) return false
  if (r.stream !== undefined && typeof r.stream !== "string") return false
  if (r.watermark !== undefined && (typeof r.watermark !== "number" || !Number.isSafeInteger(r.watermark) || r.watermark < 0)) return false
  if (r.totalCount !== undefined && (typeof r.totalCount !== "number" || !Number.isSafeInteger(r.totalCount) || r.totalCount < 0)) return false
  if (r.limit !== undefined && (typeof r.limit !== "number" || !Number.isSafeInteger(r.limit) || r.limit < 0)) return false
  return true
}

export async function subscribeRunEvents(
  run: string,
  lastEventID: string,
  signal: AbortSignal,
  handlers: StreamHandlers,
): Promise<void> {
  const headers: Record<string, string> = { Accept: "text/event-stream" }
  if (lastEventID) headers["Last-Event-ID"] = lastEventID
  const res = await request(`/api/v1/runs/${encodeURIComponent(run)}/events`, {
    method: "GET",
    headers,
    signal,
  })
  const contentType = (res.headers.get("Content-Type") || "").toLowerCase()
  if (!contentType.includes("text/event-stream")) {
    throw new ApiError(res.status, "invalid_content_type")
  }
  const body = res.body
  if (!body) {
    throw new ApiError(res.status, "stream_unavailable")
  }
  const reader = body.getReader()
  const decoder = new TextDecoder()
  let buf = ""
  let carryCR = false
  const appendNormalized = (raw: string) => {
    let text = carryCR ? "\r" + raw : raw
    carryCR = text.endsWith("\r")
    if (carryCR) text = text.slice(0, -1)
    buf += text.replace(/\r\n|\r/g, "\n")
  }
  const dispatch = (block: string) => {
    let event = ""
    const dataLines: string[] = []
    for (const rawLine of block.split("\n")) {
      if (rawLine.startsWith(":")) {
        handlers.onHeartbeat?.()
        continue
      }
      if (rawLine.startsWith("event:")) {
        event = rawLine.slice(6).trim()
      } else if (rawLine.startsWith("data:")) {
        dataLines.push(rawLine.slice(5).trimStart())
      }
    }
    if (!event || dataLines.length === 0) return
    let parsed: unknown
    try {
      parsed = JSON.parse(dataLines.join("\n"))
    } catch {
      handlers.onReset({ reason: "invalid_frame" })
      return
    }
    if (event === "batch") {
      if (!isValidBatch(parsed)) {
        handlers.onReset({ reason: "invalid_frame" })
        return
      }
      handlers.onBatch(parsed)
    } else if (event === "reset") {
      if (!isValidReset(parsed)) {
        handlers.onReset({ reason: "invalid_frame" })
        return
      }
      handlers.onReset(parsed)
    }
  }
  try {
    while (true) {
      const { value, done } = await reader.read()
      if (done) {
        // Per SSE framing rules, discard any incomplete trailing block lacking a blank-line delimiter.
        break
      }
      appendNormalized(decoder.decode(value, { stream: true }))
      if (buf.length > MAX_SSE_BUFFER_CHARS) {
        handlers.onReset({ reason: "frame_too_large" })
        return
      }
      let sep = buf.indexOf("\n\n")
      while (sep !== -1) {
        const block = buf.slice(0, sep)
        buf = buf.slice(sep + 2)
        if (block.length > 0) dispatch(block)
        sep = buf.indexOf("\n\n")
      }
    }
  } finally {
    try {
      await reader.cancel()
    } catch {
      // Stream may already be closed or aborted.
    }
  }
}
