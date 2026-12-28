import { useCallback, useEffect, useRef, useState } from "react"
import { createRoot } from "react-dom/client"
import {
  ApiError,
  createSession,
  deleteSession,
  fetchOperation,
  fetchSnapshot,
  submitAcknowledgement,
  submitDecision,
  type OperationDetail,
  type RunSnapshot,
  type SessionInfo,
} from "./api"
import {
  RUN_ID_PATTERN,
  filterItems,
  revealWhitespace,
  safeTimestamp,
  shortHandle,
  stateSummary,
  type QueueFilter,
} from "./state"
import "./operator.css"

type Tone = "info" | "success" | "warning" | "error"
type SubmitPhase = "idle" | "sending" | "verifying"

interface ServerState {
  session: SessionInfo | null
  snapshot: RunSnapshot | null
  detail: OperationDetail | null
  detailEtag: string
}

interface SubmittingState {
  handle: string
  action: "approve" | "reject" | "acknowledge" | ""
  phase: SubmitPhase
}

function Badge({ state, label }: { state: string; label?: string }) {
  return <span className={"badge state-" + state}>{label ?? state}</span>
}

function OperatorApp() {
  // Bucket 1: Authoritative server state. Never apply optimistic approval updates.
  const [server, setServer] = useState<ServerState>({
    session: null,
    snapshot: null,
    detail: null,
    detailEtag: "",
  })
  // Bucket 2: In-flight submission tracking.
  const [submitting, setSubmitting] = useState<SubmittingState>({
    handle: "",
    action: "",
    phase: "idle",
  })
  // Bucket 3: Local UI navigation, filter and status feedback.
  const [tokenInput, setTokenInput] = useState("")
  const [runInput, setRunInput] = useState("ww13-demo")
  const [activeRun, setActiveRun] = useState("ww13-demo")
  const [filter, setFilter] = useState<QueueFilter>("all")
  const [selectedHandle, setSelectedHandle] = useState("")
  const [mobileView, setMobileView] = useState<"queue" | "detail">("queue")
  const [detailUnavailable, setDetailUnavailable] = useState(false)
  const [notice, setNotice] = useState<{ tone: Tone; text: string } | null>(null)
  const [enrolling, setEnrolling] = useState(false)

  // Monotonic counters prevent late older GET responses from replacing newer state.
  const snapSeq = useRef(0)
  const detailSeq = useRef(0)
  const queueRefs = useRef<Map<string, HTMLButtonElement>>(new Map())
  const detailHeadingRef = useRef<HTMLHeadingElement | null>(null)
  const shouldRestoreFocus = useRef(false)
  const shouldFocusDetail = useRef(false)

  const clearAuth = useCallback((text: string) => {
    snapSeq.current++
    detailSeq.current++
    setServer({ session: null, snapshot: null, detail: null, detailEtag: "" })
    setSubmitting({ handle: "", action: "", phase: "idle" })
    setSelectedHandle("")
    setDetailUnavailable(false)
    setMobileView("queue")
    setNotice({ tone: "warning", text })
  }, [])

  const loadSnapshot = useCallback(
    async (run: string) => {
      if (!RUN_ID_PATTERN.test(run)) {
        setNotice({ tone: "error", text: "Invalid run identifier." })
        return null
      }
      const seq = ++snapSeq.current
      try {
        const snap = await fetchSnapshot(run)
        if (seq !== snapSeq.current) return null
        setServer(prev => ({ ...prev, snapshot: snap }))
        setActiveRun(run)
        return snap
      } catch (err) {
        if (seq !== snapSeq.current) return null
        if (err instanceof ApiError && err.status === 401) {
          clearAuth("Session expired or revoked. Enroll again to continue.")
          return null
        }
        setNotice({ tone: "error", text: "Unable to load the approval queue." })
        return null
      }
    },
    [clearAuth],
  )

  const loadDetail = useCallback(
    async (handle: string, moveFocus: boolean) => {
      const seq = ++detailSeq.current
      setSelectedHandle(handle)
      setDetailUnavailable(false)
      if (moveFocus) {
        setMobileView("detail")
        shouldFocusDetail.current = true
      }
      try {
        const { detail, etag } = await fetchOperation(handle)
        if (seq !== detailSeq.current) return null
        setServer(prev => ({ ...prev, detail, detailEtag: etag }))
        return detail
      } catch (err) {
        if (seq !== detailSeq.current) return null
        if (err instanceof ApiError && err.status === 401) {
          clearAuth("Session expired or revoked. Enroll again to continue.")
          return null
        }
        if (err instanceof ApiError && err.status === 404) {
          setServer(prev => ({ ...prev, detail: null, detailEtag: "" }))
          setDetailUnavailable(true)
          setNotice({ tone: "warning", text: "Operation unavailable." })
          return null
        }
        setNotice({ tone: "error", text: "Unable to load operation details." })
        return null
      }
    },
    [clearAuth],
  )

  useEffect(() => {
    if (shouldFocusDetail.current && detailHeadingRef.current) {
      shouldFocusDetail.current = false
      detailHeadingRef.current.focus()
    }
  }, [server.detail, detailUnavailable, mobileView])

  useEffect(() => {
    if (shouldRestoreFocus.current && mobileView === "queue") {
      shouldRestoreFocus.current = false
      queueRefs.current.get(selectedHandle)?.focus()
    }
  }, [mobileView, selectedHandle])

  const backToQueue = useCallback(() => {
    shouldRestoreFocus.current = true
    setMobileView("queue")
  }, [])

  const handleEnroll = async (ev: React.FormEvent) => {
    ev.preventDefault()
    const trimmedToken = tokenInput.trim()
    const trimmedRun = runInput.trim()
    if (!trimmedToken) {
      setNotice({ tone: "error", text: "Enter a one-time enrollment token." })
      return
    }
    if (!RUN_ID_PATTERN.test(trimmedRun)) {
      setNotice({ tone: "error", text: "Enter a valid run identifier." })
      return
    }
    setEnrolling(true)
    setNotice(null)
    try {
      const session = await createSession(trimmedToken)
      setTokenInput("")
      setServer({ session, snapshot: null, detail: null, detailEtag: "" })
      setActiveRun(trimmedRun)
      setNotice({ tone: "info", text: `Signed in to workspace ${session.workspace}.` })
      const snap = await fetchSnapshot(trimmedRun)
      setServer(prev => ({ ...prev, snapshot: snap }))
      if (snap.items.length > 0) {
        await loadDetail(snap.items[0].operation, false)
      }
    } catch (err) {
      setTokenInput("")
      if (err instanceof ApiError && err.status === 401) {
        setNotice({ tone: "error", text: "Enrollment token is invalid, expired, or already used." })
      } else if (err instanceof ApiError && err.status === 403) {
        setNotice({ tone: "error", text: "Origin rejected by the operator API." })
      } else {
        setNotice({ tone: "error", text: "Unable to start an operator session." })
      }
    } finally {
      setEnrolling(false)
    }
  }

  const handleSignOut = async () => {
    const csrf = server.session?.csrfToken
    if (csrf) {
      try {
        await deleteSession(csrf)
      } catch {
        // Clear local state regardless of transport outcome.
      }
    }
    clearAuth("Signed out. Private approval data cleared.")
  }

  const handleMutate = async (action: "approve" | "reject" | "acknowledge") => {
    const { session, detail } = server
    if (!session || !detail || submitting.phase !== "idle") return
    const submittedHandle = detail.operation
    const submittedVersion = detail.version
    setSubmitting({ handle: submittedHandle, action, phase: "sending" })
    setNotice({ tone: "info", text: "Submitting request to the server…" })
    try {
      if (action === "acknowledge") {
        await submitAcknowledgement(submittedHandle, submittedVersion, session.csrfToken)
        const refreshed = await loadDetail(submittedHandle, false)
        await loadSnapshot(activeRun)
        if (refreshed) {
          setNotice({
            tone: "success",
            text: `Acknowledgement saved (v${refreshed.version}). Outcome remains ${refreshed.state}.`,
          })
        }
      } else {
        await submitDecision(submittedHandle, submittedVersion, action, session.csrfToken)
        const refreshed = await loadDetail(submittedHandle, false)
        await loadSnapshot(activeRun)
        if (refreshed) {
          setNotice({
            tone: "success",
            text: `Decision saved: ${refreshed.state} (v${refreshed.version}).`,
          })
        }
      }
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        clearAuth("Session expired or revoked. Enroll again to continue.")
        return
      }
      if (err instanceof ApiError && err.status === 404) {
        setServer(prev => ({ ...prev, detail: null, detailEtag: "" }))
        setDetailUnavailable(true)
        setNotice({ tone: "warning", text: "Operation unavailable." })
        return
      }
      if (err instanceof ApiError && err.status === 412) {
        setNotice({ tone: "warning", text: "Decision not saved — this card changed in another session. Refreshed latest state." })
        await loadDetail(submittedHandle, false)
        await loadSnapshot(activeRun)
        return
      }
      if (err instanceof ApiError && err.status === 409) {
        setNotice({ tone: "warning", text: "This approval window expired before the request completed." })
        await loadDetail(submittedHandle, false)
        await loadSnapshot(activeRun)
        return
      }
      if (err instanceof ApiError && err.status === 403) {
        setNotice({
          tone: "error",
          text:
            err.code === "out_of_scope"
              ? "Action denied: proposal is outside the approved policy scope."
              : "Request rejected by CSRF or origin protection.",
        })
        return
      }
      // Network loss or 5xx: NEVER resend automatically. Verify authoritative server state via GET.
      setSubmitting({ handle: submittedHandle, action, phase: "verifying" })
      setNotice({ tone: "warning", text: "Response lost. Checking saved status from the server…" })
      const refreshed = await loadDetail(submittedHandle, false)
      await loadSnapshot(activeRun)
      if (refreshed) {
        if (refreshed.version > submittedVersion) {
          setNotice({
            tone: "info",
            text: `Verified from server: ${refreshed.state} (v${refreshed.version}). No retry was sent.`,
          })
        } else {
          setNotice({
            tone: "warning",
            text: `Submission result could not be confirmed. Card remains ${refreshed.state} (v${refreshed.version}).`,
          })
        }
      }
    } finally {
      setSubmitting({ handle: "", action: "", phase: "idle" })
    }
  }

  const items = filterItems(server.snapshot?.items ?? [], filter)
  const busy = submitting.phase !== "idle"
  const activeDetail = server.detail

  const onQueueKeyDown = (ev: React.KeyboardEvent, idx: number) => {
    if (items.length === 0) return
    let next = -1
    if (ev.key === "ArrowDown") next = Math.min(items.length - 1, idx + 1)
    else if (ev.key === "ArrowUp") next = Math.max(0, idx - 1)
    else if (ev.key === "Home") next = 0
    else if (ev.key === "End") next = items.length - 1
    if (next >= 0 && next !== idx) {
      ev.preventDefault()
      const handle = items[next].operation
      queueRefs.current.get(handle)?.focus()
      void loadDetail(handle, false)
    }
  }

  return (
    <>
      <a className="skip" href="#main-content">Skip to content</a>
      <header>
        <div className="wrap top">
          <div className="brand">
            <svg width="32" height="32" viewBox="0 0 32 32" aria-hidden="true">
              <rect width="32" height="32" rx="8" fill="#006958" />
              <path d="M6 10l5 13 5-10 5 10 5-13" stroke="white" strokeWidth="2.7" strokeLinecap="round" strokeLinejoin="round" fill="none" />
            </svg>
            WriteWitness
          </div>
          <div className="header-right">
            <span className="meta">
              Operator review <b>·</b> Synthetic data
              {server.session ? ` · ${server.session.workspace}` : ""}
            </span>
            {server.session && (
              <button type="button" className="btn btn-quiet" onClick={() => void handleSignOut()}>
                Sign out
              </button>
            )}
          </div>
        </div>
      </header>

      <main id="main-content" className="wrap">
        {notice && (
          <div className={"banner " + notice.tone} role="status" aria-live="polite" data-testid="status-banner">
            {notice.text}
          </div>
        )}

        {!server.session ? (
          <section className="panel signin-wrap" aria-labelledby="signin-title">
            <div className="eyebrow">One-time enrollment</div>
            <h1 id="signin-title">Open review session</h1>
            <p>
              Exchange a short-lived enrollment token issued by the local launcher. Tokens are cleared after submission
              and never stored in browser storage.
            </p>
            <form onSubmit={ev => void handleEnroll(ev)}>
              <div className="field">
                <label htmlFor="enrollment-token">Enrollment token</label>
                <input
                  id="enrollment-token"
                  type="password"
                  autoComplete="off"
                  spellCheck={false}
                  value={tokenInput}
                  onChange={ev => setTokenInput(ev.target.value)}
                  disabled={enrolling}
                />
              </div>
              <div className="field">
                <label htmlFor="initial-run">Run ID</label>
                <input
                  id="initial-run"
                  type="text"
                  autoComplete="off"
                  spellCheck={false}
                  value={runInput}
                  onChange={ev => setRunInput(ev.target.value)}
                  disabled={enrolling}
                />
              </div>
              <button type="submit" className="btn btn-primary" disabled={enrolling}>
                {enrolling ? "Starting session…" : "Start review session"}
              </button>
            </form>
          </section>
        ) : (
          <div className="console" data-mobile-view={mobileView}>
            <div className="toolbar">
              <form
                className="run-form"
                onSubmit={ev => {
                  ev.preventDefault()
                  void loadSnapshot(runInput.trim())
                }}
              >
                <label htmlFor="run-filter" className="eyebrow">Run</label>
                <input
                  id="run-filter"
                  type="text"
                  autoComplete="off"
                  spellCheck={false}
                  value={runInput}
                  onChange={ev => setRunInput(ev.target.value)}
                />
                <button type="submit" className="btn btn-quiet">Load</button>
                <button type="button" className="btn btn-quiet" onClick={() => void loadSnapshot(activeRun)}>
                  Refresh
                </button>
              </form>
              <span className="watermark">
                {server.snapshot
                  ? `stream ${server.snapshot.stream ? shortHandle(server.snapshot.stream) : "none"} · seq ${server.snapshot.watermark}`
                  : "loading snapshot…"}
              </span>
            </div>

            <div className="grid">
              <nav className="panel queue" aria-label="Approval queue">
                <div className="queue-head">
                  <div className="eyebrow">
                    <span>Queue</span>
                    <span className="count">{items.length}</span>
                  </div>
                  <div className="filters" role="group" aria-label="Filter operations">
                    {(["all", "pending", "review", "resolved"] as QueueFilter[]).map(name => (
                      <button
                        type="button"
                        key={name}
                        className="filter-btn"
                        aria-pressed={filter === name}
                        onClick={() => setFilter(name)}
                      >
                        {name === "all" ? "All" : name === "pending" ? "Pending" : name === "review" ? "Review" : "Resolved"}
                      </button>
                    ))}
                  </div>
                </div>
                <div className="queue-list">
                  {items.length === 0 ? (
                    <div className="empty">No operations match the selected filter in run <code>{activeRun}</code>.</div>
                  ) : (
                    items.map((item, idx) => (
                      <button
                        type="button"
                        key={item.operation}
                        className="queue-item"
                        ref={el => {
                          if (el) queueRefs.current.set(item.operation, el)
                          else queueRefs.current.delete(item.operation)
                        }}
                        aria-pressed={selectedHandle === item.operation}
                        onClick={() => void loadDetail(item.operation, true)}
                        onKeyDown={ev => onQueueKeyDown(ev, idx)}
                      >
                        <span className="item-title">{item.task} / {item.slot}</span>
                        <Badge
                          state={item.disposition === "required" ? "REQUIRED" : item.state}
                          label={item.disposition === "required" ? "REVIEW REQUIRED" : item.state}
                        />
                        <span className="item-sub mono">
                          {shortHandle(item.operation)} · v{item.version}
                        </span>
                      </button>
                    ))
                  )}
                </div>
              </nav>

              <section
                className="panel detail"
                aria-labelledby="op-title"
                onKeyDown={ev => {
                  if (ev.key === "Escape" && mobileView === "detail") {
                    ev.preventDefault()
                    backToQueue()
                  }
                }}
              >
                <button type="button" className="back-btn" onClick={backToQueue}>
                  ← Back to queue
                </button>

                {detailUnavailable ? (
                  <div>
                    <Badge state="STALE" label="UNAVAILABLE" />
                    <h2 id="op-title" tabIndex={-1} ref={detailHeadingRef}>Operation unavailable</h2>
                    <p className="explain">
                      This handle does not exist or is outside your assigned workspace.
                    </p>
                  </div>
                ) : !activeDetail ? (
                  <div>
                    <h2 id="op-title" tabIndex={-1} ref={detailHeadingRef}>Select an operation</h2>
                    <p className="explain">Choose an item from the queue to inspect its immutable approval payload.</p>
                  </div>
                ) : (
                  <>
                    <div className="detail-head">
                      <span className="eyebrow">Immutable card · v{activeDetail.version}</span>
                      <div style={{ display: "flex", gap: "6px", flexWrap: "wrap" }}>
                        <Badge state={activeDetail.state} />
                        {activeDetail.disposition === "required" && <Badge state="REQUIRED" label="REVIEW REQUIRED" />}
                        {activeDetail.disposition === "acknowledged" && <Badge state="ACK" label="ACKNOWLEDGED" />}
                      </div>
                    </div>
                    <h2 id="op-title" tabIndex={-1} ref={detailHeadingRef}>
                      {activeDetail.ticket} · {activeDetail.visibility} note
                    </h2>
                    <p className="explain">{stateSummary(activeDetail.state, activeDetail.disposition)}</p>

                    <div className="note-box">
                      <div className="note-meta">
                        <span>Target <strong>{activeDetail.ticket}</strong></span>
                        <span className={"badge vis-" + activeDetail.visibility}>{activeDetail.visibility}</span>
                        <span className="mono">{activeDetail.bodyBytes} bytes</span>
                      </div>
                      <pre className="note-body" data-testid="note-body">{activeDetail.body}</pre>
                      <div className="note-ws mono">
                        Visible whitespace: <span>{revealWhitespace(activeDetail.body)}</span>
                      </div>
                      <div className="note-ws mono">
                        Quoted: <span>{activeDetail.bodyQuoted}</span>
                      </div>
                    </div>

                    {activeDetail.state === "PENDING" && (
                      <div className="actions">
                        <button
                          type="button"
                          className="btn btn-primary"
                          disabled={busy}
                          onClick={() => void handleMutate("approve")}
                        >
                          {submitting.action === "approve"
                            ? submitting.phase === "verifying"
                              ? "Checking saved status…"
                              : "Approving…"
                            : "Approve once"}
                        </button>
                        <button
                          type="button"
                          className="btn btn-danger"
                          disabled={busy}
                          onClick={() => void handleMutate("reject")}
                        >
                          {submitting.action === "reject"
                            ? submitting.phase === "verifying"
                              ? "Checking saved status…"
                              : "Rejecting…"
                            : "Reject"}
                        </button>
                      </div>
                    )}

                    {activeDetail.disposition === "required" && (
                      <div className="actions">
                        <button
                          type="button"
                          className="btn btn-primary"
                          disabled={busy}
                          onClick={() => void handleMutate("acknowledge")}
                        >
                          {submitting.action === "acknowledge"
                            ? submitting.phase === "verifying"
                              ? "Checking saved status…"
                              : "Acknowledging…"
                            : "Acknowledge review"}
                        </button>
                      </div>
                    )}

                    <dl className="evidence">
                      <div><dt>Operation</dt><dd><code>{activeDetail.operation}</code></dd></div>
                      <div><dt>ETag version</dt><dd><code>{server.detailEtag}</code></dd></div>
                      <div><dt>Policy epoch</dt><dd><code>{activeDetail.enrollment.policyEpoch} (active {activeDetail.activePolicy})</code></dd></div>
                      <div><dt>Task expires</dt><dd>{safeTimestamp(activeDetail.taskExpires)}</dd></div>
                      <div><dt>Session expires</dt><dd>{safeTimestamp(activeDetail.sessionExpires)}</dd></div>
                    </dl>

                    <details className="scope-details">
                      <summary>Enrollment scope</summary>
                      <dl className="evidence">
                        <div><dt>Workspace / Run</dt><dd><code>{activeDetail.enrollment.workspace} / {activeDetail.enrollment.run}</code></dd></div>
                        <div><dt>Task / Slot</dt><dd><code>{activeDetail.enrollment.task} / {activeDetail.enrollment.slot}</code></dd></div>
                        <div><dt>Subject / Role</dt><dd><code>{activeDetail.enrollment.subject} / {activeDetail.enrollment.role}</code></dd></div>
                        <div><dt>Route / Tool</dt><dd><code>{activeDetail.enrollment.route} / {activeDetail.enrollment.toolRevision}</code></dd></div>
                        <div><dt>Verifier / Target version</dt><dd><code>{activeDetail.enrollment.verifier} / v{activeDetail.enrollment.targetVersion}</code></dd></div>
                      </dl>
                    </details>
                  </>
                )}
              </section>
            </div>
          </div>
        )}

        <footer>
          Same-origin operator console. Decisions never execute optimistically and lost responses always re-read server state instead of retrying writes.
        </footer>
      </main>
    </>
  )
}

createRoot(document.getElementById("root")!).render(<OperatorApp />)
