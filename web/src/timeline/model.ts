export interface TimelineEvent {
  seq: number
  operation: string
  stage: number
  kind: string
  occurredUs: number
  deadlineUs: number
  window: string
  changes: number
  reason: string
}

export interface JournalExport {
  schema: "ww.journal.v1"
  stream: string
  head: number
  asOfUs: number
  checksum: string
  events: TimelineEvent[]
}

export interface IndexedEvent extends TimelineEvent {
  index: number
  kindGroup: "lifecycle" | "readback" | "verdict" | "review"
  searchKey: string
  offsetMs: number
}

export type CoverageStatus = "complete" | "partial" | "gap"
export type StructureStatus = "valid" | "invalid"
export type EvidenceStatus = "sufficient" | "insufficient" | "none"
export type ChecksumStatus = "not_verified_format_ok" | "missing" | "invalid_format"

export interface OperationSummary {
  operation: string
  firstSeq: number
  lastSeq: number
  eventCount: number
  latestKind: string
  latestStage: number
  verdict: "" | "CONFIRMED" | "CONFLICT" | "UNKNOWN" | "NO_EFFECT"
  reason: string
  window: string
  changes: number
  escalated: boolean
  acknowledged: boolean
}

export interface RecheckIssue {
  code:
    | "sequence_gap"
    | "duplicate_seq"
    | "out_of_order"
    | "head_mismatch"
    | "incomplete_pair"
    | "unknown_kind"
    | "invalid_stage"
    | "invalid_transition"
    | "invalid_field"
    | "invalid_id_format"
    | "exceeds_replay_cap"
    | "missing_checksum"
    | "unavailable_observation"
  seq: number
  message: string
}

export interface TimelineAnalysis {
  coverage: CoverageStatus
  coverageReasons: string[]
  structureStatus: StructureStatus
  evidenceStatus: EvidenceStatus
  checksumState: ChecksumStatus
  replayCapExceeded: boolean
  expectedCount: number
  observedCount: number
  uniqueSeqCount: number
  duplicateCount: number
  missingSeqs: number[]
  missingSeqTotal: number
  unavailableCount: number
  issues: RecheckIssue[]
  operations: Map<string, OperationSummary>
  indexedEvents: IndexedEvent[]
  baseUs: number
}

export interface VerdictExplanation {
  operation: string
  verdict: string
  reason: string
  window: string
  changes: number
  explanation: string
}

export interface RecheckResult {
  structureValid: boolean
  evidenceSufficient: boolean
  checksumVerified: false
  ok: boolean
  checkedEvents: number
  checkedHead: number
  coverage: CoverageStatus
  structureStatus: StructureStatus
  evidenceStatus: EvidenceStatus
  checksumNote: string
  issues: RecheckIssue[]
  verdicts: VerdictExplanation[]
}

export interface TimelineFilter {
  query: string
  kindGroup: "all" | "lifecycle" | "readback" | "verdict" | "review"
  window: "all" | "closed" | "open" | "unavailable"
  operation: string
}

export interface DeepLink {
  stream: string
  operation: string
  seq: number | null
  invalidParams: string[]
}

export interface DeepLinkResolution {
  ok: boolean
  seq: number | null
  operation: string
  message: string
}

export interface VirtualWindow {
  startIndex: number
  endIndex: number
  topSpacerPx: number
  bottomSpacerPx: number
}

export const MAX_IMPORT_BYTES = 8 * 1024 * 1024
export const MAX_IMPORT_EVENTS = 20_000
export const MAX_STRING_LEN = 128
export const REPLAY_HISTORY_CAP = 128

const FORBIDDEN_KEYS = new Set([
  "body",
  "payload",
  "token",
  "cookie",
  "csrf",
  "password",
  "secret",
  "authorization",
  "note",
])

const HEX_64 = /^[0-9a-f]{64}$/i
const ID_SAFE = /^[A-Za-z0-9_.:-]{1,80}$/
const UUID_V4 = /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/

const ALLOWED_KINDS = new Set([
  "proposal.created",
  "policy.review_required",
  "review.approved",
  "review.denied",
  "dispatch.claimed",
  "readback.observed",
  "verdict.CONFIRMED",
  "verdict.NO_EFFECT",
  "verdict.CONFLICT",
  "verdict.UNKNOWN",
  "review.required",
  "review.acknowledged",
])

