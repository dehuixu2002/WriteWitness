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
  subscribeRunEvents,
  type OperationDetail,
  type RunSnapshot,
  type SessionInfo,
} from "./api"
import {
  applyBatch,
  applyInitialSync,
  applyReset,
  applySnapshotCursor,
  emptyStreamState,
  formatLastEventID,
  type StreamCursorState,
} from "./stream"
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
type DetailStatus = "idle" | "loading" | "ready" | "unavailable" | "error"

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

function initialRunFromHash(): string {
  try {
    const raw = window.location.hash.replace(/^#/, "")
    if (!raw) return "ww13-demo"
    const params = new URLSearchParams(raw)
    const run = params.get("run")
    if (run && RUN_ID_PATTERN.test(run)) return run
  } catch {
    // Ignore malformed hash fragments and fall back to default run ID.
  }
  return "ww13-demo"
}

function OperatorApp() {
  const initialRun = initialRunFromHash()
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
  const [runInput, setRunInput] = useState(initialRun)
  const [activeRun, setActiveRun] = useState(initialRun)
  const [filter, setFilter] = useState<QueueFilter>("all")
  const [selectedHandle, setSelectedHandle] = useState("")
  const [mobileView, setMobileView] = useState<"queue" | "detail">("queue")
  const [detailStatus, setDetailStatus] = useState<DetailStatus>("idle")
  const [notice, setNotice] = useState<{ tone: Tone; text: string } | null>(null)
  const [enrolling, setEnrolling] = useState(false)
  const [liveEnabled, setLiveEnabled] = useState(false)
  const [liveStatus, setLiveStatus] = useState<"paused" | "connecting" | "live" | "syncing" | "sync_failed">("paused")
  const [syncOutOfDate, setSyncOutOfDate] = useState(false)

  // Monotonic epochs/sequences guarantee stale GETs or prior contexts can never
  // overwrite state or expose an actionable card belonging to another selection.
  const sessionEpoch = useRef(0)
  const streamEpoch = useRef(0)
  const snapSeq = useRef(0)
  const detailSeq = useRef(0)
  const streamState = useRef<StreamCursorState>(emptyStreamState())
  const syncOutOfDateRef = useRef(false)
  const activeStreamAbort = useRef<AbortController | null>(null)
  const activeRunRef = useRef(initialRun)
  const selectedHandleRef = useRef("")
  const detailStatusRef = useRef<DetailStatus>("idle")
  const serverRef = useRef<ServerState>(server)
  const submittingRef = useRef<SubmittingState>(submitting)
  const queueRefs = useRef<Map<string, HTMLButtonElement>>(new Map())
  const detailHeadingRef = useRef<HTMLHeadingElement | null>(null)
  const shouldRestoreFocus = useRef(false)
  const shouldFocusDetail = useRef(false)

  serverRef.current = server
  submittingRef.current = submitting

  const setStatus = useCallback((next: DetailStatus) => {
    detailStatusRef.current = next
    setDetailStatus(next)
  }, [])

  const setSyncFlag = useCallback((next: boolean) => {
    syncOutOfDateRef.current = next
    setSyncOutOfDate(next)
  }, [])

  const abortLiveStream = useCallback(() => {
    streamEpoch.current++
    if (activeStreamAbort.current) {
      activeStreamAbort.current.abort()
      activeStreamAbort.current = null
    }
  }, [])

  const clearDetail = useCallback(
    (status: DetailStatus, keepHandle: boolean) => {
      detailSeq.current++
      if (!keepHandle) {
        selectedHandleRef.current = ""
        setSelectedHandle("")
      }
      setStatus(status)
      setServer(prev => ({ ...prev, detail: null, detailEtag: "" }))
    },
    [setStatus],
  )

  const handleTruncated = useCallback(
    (text: string) => {
      abortLiveStream()
      snapSeq.current++
      detailSeq.current++
      streamState.current = emptyStreamState()
      setSyncFlag(false)
      selectedHandleRef.current = ""
      detailStatusRef.current = "idle"
      const cleared: ServerState = { ...serverRef.current, snapshot: null, detail: null, detailEtag: "" }
      serverRef.current = cleared
      setServer(cleared)
      setSelectedHandle("")
      setDetailStatus("idle")
      setLiveEnabled(false)
      setLiveStatus("paused")
      setNotice({ tone: "warning", text })
    },
    [abortLiveStream, setSyncFlag],
  )

  const clearAuth = useCallback(
    (text: string) => {
      sessionEpoch.current++
      abortLiveStream()
      snapSeq.current++
      detailSeq.current++
      streamState.current = emptyStreamState()
      setSyncFlag(false)
      selectedHandleRef.current = ""
      detailStatusRef.current = "idle"
      const empty: ServerState = { session: null, snapshot: null, detail: null, detailEtag: "" }
      serverRef.current = empty
      setServer(empty)
      const idle: SubmittingState = { handle: "", action: "", phase: "idle" }
      submittingRef.current = idle
      setSubmitting(idle)
      setSelectedHandle("")
      setDetailStatus("idle")
      setLiveEnabled(false)
      setLiveStatus("paused")
      setMobileView("queue")
      setNotice({ tone: "warning", text })
    },
    [abortLiveStream, setSyncFlag],
  )

  const loadDetail = useCallback(
    async (handle: string, moveFocus: boolean): Promise<OperationDetail | null> => {
      const sess = serverRef.current.session
      if (!sess) return null
      const sessEpoch = sessionEpoch.current
      const runAtStart = activeRunRef.current
      const seq = ++detailSeq.current
      selectedHandleRef.current = handle
      setSelectedHandle(handle)
      setStatus("loading")
      // Immediately withdraw the previous card and its action buttons before fetching.
      setServer(prev => ({ ...prev, detail: null, detailEtag: "" }))
      if (moveFocus) {
        setMobileView("detail")
        shouldFocusDetail.current = true
      }
      try {
        const { detail, etag } = await fetchOperation(handle)
        if (
          seq !== detailSeq.current ||
          sessEpoch !== sessionEpoch.current ||
          runAtStart !== activeRunRef.current ||
          handle !== selectedHandleRef.current
        ) {
          return null
        }
        if (
          detail.operation !== handle ||
          detail.enrollment.workspace !== sess.workspace ||
          detail.enrollment.run !== runAtStart
        ) {
          setStatus("error")
          setNotice({ tone: "error", text: "Operation response did not match the selected context." })
          return null
        }
        setServer(prev => ({ ...prev, detail, detailEtag: etag }))
        setStatus("ready")
        return detail
      } catch (err) {
        if (seq !== detailSeq.current || sessEpoch !== sessionEpoch.current || runAtStart !== activeRunRef.current) {
          return null
        }
        if (err instanceof ApiError && err.status === 401) {
          clearAuth("Session expired or revoked. Enroll again to continue.")
          return null
        }
        if (err instanceof ApiError && err.status === 404) {
          setServer(prev => ({ ...prev, detail: null, detailEtag: "" }))
          setStatus("unavailable")
          setNotice({ tone: "warning", text: "Operation unavailable." })
          return null
        }
        setServer(prev => ({ ...prev, detail: null, detailEtag: "" }))
        setStatus("error")
        setNotice({ tone: "error", text: "Unable to load operation details." })
        return null
      }
    },
    [clearAuth, setStatus],
  )

  const loadSnapshot = useCallback(
    async (run: string): Promise<RunSnapshot | null> => {
      if (!RUN_ID_PATTERN.test(run)) {
        setNotice({ tone: "error", text: "Invalid run identifier." })
        return null
      }
      const sess = serverRef.current.session
      if (!sess) return null
      const sessEpoch = sessionEpoch.current
      const switchingRun = run !== activeRunRef.current
      const seq = ++snapSeq.current
      if (switchingRun) {
        abortLiveStream()
        activeRunRef.current = run
        streamState.current = emptyStreamState()
        setSyncFlag(false)
        setActiveRun(run)
        clearDetail("idle", false)
        const resetSnap: ServerState = { ...serverRef.current, snapshot: null, detail: null, detailEtag: "" }
        serverRef.current = resetSnap
        setServer(resetSnap)
      }
      try {
        const snap = await fetchSnapshot(run)
        if (seq !== snapSeq.current || sessEpoch !== sessionEpoch.current || run !== activeRunRef.current) {
          return null
        }
        if (
          snap.workspace !== sess.workspace ||
          snap.run !== run ||
          !snap.complete ||
          snap.totalCount > snap.items.length ||
          snap.totalCount > snap.limit
        ) {
          handleTruncated("Snapshot is incomplete or exceeds the 64-item limit. Cannot display a partial queue.")
          return null
        }
        const cursorStep = applySnapshotCursor(streamState.current, snap.stream, snap.watermark)
        if (cursorStep.action === "ignore" && cursorStep.reason === "stale_revision") {
          return serverRef.current.snapshot
        }
        if (cursorStep.action === "reset") {
          handleTruncated("Snapshot metadata was invalid. Cannot display a partial queue.")
          return null
        }
        streamState.current = cursorStep.state
        setSyncFlag(cursorStep.state.needsSync)
        if (!cursorStep.state.needsSync) {
          setLiveStatus(prev => (prev === "sync_failed" ? "paused" : prev))
        }
        setServer(prev => ({ ...prev, snapshot: snap }))
        const currentHandle = selectedHandleRef.current
        const currentDetail = serverRef.current.detail
        if (currentHandle) {
          const match = snap.items.find(it => it.operation === currentHandle)
          if (!match) {
            clearDetail("idle", false)
          } else if (
            currentDetail &&
            currentDetail.operation === match.operation &&
            (currentDetail.version !== match.version ||
              currentDetail.state !== match.state ||
              (currentDetail.disposition ?? "") !== (match.disposition ?? ""))
          ) {
            // Invalidate the displayed card immediately when the queue reports a change.
            void loadDetail(match.operation, false)
          }
        }
        return snap
      } catch (err) {
        if (seq !== snapSeq.current || sessEpoch !== sessionEpoch.current || run !== activeRunRef.current) {
          return null
        }
        if (err instanceof ApiError && err.status === 401) {
          clearAuth("Session expired or revoked. Enroll again to continue.")
          return null
        }
        if (err instanceof ApiError && err.status === 409 && err.code === "snapshot_truncated") {
          handleTruncated("Queue exceeds the 64-item snapshot limit. Cannot safely display a partial snapshot.")
          return null
        }
        setNotice({ tone: "error", text: "Unable to load the approval queue." })
        return null
      }
    },
    [abortLiveStream, clearAuth, clearDetail, handleTruncated, loadDetail, setSyncFlag],
  )

  useEffect(() => {
    if (!liveEnabled || !server.session) {
      setLiveStatus(prev => (prev === "sync_failed" ? prev : "paused"))
      return
    }
    const sessEpoch = sessionEpoch.current
    const myStreamEpoch = ++streamEpoch.current
    const run = activeRun
    let cancelled = false
    let stop = false
    let currentAbort: AbortController | null = null
    let reconnectTimer: number | undefined
    let refreshTimer: number | undefined
    let refreshInFlight: Promise<void> | null = null
    let refreshDirty = false
    let refreshFailures = 0
    let reconnectAttempts = 0
    let resetStreak = 0
    const MAX_REFRESH_FAILURES = 4

    const isStale = () =>
      stop ||
      cancelled ||
      sessEpoch !== sessionEpoch.current ||
      myStreamEpoch !== streamEpoch.current ||
      run !== activeRunRef.current

    const refreshBackoffMs = (attempt: number) => Math.min(2000, 120 * 2 ** Math.min(attempt, 4))
    const streamBackoffMs = (attempt: number, retryAfterMs?: number) => {
      const exp = Math.min(30_000, 250 * 2 ** Math.min(attempt, 7))
      return retryAfterMs !== undefined ? Math.min(30_000, Math.max(exp, retryAfterMs)) : exp
    }

    const scheduleRefresh = (immediate: boolean) => {
      if (isStale()) return
      if (refreshInFlight) {
        refreshDirty = true
        return
      }
      const launch = () => {
        if (isStale()) return
        let nextImmediate: boolean | null = null
        refreshInFlight = doRefresh(imm => {
          if (nextImmediate === null || imm) nextImmediate = imm
        }).finally(() => {
          refreshInFlight = null
          if (isStale()) return
          if (refreshDirty) {
            refreshDirty = false
            scheduleRefresh(true)
          } else if (nextImmediate !== null) {
            scheduleRefresh(nextImmediate)
          }
        })
      }
      if (immediate) {
        if (refreshTimer !== undefined) {
          window.clearTimeout(refreshTimer)
          refreshTimer = undefined
        }
        launch()
        return
      }
      if (refreshTimer !== undefined) return
      refreshTimer = window.setTimeout(() => {
        refreshTimer = undefined
        launch()
      }, refreshBackoffMs(refreshFailures))
    }

    const doRefresh = async (queueNext: (immediate: boolean) => void) => {
      if (isStale()) return
      const prevMark = streamState.current.appliedCursor
      setLiveStatus("syncing")
      const snap = await loadSnapshot(run)
      if (isStale()) return
      if (!snap) {
        if (!streamState.current.needsSync) {
          // Truncation or auth cleared the run already.
          return
        }
        refreshFailures++
        if (refreshFailures >= MAX_REFRESH_FAILURES) {
          stop = true
          setLiveStatus("sync_failed")
          setLiveEnabled(false)
          setNotice({
            tone: "warning",
            text: "Unable to synchronize the approval queue after repeated errors. Click Refresh or Live updates to retry.",
          })
          currentAbort?.abort()
          return
        }
        queueNext(false)
        return
      }
      if (streamState.current.needsSync || refreshDirty) {
        const progressed = snap.watermark > prevMark
        refreshDirty = false
        if (progressed) {
          refreshFailures = 0
          queueNext(true)
        } else {
          refreshFailures++
          if (refreshFailures >= MAX_REFRESH_FAILURES) {
            stop = true
            setLiveStatus("sync_failed")
            setLiveEnabled(false)
            setNotice({
              tone: "warning",
              text: "Approval queue remained behind the live event stream. Click Refresh or Live updates to retry.",
            })
            currentAbort?.abort()
            return
          }
          queueNext(false)
        }
        return
      }
      refreshFailures = 0
      resetStreak = 0
      setLiveStatus("live")
      setNotice(prev =>
        prev && (prev.text === "Unable to load the approval queue." || prev.text.includes("Unable to synchronize"))
          ? null
          : prev,
      )
    }

    const runLoop = async () => {
      while (!isStale()) {
        const ac = new AbortController()
        currentAbort = ac
        activeStreamAbort.current = ac
        setLiveStatus(syncOutOfDateRef.current ? "syncing" : "connecting")
        let lastRetryAfter: number | undefined
        try {
          await subscribeRunEvents(run, formatLastEventID(streamState.current), ac.signal, {
            onHeartbeat: () => {
              if (isStale()) return
              reconnectAttempts = 0
              if (streamState.current.needsSync) {
                scheduleRefresh(false)
              } else {
                setLiveStatus("live")
              }
            },
            onBatch: batch => {
              if (isStale()) return
              const step = applyBatch(streamState.current, batch)
              if (step.action === "ignore") {
                reconnectAttempts = 0
                if (!streamState.current.needsSync) setLiveStatus("live")
                return
              }
              streamState.current = step.state
              setSyncFlag(step.state.needsSync)
              if (step.action === "refresh") {
                reconnectAttempts = 0
                resetStreak = 0
                scheduleRefresh(true)
              } else {
                resetStreak++
                scheduleRefresh(true)
                ac.abort()
              }
            },
            onReset: reset => {
              if (isStale()) return
              if (reset.reason === "snapshot_truncated") {
                stop = true
                handleTruncated("Queue exceeds the 64-item snapshot limit. Live updates paused.")
                return
              }
              if (reset.reason === "initial_sync") {
                reconnectAttempts = 0
                const step = applyInitialSync(streamState.current, reset.stream ?? "", reset.watermark ?? 0)
                if (step.action === "ignore") {
                  if (!streamState.current.needsSync) setLiveStatus("live")
                  return
                }
                streamState.current = step.state
                setSyncFlag(step.state.needsSync)
                scheduleRefresh(true)
                if (step.action === "reset") {
                  resetStreak++
                  ac.abort()
                }
                return
              }
              const step = applyReset(reset)
              streamState.current = step.state
              setSyncFlag(true)
              resetStreak++
              scheduleRefresh(true)
              ac.abort()
            },
          })
        } catch (err) {
          if (isStale()) return
          if (err instanceof ApiError && err.status === 401) {
            clearAuth("Session expired or revoked. Enroll again to continue.")
            return
          }
          lastRetryAfter = err instanceof ApiError ? err.retryAfterMs : undefined
          reconnectAttempts++
        }
        if (isStale()) return
        if (refreshInFlight) {
          await refreshInFlight
        }
        if (isStale()) return
        if (streamState.current.needsSync) {
          scheduleRefresh(false)
        }
        const delay = streamBackoffMs(Math.max(0, Math.max(reconnectAttempts, resetStreak) - 1), lastRetryAfter)
        setLiveStatus(streamState.current.needsSync ? "syncing" : "connecting")
        await new Promise<void>(resolve => {
          reconnectTimer = window.setTimeout(resolve, delay)
        })
      }
    }
    if (streamState.current.needsSync) {
      scheduleRefresh(true)
    }
    void runLoop()
    return () => {
      cancelled = true
      if (refreshTimer !== undefined) window.clearTimeout(refreshTimer)
      if (reconnectTimer !== undefined) window.clearTimeout(reconnectTimer)
      if (currentAbort) {
        currentAbort.abort()
        if (activeStreamAbort.current === currentAbort) activeStreamAbort.current = null
      }
    }
  }, [activeRun, clearAuth, handleTruncated, liveEnabled, loadSnapshot, server.session, setSyncFlag])

  useEffect(() => {
    if (shouldFocusDetail.current && detailHeadingRef.current) {
      shouldFocusDetail.current = false
      detailHeadingRef.current.focus()
    }
  }, [server.detail, detailStatus, mobileView])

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
    const startEpoch = ++sessionEpoch.current
    setEnrolling(true)
    setNotice(null)
    try {
      const session = await createSession(trimmedToken)
      if (startEpoch !== sessionEpoch.current) return
      abortLiveStream()
      streamState.current = emptyStreamState()
      setSyncFlag(false)
      setLiveEnabled(false)
      setLiveStatus("paused")
      setTokenInput("")
      selectedHandleRef.current = ""
      activeRunRef.current = trimmedRun
      detailStatusRef.current = "idle"
      const nextServer: ServerState = { session, snapshot: null, detail: null, detailEtag: "" }
      serverRef.current = nextServer
      setServer(nextServer)
      setSelectedHandle("")
      setDetailStatus("idle")
      setActiveRun(trimmedRun)
      setNotice({ tone: "info", text: `Signed in to workspace ${session.workspace}.` })
      const snap = await loadSnapshot(trimmedRun)
      if (startEpoch !== sessionEpoch.current || !snap) return
      if (snap.items.length > 0) {
        await loadDetail(snap.items[0].operation, false)
      }
    } catch (err) {
      if (startEpoch !== sessionEpoch.current) return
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
    abortLiveStream()
    const csrf = serverRef.current.session?.csrfToken
    if (csrf) {
      try {
        await deleteSession(csrf)
      } catch {
        // Clear local state regardless of transport outcome.
      }
    }
    clearAuth("Signed out. Private approval data cleared.")
  }

  const matchesLiveContext = (
    srv: ServerState,
    run: string,
    selHandle: string,
    status: DetailStatus,
    sub: SubmittingState,
    outOfDate: boolean,
  ): boolean => {
    if (
      outOfDate ||
      !srv.session ||
      !srv.snapshot ||
      !srv.detail ||
      status !== "ready" ||
      sub.phase !== "idle" ||
      !srv.snapshot.complete ||
      srv.snapshot.workspace !== srv.session.workspace ||
      srv.snapshot.run !== run ||
      srv.detail.operation !== selHandle ||
      srv.detail.enrollment.workspace !== srv.session.workspace ||
      srv.detail.enrollment.run !== run
    ) {
      return false
    }
    const item = srv.snapshot.items.find(it => it.operation === srv.detail?.operation)
    return (
      item !== undefined &&
      item.version === srv.detail.version &&
      item.state === srv.detail.state &&
      (item.disposition ?? "") === (srv.detail.disposition ?? "")
    )
  }

  const handleMutate = async (action: "approve" | "reject" | "acknowledge") => {
    const live = serverRef.current
    const liveRun = activeRunRef.current
    const liveHandle = selectedHandleRef.current
    const liveStatus = detailStatusRef.current
    if (!matchesLiveContext(live, liveRun, liveHandle, liveStatus, submittingRef.current, syncOutOfDateRef.current)) {
      return
    }
    const session = live.session!
    const detail = live.detail!
    if (action === "acknowledge" ? detail.disposition !== "required" : detail.state !== "PENDING") {
      return
    }
    const sessEpoch = sessionEpoch.current
    const submittedHandle = detail.operation
    const submittedVersion = detail.version
    const stillSameContext = () =>
      sessEpoch === sessionEpoch.current &&
      liveRun === activeRunRef.current &&
      submittedHandle === selectedHandleRef.current

    const sendingState: SubmittingState = { handle: submittedHandle, action, phase: "sending" }
    submittingRef.current = sendingState
    setSubmitting(sendingState)
    setNotice({ tone: "info", text: "Submitting request to the server…" })
    try {
      if (action === "acknowledge") {
        await submitAcknowledgement(submittedHandle, submittedVersion, session.csrfToken)
        if (!stillSameContext()) return
        const refreshed = await loadDetail(submittedHandle, false)
        if (!stillSameContext()) return
        await loadSnapshot(liveRun)
        if (stillSameContext() && refreshed) {
          setNotice({
            tone: "success",
            text: `Acknowledgement saved (v${refreshed.version}). Outcome remains ${refreshed.state}.`,
          })
        }
      } else {
        await submitDecision(submittedHandle, submittedVersion, action, session.csrfToken)
        if (!stillSameContext()) return
        const refreshed = await loadDetail(submittedHandle, false)
        if (!stillSameContext()) return
        await loadSnapshot(liveRun)
        if (stillSameContext() && refreshed) {
          setNotice({
            tone: "success",
            text: `Decision saved: ${refreshed.state} (v${refreshed.version}).`,
          })
        }
      }
    } catch (err) {
      if (!stillSameContext()) return
      if (err instanceof ApiError && err.status === 401) {
        clearAuth("Session expired or revoked. Enroll again to continue.")
        return
      }
      if (err instanceof ApiError && err.status === 404) {
        clearDetail("unavailable", true)
        setNotice({ tone: "warning", text: "Operation unavailable." })
        return
      }
      if (err instanceof ApiError && err.status === 412) {
        setNotice({ tone: "warning", text: "Decision not saved — this card changed in another session. Refreshed latest state." })
        await loadDetail(submittedHandle, false)
        if (stillSameContext()) await loadSnapshot(liveRun)
        return
      }
      if (err instanceof ApiError && err.status === 409) {
        setNotice({ tone: "warning", text: "This approval window expired before the request completed." })
        await loadDetail(submittedHandle, false)
        if (stillSameContext()) await loadSnapshot(liveRun)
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
      const verifyingState: SubmittingState = { handle: submittedHandle, action, phase: "verifying" }
      submittingRef.current = verifyingState
      setSubmitting(verifyingState)
      setNotice({ tone: "warning", text: "Response lost. Checking saved status from the server…" })
      const refreshed = await loadDetail(submittedHandle, false)
      if (!stillSameContext()) return
      await loadSnapshot(liveRun)
      if (stillSameContext() && refreshed) {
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
      if (sessEpoch === sessionEpoch.current) {
        const idle: SubmittingState = { handle: "", action: "", phase: "idle" }
        submittingRef.current = idle
        setSubmitting(idle)
      }
    }
  }

  const items = filterItems(server.snapshot?.items ?? [], filter)
  const busy = submitting.phase !== "idle"
  const activeDetail = server.detail
  const cardReady = matchesLiveContext(server, activeRun, selectedHandle, detailStatus, submitting, syncOutOfDate)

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
                <button
                  type="button"
                  className="btn btn-quiet"
                  aria-pressed={liveEnabled}
                  onClick={() => setLiveEnabled(prev => !prev)}
                >
                  {liveEnabled ? "Pause live" : "Live updates"}
                </button>
              </form>
              <span className="watermark">
                {server.snapshot
                  ? `stream ${server.snapshot.stream ? shortHandle(server.snapshot.stream) : "none"} · seq ${server.snapshot.watermark}${syncOutOfDate ? " (pending sync)" : ""} · ${liveStatus}`
                  : `snapshot unavailable · ${liveStatus}`}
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

                {detailStatus === "unavailable" ? (
                  <div>
                    <Badge state="STALE" label="UNAVAILABLE" />
                    <h2 id="op-title" tabIndex={-1} ref={detailHeadingRef}>Operation unavailable</h2>
                    <p className="explain">
                      This handle does not exist or is outside your assigned workspace.
                    </p>
                  </div>
                ) : detailStatus === "loading" ? (
                  <div>
                    <h2 id="op-title" tabIndex={-1} ref={detailHeadingRef}>Loading operation details…</h2>
                    <p className="explain">Waiting for the latest card for the selected operation.</p>
                  </div>
                ) : detailStatus === "error" ? (
                  <div>
                    <Badge state="STALE" label="UNAVAILABLE" />
                    <h2 id="op-title" tabIndex={-1} ref={detailHeadingRef}>Unable to load operation details</h2>
                    <p className="explain">Retry loading this item before taking any approval or review action.</p>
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

                    {cardReady && activeDetail.state === "PENDING" && (
                      <div className="actions">
                        <button
                          type="button"
                          className="btn btn-primary"
                          disabled={busy || !cardReady}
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
                          disabled={busy || !cardReady}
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

                    {cardReady && activeDetail.disposition === "required" && (
                      <div className="actions">
                        <button
                          type="button"
                          className="btn btn-primary"
                          disabled={busy || !cardReady}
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
