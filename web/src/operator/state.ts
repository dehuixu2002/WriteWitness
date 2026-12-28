import type { SnapshotItem } from "./api"

export type QueueFilter = "all" | "pending" | "review" | "resolved"

export const RUN_ID_PATTERN = /^[A-Za-z0-9_.:-]{1,80}$/

export function filterItems(items: SnapshotItem[], filter: QueueFilter): SnapshotItem[] {
  switch (filter) {
    case "pending":
      return items.filter(it => it.state === "PENDING")
    case "review":
      return items.filter(it => it.disposition === "required")
    case "resolved":
      return items.filter(it => it.state !== "PENDING" && it.disposition !== "required")
    default:
      return items
  }
}

export function revealWhitespace(body: string): string {
  return body
    .replaceAll(" ", "·")
    .replaceAll("\t", "→\t")
    .replaceAll("\r", "␍")
    .replaceAll("\n", "↵\n")
}

export function stateSummary(state: string, disposition?: string): string {
  if (disposition === "required") {
    return "Evidence could not settle this operation. Acknowledge to record that you reviewed it; the outcome stays UNKNOWN."
  }
  switch (state) {
    case "PENDING":
      return "Review the exact ticket, visibility, body, deadline and policy before making a one-time decision."
    case "APPROVED":
      return "Approved once. This card is immutable and cannot be changed or re-approved."
    case "DENIED":
      return "Denied. No dispatch grant was issued for this operation."
    case "EXPIRED":
      return "This approval window has expired. A fresh proposal and review are required."
    case "STALE":
      return "The policy epoch or reviewer assignment changed. This card cannot be decided."
    case "DISPATCHING":
      return "Dispatch claimed. Waiting for independent target readback."
    case "CONFIRMED":
      return "Independent readback confirmed one exact closed change."
    case "CONFLICT":
      return "Independent readback proved a contradiction with the approval."
    case "NO_EFFECT":
      return "The target closed the window with no attributable change."
    case "UNKNOWN":
      return disposition === "acknowledged"
        ? "Unresolved outcome acknowledged by a reviewer. The original grant remains consumed."
        : "Evidence is incomplete or unavailable. Do not assume success or absence."
    default:
      return "Review the current server status before taking action."
  }
}

export function safeTimestamp(value: string): string {
  const t = Date.parse(value)
  if (!Number.isFinite(t)) return value
  return new Date(t).toISOString().replace("T", " ").replace(".000Z", " UTC")
}

export function shortHandle(handle: string): string {
  return handle.length > 13 ? handle.slice(0, 8) + "…" + handle.slice(-4) : handle
}