const ALLOWED_REASONS = new Set([
  "exact_change",
  "final_empty",
  "wrong_ticket",
  "wrong_visibility",
  "wrong_body",
  "duplicate_creation",
  "collateral_change",
  "observation_unavailable",
  "missing_visibility",
  "missing_body",
  "missing_ticket",
  "missing_note_id",
  "open_window",
  "incomplete_history",
  "missing_identity",
  "inconsistent_change",
  "incomplete_scope",
  "missing_fields",
  "untrusted_observation",
])

export const EMPTY_FILTER: TimelineFilter = {
  query: "",
  kindGroup: "all",
  window: "all",
  operation: "",
}

export function classifyKindGroup(kind: string): "lifecycle" | "readback" | "verdict" | "review" {
  if (kind === "readback.observed") return "readback"
  if (kind.startsWith("verdict.")) return "verdict"
  if (kind.startsWith("review.")) return "review"
  return "lifecycle"
}

export function formatChangesLabel(changes: number): string {
  if (changes === -1) return "Unavailable (missing evidence)"
  if (changes === 0) return "0 attributed changes"
  if (changes === 1) return "1 attributed change"
  if (changes >= 2) return `${changes}+ attributed changes`
  return `Unknown (${changes})`
}

export function explainReason(verdict: string, reason: string, reportedReply?: string): string {
  const prefix = reportedReply === "accepted"
    ? "Even though the tool reported accepted, "
    : reportedReply === "connection_lost"
      ? "Because the reply was lost, "
      : reportedReply === "tool_error"
        ? "A tool error alone cannot prove absence, and "
        : ""
  switch (reason) {
    case "exact_change":
      return `${prefix}the closed target view contained exactly one matching internal change with no extra attributable mutations.`
    case "wrong_visibility":
      return `${prefix}independent readback observed a public note where approval allowed only an internal note, proving CONFLICT.`
    case "wrong_body":
      return `${prefix}independent readback observed a body mismatch relative to the approved immutable payload.`
    case "wrong_ticket":
      return `${prefix}independent readback observed a change on the wrong ticket target.`
    case "duplicate_creation":
      return `${prefix}independent readback observed two or more attributable creations for a single-use approval.`
    case "collateral_change":
      return `${prefix}independent readback detected an extra unapproved attributable mutation inside the same operation window.`
    case "missing_visibility":
      return `${prefix}visibility was withheld from the observer. Internal and public outcomes produce identical observations, so the verifier must abstain as UNKNOWN.`
    case "missing_body":
      return `${prefix}the body field was absent (NULL), so exact agreement could not be verified and the verifier abstained as UNKNOWN.`
    case "missing_identity":
      return `${prefix}change attribution or operation identity was incomplete, preventing safe confirmation or absence proof.`
    case "open_window":
      return `${prefix}the target window was still open. Later committed writes could still arrive, so the verifier stayed UNKNOWN.`
    case "observation_unavailable":
    case "observer_unavailable":
      return `${prefix}the observer could not read the target window snapshot, so no effect or absence claim can be established (UNKNOWN).`
    case "inconsistent_change":
      return `${prefix}replayed copies of the same change ID disagreed across fields, forcing abstention as UNKNOWN.`
    case "final_empty":
      return `${prefix}the target closed the window and exposed a complete empty change set, proving NO_EFFECT.`
    default:
      if (verdict === "UNKNOWN") {
        return `${prefix}required evidence was missing or incomplete, so the verifier abstained rather than assuming success.`
      }
      if (verdict === "CONFLICT") {
        return `${prefix}the observed target state contradicted the approved contract.`
      }
      if (verdict === "NO_EFFECT") {
        return `${prefix}the closed target window confirmed zero attributable changes.`
      }
      return "Recorded lifecycle fact in the append-only journal."
  }
}

