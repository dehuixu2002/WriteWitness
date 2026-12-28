import { useCallback, useEffect, useMemo, useRef, useState } from "react"
import { createRoot } from "react-dom/client"
import {
  EMPTY_FILTER,
  analyzeTimeline,
  computeWindow,
  eventKindExplanation,
  explainReason,
  filterTimelineEvents,
  formatChangesLabel,
  formatDeepLink,
  parseDeepLink,
  parseJournalExport,
  resolveDeepLink,
  runReadOnlyRecheck,
  type JournalExport,
  type RecheckResult,
  type TimelineEvent,
  type TimelineFilter,
} from "./model"
import { TIMELINE_SAMPLES } from "./sample"
import "./timeline.css"

const ROW_HEIGHT = 48
const VIEWPORT_HEIGHT = 432
const OVERSCAN = 6

function shortID(id: string): string {
  return id.length > 14 ? `${id.slice(0, 8)}…${id.slice(-4)}` : id
}

function TimelineApp() {
  const initialSample = TIMELINE_SAMPLES[0]
  const [sampleId, setSampleId] = useState(initialSample.id)
  const [journal, setJournal] = useState<JournalExport>(initialSample.journal)
  const [reportedReply, setReportedReply] = useState<string>(initialSample.reportedReply)
  const [sourceLabel, setSourceLabel] = useState<string>(
    initialSample.cliReplayable ? "Built-in exported fixture (checksum not verified offline)" : "Built-in UI simulation",
  )
  const [filter, setFilter] = useState<TimelineFilter>(EMPTY_FILTER)
  const [selectedSeq, setSelectedSeq] = useState<number | null>(
    initialSample.journal.events[initialSample.journal.events.length - 1]?.seq ?? null,
  )
  const [scrollTop, setScrollTop] = useState(0)
  const [paused, setPaused] = useState(false)
  const [pendingQueue, setPendingQueue] = useState<TimelineEvent[]>([])
  const [pendingCursor, setPendingCursor] = useState(0)
  const [recheck, setRecheck] = useState<RecheckResult | null>(null)
  const [notice, setNotice] = useState<{ tone: "info" | "success" | "warning" | "error"; text: string } | null>(null)
  const [importOpen, setImportOpen] = useState(false)
  const [importText, setImportText] = useState("")
  const [copiedLink, setCopiedLink] = useState("")
  const searchRef = useRef<HTMLInputElement | null>(null)
  const viewportRef = useRef<HTMLDivElement | null>(null)
  const pendingSeqRef = useRef<number | null>(null)
  const journalRef = useRef<JournalExport>(journal)
  journalRef.current = journal

  const analysis = useMemo(() => analyzeTimeline(journal), [journal])
  const filtered = useMemo(
    () => filterTimelineEvents(analysis.indexedEvents, filter),
    [analysis.indexedEvents, filter],
  )
  const win = useMemo(
    () => computeWindow(filtered.length, scrollTop, VIEWPORT_HEIGHT, ROW_HEIGHT, OVERSCAN),
    [filtered.length, scrollTop],
  )

  const selectedEvent = useMemo(() => {
    if (selectedSeq === null) return null
    return filtered.find(e => e.seq === selectedSeq) ?? analysis.indexedEvents.find(e => e.seq === selectedSeq) ?? null
  }, [analysis.indexedEvents, filtered, selectedSeq])

  const selectedOp = selectedEvent ? analysis.operations.get(selectedEvent.operation) : undefined
  const activeSample = TIMELINE_SAMPLES.find(s => s.id === sampleId)

  const scrollToFilteredIndex = useCallback((idx: number) => {
    if (idx < 0) return
    const targetTop = Math.max(0, idx * ROW_HEIGHT - Math.floor(VIEWPORT_HEIGHT / 3))
    setScrollTop(targetTop)
    if (viewportRef.current) viewportRef.current.scrollTop = targetTop
  }, [])

  const applyDeepLink = useCallback(
    (hash: string, targetJournal: JournalExport) => {
      const link = parseDeepLink(hash)
      if (!link.stream && !link.operation && link.seq === null && link.invalidParams.length === 0) return
      let resolvedJournal = targetJournal
      if (link.invalidParams.length === 0 && link.stream && link.stream !== targetJournal.stream) {
        const matchSample = TIMELINE_SAMPLES.find(s => s.journal.stream === link.stream)
        if (matchSample) {
          setSampleId(matchSample.id)
          setJournal(matchSample.journal)
          setReportedReply(matchSample.reportedReply)
          setSourceLabel(matchSample.cliReplayable ? "Built-in exported fixture (checksum not verified offline)" : "Built-in UI simulation (not CLI export)")
          setPendingQueue([])
          setPendingCursor(0)
          setRecheck(null)
          resolvedJournal = matchSample.journal
        } else {
          setNotice({ tone: "warning", text: `Stream ${link.stream} is not loaded in this offline viewer.` })
          return
        }
      }
      const res = resolveDeepLink(link, resolvedJournal)
      if (!res.ok) {
        setNotice({ tone: "warning", text: res.message })
        return
      }
      // Clear conflicting search/kind/window filters so the linked observation is visible.
      setFilter({ ...EMPTY_FILTER, operation: res.operation })
      if (res.seq !== null) {
        setSelectedSeq(res.seq)
        pendingSeqRef.current = res.seq
      }
      setNotice({ tone: "info", text: res.message })
    },
    [],
  )

  useEffect(() => {
    applyDeepLink(window.location.hash, initialSample.journal)
    const onHash = () => applyDeepLink(window.location.hash, journalRef.current)
    window.addEventListener("hashchange", onHash)
    return () => window.removeEventListener("hashchange", onHash)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  useEffect(() => {
    if (pendingSeqRef.current !== null) {
      const idx = filtered.findIndex(e => e.seq === pendingSeqRef.current)
      if (idx >= 0) scrollToFilteredIndex(idx)
      pendingSeqRef.current = null
    }
  }, [filtered, scrollToFilteredIndex])

  useEffect(() => {
    const onGlobalKey = (ev: KeyboardEvent) => {
      if (ev.key === "/" && document.activeElement?.tagName !== "INPUT" && document.activeElement?.tagName !== "TEXTAREA") {
        ev.preventDefault()
        searchRef.current?.focus()
      }
    }
    window.addEventListener("keydown", onGlobalKey)
    return () => window.removeEventListener("keydown", onGlobalKey)
  }, [])

  const loadSample = (id: string) => {
    const next = TIMELINE_SAMPLES.find(s => s.id === id)
    if (!next) return
    setSampleId(next.id)
    setJournal(next.journal)
    setReportedReply(next.reportedReply)
    setSourceLabel(
      next.cliReplayable
        ? "Built-in exported fixture (checksum not verified offline)"
        : "Built-in UI simulation (not CLI export)",
    )
    setFilter(EMPTY_FILTER)
    setPendingQueue([])
    setPendingCursor(0)
    setRecheck(null)
    setCopiedLink("")
    const lastSeq = next.journal.events[next.journal.events.length - 1]?.seq ?? null
    setSelectedSeq(lastSeq)
    setScrollTop(0)
    if (viewportRef.current) viewportRef.current.scrollTop = 0
    setNotice(null)
  }

  const handleImportSubmit = (ev: React.FormEvent) => {
    ev.preventDefault()
    const res = parseJournalExport(importText)
    if (!res.ok) {
      if (res.error.includes("unredacted")) setImportText("")
      setNotice({ tone: "error", text: res.error })
      return
    }
    setSampleId("custom")
    setJournal(res.journal)
    setReportedReply("")
    setSourceLabel("Local JSON export (structure only · checksum not verified)")
    setFilter(EMPTY_FILTER)
    setPendingQueue([])
    setPendingCursor(0)
    setRecheck(null)
    setCopiedLink("")
    const lastSeq = res.journal.events[res.journal.events.length - 1]?.seq ?? null
    setSelectedSeq(lastSeq)
    setScrollTop(0)
    if (viewportRef.current) viewportRef.current.scrollTop = 0
    setImportOpen(false)
    setImportText("")
    if (window.location.hash) {
      const link = parseDeepLink(window.location.hash)
      const resolved = resolveDeepLink(link, res.journal)
      if (resolved.ok) {
        setFilter({ ...EMPTY_FILTER, operation: resolved.operation })
        if (resolved.seq !== null) {
          setSelectedSeq(resolved.seq)
          pendingSeqRef.current = resolved.seq
        }
        setNotice({ tone: "info", text: `Loaded ${res.journal.events.length} events. ${resolved.message}` })
        return
      }
      setNotice({ tone: "warning", text: `Loaded ${res.journal.events.length} events. ${resolved.message}` })
      return
    }
    setNotice({ tone: "success", text: `Loaded ${res.journal.events.length} events from local ww.journal.v1 export (structure only · checksum not verified).` })
  }

  const handleFilePick = async (ev: React.ChangeEvent<HTMLInputElement>) => {
    const file = ev.target.files?.[0]
    if (!file) return
    const text = await file.text()
    setImportText(text)
  }

  const handleRecheck = () => {
    const result = runReadOnlyRecheck(journal, reportedReply)
    setRecheck(result)
    setNotice({
      tone: result.structureValid && result.evidenceSufficient ? "info" : "warning",
      text: result.structureValid
        ? result.evidenceSufficient
          ? `Structure valid (${result.checkedEvents} event(s)) · checksum not verified offline.`
          : `Structure valid, observation evidence ${result.evidenceStatus} · checksum not verified offline.`
        : `Structure invalid: ${result.issues.length} issue(s) found (${result.coverage}).`,
    })
  }

  const handleQueueSampleEvent = () => {
    const extras = activeSample?.pendingEvents ?? []
    if (pendingCursor >= extras.length) return
    const ev = extras[pendingCursor]
    setPendingCursor(prev => prev + 1)
    if (paused) {
      setPendingQueue(prev => [...prev, ev])
      setNotice({ tone: "info", text: `Paused: buffered event seq ${ev.seq} without moving the selected view.` })
      return
    }
    setJournal(prev => ({
      ...prev,
      head: Math.max(prev.head, ev.seq),
      checksum: "",
      events: [...prev.events, ev],
    }))
    setSourceLabel("Modified in browser (UI simulation · checksum stale/removed)")
    setRecheck(null)
    setNotice({ tone: "info", text: `Appended synthetic event seq ${ev.seq}.` })
  }

  const togglePause = () => {
    if (!paused) {
      setPaused(true)
      setNotice({ tone: "info", text: "Updates paused. Incoming events will buffer until resumed." })
      return
    }
    setPaused(false)
    if (pendingQueue.length > 0) {
      const buffered = pendingQueue
      setPendingQueue([])
      setJournal(prev => ({
        ...prev,
        head: Math.max(prev.head, buffered[buffered.length - 1].seq),
        checksum: "",
        events: [...prev.events, ...buffered],
      }))
      setSourceLabel("Modified in browser (UI simulation · checksum stale/removed)")
      setRecheck(null)
      setNotice({ tone: "success", text: `Resumed and applied ${buffered.length} buffered event(s).` })
    } else {
      setNotice({ tone: "info", text: "Updates resumed." })
    }
  }

  const handleCopyLink = () => {
    if (!selectedEvent) return
    const hash = formatDeepLink({ stream: journal.stream, operation: selectedEvent.operation, seq: selectedEvent.seq })
    window.location.hash = hash
    setCopiedLink(hash)
    setNotice({ tone: "success", text: `Observation link updated: ${hash}` })
  }

  const onListKeyDown = (ev: React.KeyboardEvent) => {
    if (filtered.length === 0) return
    const curIdx = selectedEvent ? filtered.findIndex(e => e.seq === selectedEvent.seq) : -1
    let nextIdx = -1
    if (ev.key === "ArrowDown") nextIdx = Math.min(filtered.length - 1, curIdx + 1)
    else if (ev.key === "ArrowUp") nextIdx = Math.max(0, curIdx <= 0 ? 0 : curIdx - 1)
    else if (ev.key === "Home") nextIdx = 0
    else if (ev.key === "End") nextIdx = filtered.length - 1
    if (nextIdx >= 0 && nextIdx !== curIdx) {
      ev.preventDefault()
      setSelectedSeq(filtered[nextIdx].seq)
      scrollToFilteredIndex(nextIdx)
    }
  }

  const visibleSlice = filtered.slice(win.startIndex, win.endIndex)
  const hasMoreSynthetic = (activeSample?.pendingEvents?.length ?? 0) > pendingCursor
  const explanation = selectedEvent
    ? selectedEvent.kind.startsWith("verdict.")
      ? explainReason(selectedEvent.kind.slice(8), selectedEvent.reason, reportedReply)
      : selectedEvent.kind === "readback.observed" && selectedOp?.verdict
        ? explainReason(selectedOp.verdict, selectedOp.reason, reportedReply)
        : eventKindExplanation(selectedEvent.kind)
    : ""

  return (
    <>
      <a className="skip" href="#timeline-main">Skip to timeline</a>
      <header>
        <div className="wrap top">
          <div className="brand">
            <svg width="30" height="30" viewBox="0 0 32 32" aria-hidden="true">
              <rect width="32" height="32" rx="8" fill="#006958" />
              <path d="M6 10l5 13 5-10 5 10 5-13" stroke="white" strokeWidth="2.7" strokeLinecap="round" strokeLinejoin="round" fill="none" />
            </svg>
            WriteWitness
          </div>
          <div className="header-right">
            <span className="meta">Evidence timeline <b>·</b> Read-only offline <b>·</b> Synthetic data</span>
            <span className={`badge badge-${analysis.coverage}`}>{analysis.coverage.toUpperCase()}</span>
            {pendingQueue.length > 0 && (
              <span className="badge badge-pending" data-testid="pending-badge">{pendingQueue.length} buffered</span>
            )}
          </div>
        </div>
      </header>

      <main id="timeline-main" className="wrap">
        {notice && (
          <div className={`banner ${notice.tone}`} role="status" aria-live="polite" data-testid="status-banner">
            {notice.text}
          </div>
        )}

        <div className="toolbar">
          <label htmlFor="sample-select" className="eyebrow">Run</label>
          <select id="sample-select" value={sampleId} onChange={ev => loadSample(ev.target.value)}>
            {TIMELINE_SAMPLES.map(s => (
              <option key={s.id} value={s.id}>{s.label}</option>
            ))}
            {sampleId === "custom" && <option value="custom">Imported local export</option>}
          </select>
          <button type="button" className="btn" onClick={() => setImportOpen(prev => !prev)} aria-expanded={importOpen}>
            Load JSON
          </button>
          <button type="button" className="btn btn-primary" onClick={handleRecheck}>
            Read-only recheck
          </button>
          <button type="button" className="btn" aria-pressed={paused} onClick={togglePause}>
            {paused ? "Resume updates" : "Pause updates"}
          </button>
          {hasMoreSynthetic && (
            <button type="button" className="btn" onClick={handleQueueSampleEvent}>
              Queue sample event
            </button>
          )}
        </div>

        {importOpen && (
          <form className="panel import-box" onSubmit={handleImportSubmit} data-testid="import-panel">
            <div className="eyebrow">Import redacted ww.journal.v1 JSON (stays local, never uploaded)</div>
            <input type="file" accept=".json,application/json" onChange={ev => void handleFilePick(ev)} aria-label="Choose journal JSON file" />
            <textarea
              aria-label="Journal JSON text"
              value={importText}
              onChange={ev => setImportText(ev.target.value)}
              placeholder='{"schema":"ww.journal.v1","stream":"...","head":6,"asOfUs":0,"checksum":"","events":[]}'
            />
            <div className="filters">
              <button type="submit" className="btn btn-primary">Parse & inspect</button>
              <button type="button" className="btn" onClick={() => setImportOpen(false)}>Cancel</button>
            </div>
          </form>
        )}

        <dl className="panel coverage" aria-label="Source coverage">
          <div><dt>Source</dt><dd>{sourceLabel}</dd></div>
          <div><dt>Stream</dt><dd className="mono">{shortID(journal.stream)}</dd></div>
          <div><dt>Journal structure</dt><dd data-testid="structure-status">{analysis.structureStatus.toUpperCase()} ({analysis.observedCount}/{analysis.expectedCount})</dd></div>
          <div><dt>Observation evidence</dt><dd data-testid="evidence-status">{analysis.evidenceStatus.toUpperCase()}</dd></div>
          <div><dt>Checksum</dt><dd data-testid="checksum-status">{analysis.checksumState === "not_verified_format_ok" ? "Structure only · checksum not verified" : analysis.checksumState === "missing" ? "Missing · not verified" : "Invalid format"}</dd></div>
          <div><dt>Unavailable reads</dt><dd>{analysis.unavailableCount}</dd></div>
        </dl>

        {analysis.coverage !== "complete" && (
          <div className="banner warning" role="alert" data-testid="coverage-warning">
            Partial or gapped evidence ({analysis.coverageReasons.join(", ")}). Do not treat this timeline as complete.
          </div>
        )}

        <div className="panel filter-bar" role="search">
          <input
            ref={searchRef}
            id="timeline-search"
            type="search"
            placeholder="Search seq, operation, kind, reason… (/)"
            aria-label="Search timeline"
            value={filter.query}
            onChange={ev => {
              setFilter(prev => ({ ...prev, query: ev.target.value }))
              setScrollTop(0)
            }}
            onKeyDown={ev => {
              if (ev.key === "Escape") {
                setFilter(prev => ({ ...prev, query: "" }))
              }
            }}
          />
          <div className="filters" role="group" aria-label="Event kind filter">
            {(["all", "lifecycle", "readback", "verdict", "review"] as const).map(group => (
              <button
                type="button"
                key={group}
                className="chip"
                aria-pressed={filter.kindGroup === group}
                onClick={() => {
                  setFilter(prev => ({ ...prev, kindGroup: group }))
                  setScrollTop(0)
                }}
              >
                {group === "all" ? "All" : group[0].toUpperCase() + group.slice(1)}
              </button>
            ))}
          </div>
          <select
            aria-label="Window filter"
            value={filter.window}
            onChange={ev => {
              setFilter(prev => ({ ...prev, window: ev.target.value as TimelineFilter["window"] }))
              setScrollTop(0)
            }}
          >
            <option value="all">Any window</option>
            <option value="closed">Closed</option>
            <option value="open">Open</option>
            <option value="unavailable">Unavailable</option>
          </select>
          {(filter.query || filter.kindGroup !== "all" || filter.window !== "all" || filter.operation) && (
            <button
              type="button"
              className="btn"
              onClick={() => {
                setFilter(EMPTY_FILTER)
                setScrollTop(0)
              }}
            >
              Clear filters
            </button>
          )}
        </div>

        <div className="grid">
          <section className="panel timeline-panel" aria-label="Ordered event timeline">
            <div className="timeline-head eyebrow">
              <span>Timeline</span>
              <span className="count" data-testid="row-count">{filtered.length} / {analysis.observedCount}</span>
            </div>
            {filtered.length === 0 ? (
              <div className="empty" data-testid="no-results">
                <p>No observations match the active search or filter criteria.</p>
                <button type="button" className="btn" onClick={() => setFilter(EMPTY_FILTER)}>Clear filters</button>
              </div>
            ) : (
              <div
                ref={viewportRef}
                className="viewport"
                role="listbox"
                aria-label="Events ordered by sequence"
                tabIndex={0}
                onKeyDown={onListKeyDown}
                onScroll={ev => setScrollTop((ev.currentTarget as HTMLDivElement).scrollTop)}
              >
                <div style={{ height: `${win.topSpacerPx}px` }} aria-hidden="true" />
                {visibleSlice.map(ev => (
                  <button
                    type="button"
                    key={`${ev.index}-${ev.seq}`}
                    role="option"
                    aria-selected={selectedEvent?.seq === ev.seq}
                    className="row-btn"
                    data-seq={ev.seq}
                    onClick={() => setSelectedSeq(ev.seq)}
                  >
                    <span className="row-seq mono">#{ev.seq}</span>
                    <span className="row-kind">
                      {ev.kind}
                      {ev.reason ? <span className="row-meta mono"> · {ev.reason}</span> : null}
                    </span>
                    <span className={`badge badge-${ev.kind.startsWith("verdict.") ? ev.kind.slice(8) : ev.kindGroup}`}>
                      {ev.window || ev.kindGroup}
                    </span>
                  </button>
                ))}
                <div style={{ height: `${win.bottomSpacerPx}px` }} aria-hidden="true" />
              </div>
            )}
          </section>

          <section className="panel detail" aria-labelledby="predicate-title">
            {!selectedEvent ? (
              <div>
                <h2 id="predicate-title">Select an observation</h2>
                <p className="explain">Choose any row in the timeline or open a fragment link such as <code>#stream=…&amp;seq=6</code>.</p>
              </div>
            ) : (
              <>
                <div className="detail-head">
                  <span className="eyebrow">Observation seq {selectedEvent.seq} · stage {selectedEvent.stage}</span>
                  <span className={`badge badge-${selectedEvent.kind.startsWith("verdict.") ? selectedEvent.kind.slice(8) : selectedEvent.kindGroup}`}>
                    {selectedEvent.kind.startsWith("verdict.") ? selectedEvent.kind.slice(8) : selectedEvent.kindGroup.toUpperCase()}
                  </span>
                </div>
                <h2 id="predicate-title">{selectedEvent.kind}</h2>
                <div className="why-box" data-testid="predicate-explanation">
                  <strong>Predicate &amp; outcome explanation</strong>
                  <p>{explanation}</p>
                </div>

                <dl className="evidence">
                  <div><dt>Operation</dt><dd><code>{selectedEvent.operation}</code></dd></div>
                  <div><dt>Window finality</dt><dd>{selectedEvent.window || "n/a (not a readback event)"}</dd></div>
                  <div><dt>Attributed changes</dt><dd>{selectedEvent.kind === "readback.observed" ? formatChangesLabel(selectedEvent.changes) : "n/a"}</dd></div>
                  <div><dt>Reason code</dt><dd><code>{selectedEvent.reason || "none"}</code></dd></div>
                  <div><dt>Reported tool reply</dt><dd>{reportedReply || "not recorded in journal export"}</dd></div>
                  <div><dt>Operation verdict</dt><dd>{selectedOp?.verdict || "pending / unclaimed"}{selectedOp?.escalated ? " · escalated" : ""}{selectedOp?.acknowledged ? " · acknowledged" : ""}</dd></div>
                  <div><dt>Relative offset</dt><dd className="mono">+{selectedEvent.offsetMs.toFixed(1)} ms</dd></div>
                </dl>

                <div className="link-row">
                  <button type="button" className="btn btn-primary" onClick={handleCopyLink}>
                    Link this observation
                  </button>
                  <button
                    type="button"
                    className="btn"
                    onClick={() => {
                      setFilter(prev => ({ ...prev, operation: prev.operation === selectedEvent.operation ? "" : selectedEvent.operation }))
                      setScrollTop(0)
                    }}
                  >
                    {filter.operation === selectedEvent.operation ? "Show all operations" : "Filter this operation"}
                  </button>
                  {copiedLink && <code data-testid="deep-link">{copiedLink}</code>}
                </div>
              </>
            )}

            {recheck && (
              <div className="recheck-box" data-testid="recheck-panel">
                <div className="eyebrow">
                  <span>Read-only recheck</span>
                  <span className={`badge badge-${recheck.structureValid && recheck.evidenceSufficient ? "partial" : "gap"}`}>
                    {recheck.structureValid ? "STRUCTURE ONLY" : "INVALID"}
                  </span>
                </div>
                <p>{recheck.checksumNote}</p>
                <p>Structure: <code>{recheck.structureStatus}</code> · Observation evidence: <code>{recheck.evidenceStatus}</code> · Checksum verified: <code>false</code></p>
                {recheck.issues.length === 0 ? (
                  <p>Sequence continuity, atomic pairs, stage ordering, and field checks passed locally. Run <code>bin/ww replay</code> to verify the rolling checksum.</p>
                ) : (
                  <ul>
                    {recheck.issues.map((iss, i) => (
                      <li key={`${iss.code}-${iss.seq}-${i}`}><code>{iss.code}</code> (seq {iss.seq}): {iss.message}</li>
                    ))}
                  </ul>
                )}
              </div>
            )}
          </section>
        </div>

        <footer>
          Read-only offline evidence viewer. Makes zero network calls, holds zero credentials, and cannot approve or dispatch writes. 10,000-row replay is exercised only in synthetic frontend tests without expanding approval snapshot caps.
        </footer>
      </main>
    </>
  )
}

createRoot(document.getElementById("root")!).render(<TimelineApp />)
