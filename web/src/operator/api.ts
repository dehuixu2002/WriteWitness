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
  constructor(status: number, code: string) {
    super(code)
    this.name = "ApiError"
    this.status = status
    this.code = code
  }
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
    throw new ApiError(res.status, await readErrorCode(res))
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