export function eventKindExplanation(kind: string): string {
  switch (kind) {
    case "proposal.created":
      return "Immutable typed proposal recorded with scoped slot binding."
    case "policy.review_required":
      return "Finite policy elevated this write proposal to human approval."
    case "review.approved":
      return "Separately authenticated reviewer minted a short-lived single-use grant."
    case "review.denied":
      return "Reviewer rejected the proposal; zero dispatch claim can follow."
    case "dispatch.claimed":
      return "Single-use grant consumed and task quota reserved before sending."
    case "readback.observed":
      return "Independent observer recorded window finality and attributed change count."
    case "verdict.CONFIRMED":
      return "Pure verifier proved one exact, final, attributable change."
    case "verdict.CONFLICT":
      return "Pure verifier proved an attributable contradiction to the approved intent."
    case "verdict.UNKNOWN":
      return "Pure verifier abstained because deciding evidence or finality was missing."
    case "verdict.NO_EFFECT":
      return "Pure verifier proved final absence in a closed empty window."
    case "review.required":
      return "Final recovery read remained UNKNOWN; escalated for human acknowledgement."
    case "review.acknowledged":
      return "Reviewer acknowledged the unresolved outcome without clearing the spent grant."
    default:
      return "Unrecognized event kind. Structural validation flagged this record."
  }
}

function rejectForbiddenKeys(obj: Record<string, unknown>, path: string): string | null {
  for (const key of Object.keys(obj)) {
    if (FORBIDDEN_KEYS.has(key.toLowerCase())) {
      return `Rejected unredacted field "${key}" in ${path}.`
    }
  }
  return null
}

function verdictSupports(windowState: string, changes: number, verdict: string, reason: string): boolean {
  if (!ALLOWED_REASONS.has(reason)) return false
  if (windowState === "unavailable") {
    return verdict === "UNKNOWN" && reason === "observation_unavailable"
  }
  switch (verdict) {
    case "CONFIRMED":
      return windowState === "closed" && changes === 1 && reason === "exact_change"
    case "NO_EFFECT":
      return windowState === "closed" && changes === 0 && reason === "final_empty"
    case "CONFLICT":
      if (reason === "duplicate_creation") return changes === 2
      return (
        reason === "wrong_ticket" ||
        reason === "wrong_visibility" ||
        reason === "wrong_body" ||
        reason === "collateral_change"
      ) && changes > 0
    case "UNKNOWN":
      if (reason === "open_window") return windowState === "open"
      return (
        reason === "missing_ticket" ||
        reason === "missing_body" ||
        reason === "missing_visibility" ||
        reason === "incomplete_scope" ||
        reason === "incomplete_history" ||
        reason === "missing_identity" ||
        reason === "missing_note_id" ||
        reason === "inconsistent_change" ||
        reason === "untrusted_observation" ||
        reason === "missing_fields"
      )
    default:
      return false
  }
}

export function parseJournalExport(
  raw: string,
): { ok: true; journal: JournalExport } | { ok: false; error: string } {
  if (raw.length > MAX_IMPORT_BYTES) {
    return { ok: false, error: `Input exceeds ${MAX_IMPORT_BYTES} byte import limit.` }
  }
  let parsed: unknown
  try {
    parsed = JSON.parse(raw)
  } catch {
    return { ok: false, error: "Input is not valid JSON." }
  }
  if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) {
    return { ok: false, error: "Journal export must be a JSON object." }
  }
  const root = parsed as Record<string, unknown>
  const rootErr = rejectForbiddenKeys(root, "root")
  if (rootErr) return { ok: false, error: rootErr }
  if (root.schema !== "ww.journal.v1") {
    return { ok: false, error: 'Unsupported schema. Expected "ww.journal.v1".' }
  }
  if (typeof root.stream !== "string" || root.stream.length > MAX_STRING_LEN || !ID_SAFE.test(root.stream)) {
    return { ok: false, error: "Invalid stream identifier." }
  }
  if (typeof root.head !== "number" || !Number.isSafeInteger(root.head) || root.head < 0) {
    return { ok: false, error: "Invalid stream head sequence." }
  }
  if (typeof root.asOfUs !== "number" || !Number.isSafeInteger(root.asOfUs) || root.asOfUs < 0) {
    return { ok: false, error: "Invalid asOfUs timestamp." }
  }
  const checksum = typeof root.checksum === "string" && root.checksum.length <= MAX_STRING_LEN ? root.checksum : ""
  if (!Array.isArray(root.events)) {
    return { ok: false, error: "Journal export events must be an array." }
  }
  if (root.events.length > MAX_IMPORT_EVENTS) {
    return { ok: false, error: `Journal export exceeds ${MAX_IMPORT_EVENTS} event limit.` }
  }
  const events: TimelineEvent[] = []
  for (let i = 0; i < root.events.length; i++) {
    const item = root.events[i]
    if (!item || typeof item !== "object" || Array.isArray(item)) {
      return { ok: false, error: `Event at index ${i} must be an object.` }
    }
    const row = item as Record<string, unknown>
    const keyErr = rejectForbiddenKeys(row, `events[${i}]`)
    if (keyErr) return { ok: false, error: keyErr }
    if (typeof row.seq !== "number" || !Number.isSafeInteger(row.seq) || row.seq < 1) {
      return { ok: false, error: `Event at index ${i} has an invalid seq.` }
    }
    if (typeof row.operation !== "string" || row.operation.length > MAX_STRING_LEN || !ID_SAFE.test(row.operation)) {
      return { ok: false, error: `Event at index ${i} has an invalid operation ID.` }
    }
    if (typeof row.stage !== "number" || !Number.isSafeInteger(row.stage) || row.stage < 1) {
      return { ok: false, error: `Event at index ${i} has an invalid stage.` }
    }
    if (typeof row.kind !== "string" || row.kind.length === 0 || row.kind.length > 64) {
      return { ok: false, error: `Event at index ${i} has an invalid kind.` }
    }
    const occurredUs = typeof row.occurredUs === "number" && Number.isSafeInteger(row.occurredUs) ? row.occurredUs : 0
    const deadlineUs = typeof row.deadlineUs === "number" && Number.isSafeInteger(row.deadlineUs) ? row.deadlineUs : 0
    const windowState = typeof row.window === "string" && row.window.length <= 32 ? row.window : ""
    const changes = typeof row.changes === "number" && Number.isSafeInteger(row.changes) ? row.changes : -1
    const reason = typeof row.reason === "string" && row.reason.length <= 64 ? row.reason : ""
    events.push({
      seq: row.seq,
      operation: row.operation,
      stage: row.stage,
      kind: row.kind,
      occurredUs,
      deadlineUs,
      window: windowState,
      changes,
      reason,
    })
  }
  return {
    ok: true,
    journal: {
      schema: "ww.journal.v1",
      stream: root.stream,
      head: root.head,
      asOfUs: root.asOfUs,
      checksum,
      events,
    },
  }
}

interface OpMachine {
  stage: number
  state: string
  disposition: string
  deadline: number
  window: string
  changes: number
}

export function analyzeTimeline(journal: JournalExport): TimelineAnalysis {
  const events = journal.events
  const baseUs = events.length > 0 ? events[0].occurredUs : journal.asOfUs
  const issues: RecheckIssue[] = []
  const reasons = new Set<string>()
  const seenSeq = new Set<number>()
  let duplicateCount = 0
  let outOfOrder = false
  let prevSeq = 0
  let unavailableCount = 0
  let openReadCount = 0
  let unknownVerdictCount = 0
  let readbackCount = 0
  let maxSeq = 0
  let pairedOp = ""
  const pushIssue = (issue: RecheckIssue) => {
    if (issues.length < 32) issues.push(issue)
  }

  if (!UUID_V4.test(journal.stream)) {
    reasons.add("invalid_id_format")
    pushIssue({ code: "invalid_id_format", seq: 0, message: "Stream ID is not a canonical UUIDv4." })
  }
  if (journal.asOfUs <= 0) {
    reasons.add("invalid_field")
    pushIssue({ code: "invalid_field", seq: 0, message: "Export asOfUs must be a positive microsecond timestamp." })
  }
  const replayCapExceeded = journal.head > REPLAY_HISTORY_CAP || events.length > REPLAY_HISTORY_CAP
  if (replayCapExceeded) {
    reasons.add("exceeds_replay_cap")
  }

  const operations = new Map<string, OperationSummary>()
  const machines = new Map<string, OpMachine>()
  const indexedEvents: IndexedEvent[] = new Array(events.length)
  let structuralError = false

  for (let i = 0; i < events.length; i++) {
    const e = events[i]
    if (e.seq > maxSeq) maxSeq = e.seq
    if (seenSeq.has(e.seq)) {
      duplicateCount++
      structuralError = true
      reasons.add("duplicate_seq")
      pushIssue({ code: "duplicate_seq", seq: e.seq, message: `Duplicate event sequence ${e.seq}.` })
    } else {
      seenSeq.add(e.seq)
    }
    if (i > 0 && e.seq < prevSeq) {
      outOfOrder = true
      structuralError = true
      reasons.add("out_of_order")
      pushIssue({ code: "out_of_order", seq: e.seq, message: `Sequence ${e.seq} appeared after ${prevSeq}.` })
    }
    prevSeq = e.seq

    if (!UUID_V4.test(e.operation)) {
      structuralError = true
      reasons.add("invalid_id_format")
      pushIssue({ code: "invalid_id_format", seq: e.seq, message: `Event seq ${e.seq} operation ID is not a canonical UUIDv4.` })
    }
    if (e.occurredUs <= 0) {
      structuralError = true
      reasons.add("invalid_field")
      pushIssue({ code: "invalid_field", seq: e.seq, message: `Event seq ${e.seq} has non-positive occurredUs.` })
    }
    if (!ALLOWED_KINDS.has(e.kind)) {
      structuralError = true
      reasons.add("unknown_kind")
      pushIssue({ code: "unknown_kind", seq: e.seq, message: `Event seq ${e.seq} has unknown kind "${e.kind}".` })
    }

    // Strict field checks matching db/sql/events.sql and internal/proposal/replay.go.
    if (e.kind !== "readback.observed" && (e.window !== "" || e.changes !== -1)) {
      structuralError = true
      reasons.add("invalid_field")
      pushIssue({ code: "invalid_field", seq: e.seq, message: `Non-readback event "${e.kind}" at seq ${e.seq} must leave window empty and changes=-1.` })
    }
    if (e.kind !== "proposal.created" && e.kind !== "review.approved" && e.deadlineUs !== 0) {
      structuralError = true
      reasons.add("invalid_field")
      pushIssue({ code: "invalid_field", seq: e.seq, message: `Event "${e.kind}" at seq ${e.seq} must have deadlineUs=0.` })
    }
    if (!e.kind.startsWith("verdict.") && e.reason !== "") {
      structuralError = true
      reasons.add("invalid_field")
      pushIssue({ code: "invalid_field", seq: e.seq, message: `Non-verdict event "${e.kind}" at seq ${e.seq} must have empty reason.` })
    }

    // Atomic pair enforcement across consecutive events.
    if (pairedOp !== "" && pairedOp !== e.operation) {
      structuralError = true
      reasons.add("incomplete_pair")
      pushIssue({ code: "incomplete_pair", seq: e.seq, message: `Atomic pair for ${pairedOp} was interrupted before seq ${e.seq}.` })
      pairedOp = ""
    }

    let m = machines.get(e.operation)
    if (!m) {
      m = { stage: 0, state: "", disposition: "", deadline: 0, window: "", changes: -1 }
      machines.set(e.operation, m)
    }
    if (e.stage !== m.stage + 1) {
      structuralError = true
      reasons.add("invalid_stage")
      pushIssue({ code: "invalid_stage", seq: e.seq, message: `Event seq ${e.seq} (${e.kind}) has stage ${e.stage}, expected ${m.stage + 1}.` })
    } else if (ALLOWED_KINDS.has(e.kind)) {
      let okTransition = false
      switch (e.stage) {
        case 1:
          m.deadline = e.deadlineUs
          okTransition = e.kind === "proposal.created" && m.deadline > 0
          break
        case 2:
          m.state = "PENDING"
          okTransition = e.kind === "policy.review_required"
          break
        case 3:
          if (e.kind === "review.denied") {
            m.state = "DENIED"
            okTransition = true
          } else if (e.kind === "review.approved" && e.deadlineUs > 0 && e.deadlineUs <= m.deadline) {
            m.state = "APPROVED"
            m.deadline = e.deadlineUs
            okTransition = true
          }
          break
        case 4:
          if (e.kind === "dispatch.claimed" && m.state === "APPROVED") {
            m.state = "DISPATCHING"
            okTransition = true
          }
          break
        case 5:
        case 7:
        case 9:
        case 11:
        case 13:
          if (m.disposition === "" && (e.stage === 5 || m.state === "UNKNOWN")) {
            if (e.kind === "review.required" && m.state === "UNKNOWN") {
              m.disposition = "required"
              okTransition = true
            } else if (e.stage !== 13 && e.kind === "readback.observed") {
              m.window = e.window
              m.changes = e.changes
              okTransition =
                (m.window === "unavailable" && m.changes === -1) ||
                ((m.window === "open" || m.window === "closed") && m.changes >= 0 && m.changes <= 2)
            }
          }
          break
        case 6:
        case 8:
        case 10:
        case 12:
        case 14:
          if (m.disposition === "required") {
            if (e.kind === "review.acknowledged") {
              m.disposition = "acknowledged"
              okTransition = true
            }
          } else if (e.stage !== 14 && e.kind.startsWith("verdict.")) {
            const outcome = e.kind.slice(8)
            if (verdictSupports(m.window, m.changes, outcome, e.reason)) {
              m.state = outcome
              okTransition = true
            }
          }
          break
        default:
          okTransition = false
      }
      if (!okTransition) {
        structuralError = true
        reasons.add("invalid_transition")
        pushIssue({ code: "invalid_transition", seq: e.seq, message: `Invalid lifecycle transition "${e.kind}" at stage ${e.stage} (seq ${e.seq}).` })
      }
      m.stage = e.stage
    }
    pairedOp = e.stage === 1 || e.kind === "readback.observed" ? e.operation : ""

    if (e.kind === "readback.observed") {
      readbackCount++
      if (e.window === "unavailable" || e.changes === -1) {
        unavailableCount++
        reasons.add("unavailable_observation")
        pushIssue({ code: "unavailable_observation", seq: e.seq, message: `Observation at seq ${e.seq} reported unavailable target evidence.` })
      } else if (e.window === "open") {
        openReadCount++
      }
    } else if (e.kind === "verdict.UNKNOWN") {
      unknownVerdictCount++
    }

    let op = operations.get(e.operation)
    if (!op) {
      op = {
        operation: e.operation,
        firstSeq: e.seq,
        lastSeq: e.seq,
        eventCount: 0,
        latestKind: e.kind,
        latestStage: e.stage,
        verdict: "",
        reason: "",
        window: "",
        changes: -1,
        escalated: false,
        acknowledged: false,
      }
      operations.set(e.operation, op)
    }
    op.eventCount++
    if (e.seq < op.firstSeq) op.firstSeq = e.seq
    if (e.seq >= op.lastSeq) {
      op.lastSeq = e.seq
      op.latestKind = e.kind
      op.latestStage = e.stage
    }
    if (e.kind === "readback.observed") {
      op.window = e.window
      op.changes = e.changes
    } else if (e.kind === "verdict.CONFIRMED") {
      op.verdict = "CONFIRMED"
      op.reason = e.reason
    } else if (e.kind === "verdict.CONFLICT") {
      op.verdict = "CONFLICT"
      op.reason = e.reason
    } else if (e.kind === "verdict.UNKNOWN") {
      op.verdict = "UNKNOWN"
      op.reason = e.reason
    } else if (e.kind === "verdict.NO_EFFECT") {
      op.verdict = "NO_EFFECT"
      op.reason = e.reason
    } else if (e.kind === "review.required") {
      op.escalated = true
    } else if (e.kind === "review.acknowledged") {
      op.acknowledged = true
    }

    const kindGroup = classifyKindGroup(e.kind)
    indexedEvents[i] = {
      ...e,
      index: i,
      kindGroup,
      offsetMs: Math.max(0, (e.occurredUs - baseUs) / 1000),
      searchKey: `${e.seq} ${e.operation} ${e.kind} ${e.reason} ${e.window} ${kindGroup}`.toLowerCase(),
    }
  }

  if (pairedOp !== "") {
    structuralError = true
    reasons.add("incomplete_pair")
    pushIssue({ code: "incomplete_pair", seq: maxSeq, message: `Trailing atomic pair for ${pairedOp} is incomplete at end of stream.` })
  }

  // Compute missing sequences via sorted unique intervals — O(n log n), never iterating 1..maxSeq.
  const expectedCount = Math.max(journal.head, maxSeq)
  const uniqueSorted = [...seenSeq].sort((a, b) => a - b)
  const missingSeqs: number[] = []
  let missingSeqTotal = 0
  const recordGap = (start: number, end: number) => {
    if (end < start) return
    missingSeqTotal += end - start + 1
    for (let s = start; s <= end && missingSeqs.length < 12; s++) {
      missingSeqs.push(s)
    }
  }
  let cursor = 1
  for (const s of uniqueSorted) {
    if (s > cursor) {
      recordGap(cursor, s - 1)
    }
    cursor = s + 1
  }
  if (expectedCount >= cursor) {
    recordGap(cursor, expectedCount)
  }
  if (missingSeqTotal > 0) {
    structuralError = true
    reasons.add("sequence_gap")
    issues.unshift({
      code: "sequence_gap",
      seq: missingSeqs[0],
      message: `Missing ${missingSeqTotal} sequence number(s) between 1 and ${expectedCount} (e.g. ${missingSeqs.slice(0, 6).join(", ")}).`,
    })
  }
  if (journal.head !== maxSeq || journal.head < 1) {
    structuralError = true
    reasons.add("head_mismatch")
    pushIssue({
      code: "head_mismatch",
      seq: maxSeq,
      message: `Declared stream head ${journal.head} differs from highest observed seq ${maxSeq} (or is < 1).`,
    })
  }

  let checksumState: ChecksumStatus = "missing"
  if (journal.checksum) {
    checksumState = HEX_64.test(journal.checksum) ? "not_verified_format_ok" : "invalid_format"
    if (checksumState === "invalid_format") {
      structuralError = true
      reasons.add("invalid_field")
      pushIssue({ code: "invalid_field", seq: 0, message: "Checksum field does not match 64-character hex format." })
    }
  } else {
    reasons.add("missing_checksum")
    pushIssue({
      code: "missing_checksum",
      seq: 0,
      message: "Export carries no rolling SHA-256 checksum.",
    })
  }

  const structureStatus: StructureStatus = structuralError || outOfOrder || duplicateCount > 0 ? "invalid" : "valid"
  const evidenceStatus: EvidenceStatus = readbackCount === 0
    ? "none"
    : unavailableCount > 0 || openReadCount > 0 || unknownVerdictCount > 0
      ? "insufficient"
      : "sufficient"

  let coverage: CoverageStatus = "complete"
  if (missingSeqTotal > 0) {
    coverage = "gap"
  } else if (structureStatus === "invalid" || evidenceStatus === "insufficient" || checksumState !== "not_verified_format_ok") {
    coverage = "partial"
  }

  return {
    coverage,
    coverageReasons: [...reasons],
    structureStatus,
    evidenceStatus,
    checksumState,
    replayCapExceeded,
    expectedCount,
    observedCount: events.length,
    uniqueSeqCount: seenSeq.size,
    duplicateCount,
    missingSeqs,
    missingSeqTotal,
    unavailableCount,
    issues,
    operations,
    indexedEvents,
    baseUs,
  }
}

export function runReadOnlyRecheck(journal: JournalExport, reportedReply?: string): RecheckResult {
  const analysis = analyzeTimeline(journal)
  const verdicts: VerdictExplanation[] = []
  for (const op of analysis.operations.values()) {
    if (op.verdict) {
      verdicts.push({
        operation: op.operation,
        verdict: op.verdict,
        reason: op.reason,
        window: op.window,
        changes: op.changes,
        explanation: explainReason(op.verdict, op.reason, reportedReply),
      })
    }
  }
  const checksumNote = analysis.checksumState === "not_verified_format_ok"
    ? "Structure only · checksum not verified (64-hex format present; no external trust anchor or CLI replay executed here)."
    : analysis.checksumState === "invalid_format"
      ? "Checksum field is not 64-character hex and is not verified."
      : "Structure only · no checksum present in this export."
  const structureValid = analysis.structureStatus === "valid"
  const evidenceSufficient = analysis.evidenceStatus !== "insufficient"
  return {
    structureValid,
    evidenceSufficient,
    checksumVerified: false,
    ok: structureValid && evidenceSufficient && analysis.coverage === "complete",
    checkedEvents: analysis.observedCount,
    checkedHead: journal.head,
    coverage: analysis.coverage,
    structureStatus: analysis.structureStatus,
    evidenceStatus: analysis.evidenceStatus,
    checksumNote,
    issues: analysis.issues,
    verdicts,
  }
}

export function filterTimelineEvents(events: IndexedEvent[], filter: TimelineFilter): IndexedEvent[] {
  const q = filter.query.trim().toLowerCase()
  const { kindGroup, window: winFilter, operation } = filter
  if (!q && kindGroup === "all" && winFilter === "all" && !operation) {
    return events
  }
  const out: IndexedEvent[] = []
  for (let i = 0; i < events.length; i++) {
    const e = events[i]
    if (operation && e.operation !== operation) continue
    if (kindGroup !== "all" && e.kindGroup !== kindGroup) continue
    if (winFilter !== "all" && e.window !== winFilter) continue
    if (q && !e.searchKey.includes(q)) continue
    out.push(e)
  }
  return out
}

export function computeWindow(
  total: number,
  scrollTop: number,
  viewportHeight: number,
  rowHeight: number,
  overscan: number,
): VirtualWindow {
  if (total <= 0 || rowHeight <= 0) {
    return { startIndex: 0, endIndex: 0, topSpacerPx: 0, bottomSpacerPx: 0 }
  }
  const safeScroll = Math.max(0, scrollTop)
  const firstVisible = Math.floor(safeScroll / rowHeight)
  const visibleCount = Math.max(1, Math.ceil(viewportHeight / rowHeight))
  const startIndex = Math.max(0, Math.min(total - 1, firstVisible - overscan))
  const endIndex = Math.min(total, Math.max(startIndex + 1, firstVisible + visibleCount + overscan))
  return {
    startIndex,
    endIndex,
    topSpacerPx: startIndex * rowHeight,
    bottomSpacerPx: Math.max(0, (total - endIndex) * rowHeight),
  }
}

export function parseDeepLink(hash: string): DeepLink {
  const cleaned = hash.startsWith("#") ? hash.slice(1) : hash
  if (!cleaned) return { stream: "", operation: "", seq: null, invalidParams: [] }
  const params = new URLSearchParams(cleaned)
  const invalidParams: string[] = []
  const rawStream = params.get("stream")
  const rawOp = params.get("op")
  const rawSeq = params.get("seq")
  let stream = ""
  if (rawStream !== null) {
    if (ID_SAFE.test(rawStream)) stream = rawStream
    else invalidParams.push("stream")
  }
  let operation = ""
  if (rawOp !== null) {
    if (ID_SAFE.test(rawOp)) operation = rawOp
    else invalidParams.push("op")
  }
  let seq: number | null = null
  if (rawSeq !== null) {
    if (/^[1-9][0-9]{0,7}$/.test(rawSeq)) seq = Number(rawSeq)
    else invalidParams.push("seq")
  }
  return { stream, operation, seq, invalidParams }
}

export function resolveDeepLink(link: DeepLink, journal: JournalExport): DeepLinkResolution {
  if (link.invalidParams.length > 0) {
    return {
      ok: false,
      seq: null,
      operation: "",
      message: `Invalid observation link parameter(s): ${link.invalidParams.join(", ")}.`,
    }
  }
  if (!link.stream && !link.operation && link.seq === null) {
    return { ok: false, seq: null, operation: "", message: "" }
  }
  if (link.stream && link.stream !== journal.stream) {
    return {
      ok: false,
      seq: null,
      operation: "",
      message: `Stream ${link.stream} does not match the loaded stream (${journal.stream}).`,
    }
  }
  if (link.seq !== null) {
    const matches = journal.events.filter(e => e.seq === link.seq)
    if (matches.length === 0) {
      return {
        ok: false,
        seq: null,
        operation: "",
        message: `Observation seq ${link.seq} was not found in the loaded stream.`,
      }
    }
    if (matches.length > 1) {
      return {
        ok: false,
        seq: null,
        operation: "",
        message: `Ambiguous link: ${matches.length} events share seq ${link.seq}.`,
      }
    }
    if (link.operation && matches[0].operation !== link.operation) {
      return {
        ok: false,
        seq: null,
        operation: "",
        message: `Observation link mismatch: seq ${link.seq} belongs to a different operation than requested.`,
      }
    }
    return {
      ok: true,
      seq: matches[0].seq,
      operation: link.operation ? matches[0].operation : "",
      message: `Opened linked observation seq ${matches[0].seq}.`,
    }
  }
  const opMatches = journal.events.filter(e => e.operation === link.operation)
  if (opMatches.length === 0) {
    return {
      ok: false,
      seq: null,
      operation: "",
      message: `Operation ${link.operation} was not found in the loaded stream.`,
    }
  }
  return {
    ok: true,
    seq: opMatches[opMatches.length - 1].seq,
    operation: link.operation,
    message: `Filtered to linked operation (${opMatches.length} event(s)).`,
  }
}

export function formatDeepLink(link: { stream?: string; operation?: string; seq?: number | null }): string {
  const params = new URLSearchParams()
  if (link.stream) params.set("stream", link.stream)
  if (link.operation) params.set("op", link.operation)
  if (link.seq !== undefined && link.seq !== null && link.seq >= 1) params.set("seq", String(link.seq))
  const str = params.toString()
  return str ? `#${str}` : ""
}
