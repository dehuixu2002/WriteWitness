import type { JournalExport, TimelineEvent } from "./model"

export interface TimelineSample {
  id: string
  label: string
  summary: string
  sourceKind: "exported_fixture" | "ui_simulation" | "gap_control"
  cliReplayable: boolean
  reportedReply: "accepted" | "connection_lost" | "tool_error" | "interrupted"
  journal: JournalExport
  pendingEvents?: TimelineEvent[]
}

const OP_MASKED = "61b507f7-4caf-434d-b7c1-5522c798e18e"
const OP_PUBLIC = "fca7c0c3-9e9a-47b0-9c1f-4237959fb832"
const OP_DROPPED = "53624203-953e-4aaf-9bbb-67620b173c73"
const OP_BEFORE = "45628317-25a7-495b-afa1-1c7b1b7349d6"
const OP_UNAVAIL = "b42e18f0-5a6c-4918-8c2d-9f432c10e771"
const OP_PARTIAL = "d19c4b0e-3f2a-4b11-94c8-2e765a3109f4"

export const TIMELINE_SAMPLES: TimelineSample[] = [
  {
    id: "masked-internal",
    label: "Hidden visibility (UNKNOWN · exported)",
    summary: "Tool returned accepted; observer saw 1 closed change without visibility.",
    sourceKind: "exported_fixture",
    cliReplayable: true,
    reportedReply: "accepted",
    journal: {
      schema: "ww.journal.v1",
      stream: "9f71af46-8037-4c67-80eb-e906cd44cc89",
      head: 6,
      asOfUs: 1798439737224590,
      checksum: "ed161f07cd7db9898007c0639a1caf816bdd7b70d709c7f71e7d551040f4763d",
      events: [
        { seq: 1, operation: OP_MASKED, stage: 1, kind: "proposal.created", occurredUs: 1798439737216061, deadlineUs: 1798440037000000, window: "", changes: -1, reason: "" },
        { seq: 2, operation: OP_MASKED, stage: 2, kind: "policy.review_required", occurredUs: 1798439737216151, deadlineUs: 0, window: "", changes: -1, reason: "" },
        { seq: 3, operation: OP_MASKED, stage: 3, kind: "review.approved", occurredUs: 1798439737216775, deadlineUs: 1798439976284961, window: "", changes: -1, reason: "" },
        { seq: 4, operation: OP_MASKED, stage: 4, kind: "dispatch.claimed", occurredUs: 1798439737217539, deadlineUs: 0, window: "", changes: -1, reason: "" },
        { seq: 5, operation: OP_MASKED, stage: 5, kind: "readback.observed", occurredUs: 1798439737223988, deadlineUs: 0, window: "closed", changes: 1, reason: "" },
        { seq: 6, operation: OP_MASKED, stage: 6, kind: "verdict.UNKNOWN", occurredUs: 1798439737224091, deadlineUs: 0, window: "", changes: -1, reason: "missing_visibility" },
      ],
    },
    pendingEvents: [
      { seq: 7, operation: OP_MASKED, stage: 7, kind: "review.required", occurredUs: 1798439737324091, deadlineUs: 0, window: "", changes: -1, reason: "" },
      { seq: 8, operation: OP_MASKED, stage: 8, kind: "review.acknowledged", occurredUs: 1798439737524091, deadlineUs: 0, window: "", changes: -1, reason: "" },
    ],
  },
  {
    id: "public",
    label: "Public note (CONFLICT · exported)",
    summary: "Tool returned accepted; closed readback caught wrong visibility.",
    sourceKind: "exported_fixture",
    cliReplayable: true,
    reportedReply: "accepted",
    journal: {
      schema: "ww.journal.v1",
      stream: "e6cf6307-1bf3-43a4-b79d-631ba832510f",
      head: 6,
      asOfUs: 1798439737147800,
      checksum: "765323618caeade060e474a482426456247e4c838c4a2cdac6d1bb2a59d5e71e",
      events: [
        { seq: 1, operation: OP_PUBLIC, stage: 1, kind: "proposal.created", occurredUs: 1798439737137782, deadlineUs: 1798440037000000, window: "", changes: -1, reason: "" },
        { seq: 2, operation: OP_PUBLIC, stage: 2, kind: "policy.review_required", occurredUs: 1798439737137930, deadlineUs: 0, window: "", changes: -1, reason: "" },
        { seq: 3, operation: OP_PUBLIC, stage: 3, kind: "review.approved", occurredUs: 1798439737139002, deadlineUs: 1798439976284961, window: "", changes: -1, reason: "" },
        { seq: 4, operation: OP_PUBLIC, stage: 4, kind: "dispatch.claimed", occurredUs: 1798439737139971, deadlineUs: 0, window: "", changes: -1, reason: "" },
        { seq: 5, operation: OP_PUBLIC, stage: 5, kind: "readback.observed", occurredUs: 1798439737147198, deadlineUs: 0, window: "closed", changes: 1, reason: "" },
        { seq: 6, operation: OP_PUBLIC, stage: 6, kind: "verdict.CONFLICT", occurredUs: 1798439737147292, deadlineUs: 0, window: "", changes: -1, reason: "wrong_visibility" },
      ],
    },
  },
  {
    id: "dropped",
    label: "Lost reply (CONFIRMED · exported)",
    summary: "Real redacted export from walkthrough: target reply dropped, closed exact readback confirmed.",
    sourceKind: "exported_fixture",
    cliReplayable: true,
    reportedReply: "connection_lost",
    journal: {
      schema: "ww.journal.v1",
      stream: "92390bf4-f6c9-4ed8-8371-8cf97a2f2ace",
      head: 6,
      asOfUs: 1798439737184856,
      checksum: "d18ab452ce540da3f1d82a8462b927907153b267ff92eec1976f33b9e91388f0",
      events: [
        { seq: 1, operation: OP_DROPPED, stage: 1, kind: "proposal.created", occurredUs: 1798439737176256, deadlineUs: 1798440037000000, window: "", changes: -1, reason: "" },
        { seq: 2, operation: OP_DROPPED, stage: 2, kind: "policy.review_required", occurredUs: 1798439737176330, deadlineUs: 0, window: "", changes: -1, reason: "" },
        { seq: 3, operation: OP_DROPPED, stage: 3, kind: "review.approved", occurredUs: 1798439737176823, deadlineUs: 1798439976284961, window: "", changes: -1, reason: "" },
        { seq: 4, operation: OP_DROPPED, stage: 4, kind: "dispatch.claimed", occurredUs: 1798439737177561, deadlineUs: 0, window: "", changes: -1, reason: "" },
        { seq: 5, operation: OP_DROPPED, stage: 5, kind: "readback.observed", occurredUs: 1798439737184246, deadlineUs: 0, window: "closed", changes: 1, reason: "" },
        { seq: 6, operation: OP_DROPPED, stage: 6, kind: "verdict.CONFIRMED", occurredUs: 1798439737184352, deadlineUs: 0, window: "", changes: -1, reason: "exact_change" },
      ],
    },
  },
  {
    id: "before",
    label: "Unavailable read (UNKNOWN · exported)",
    summary: "Real redacted export: journal structure is valid and replayable, but observation evidence is unavailable.",
    sourceKind: "exported_fixture",
    cliReplayable: true,
    reportedReply: "interrupted",
    journal: {
      schema: "ww.journal.v1",
      stream: "d71a256f-b7ac-4863-9d9f-36777d1414f5",
      head: 6,
      asOfUs: 1798439737151395,
      checksum: "68b0f072ae6b23f97cac74799b06a1b5e44658f8367e28300ada18cc5c441b73",
      events: [
        { seq: 1, operation: OP_BEFORE, stage: 1, kind: "proposal.created", occurredUs: 1798439737148405, deadlineUs: 1798440037000000, window: "", changes: -1, reason: "" },
        { seq: 2, operation: OP_BEFORE, stage: 2, kind: "policy.review_required", occurredUs: 1798439737148483, deadlineUs: 0, window: "", changes: -1, reason: "" },
        { seq: 3, operation: OP_BEFORE, stage: 3, kind: "review.approved", occurredUs: 1798439737149401, deadlineUs: 1798439976284961, window: "", changes: -1, reason: "" },
        { seq: 4, operation: OP_BEFORE, stage: 4, kind: "dispatch.claimed", occurredUs: 1798439737150314, deadlineUs: 0, window: "", changes: -1, reason: "" },
        { seq: 5, operation: OP_BEFORE, stage: 5, kind: "readback.observed", occurredUs: 1798439737150801, deadlineUs: 0, window: "unavailable", changes: -1, reason: "" },
        { seq: 6, operation: OP_BEFORE, stage: 6, kind: "verdict.UNKNOWN", occurredUs: 1798439737150879, deadlineUs: 0, window: "", changes: -1, reason: "observation_unavailable" },
      ],
    },
  },
  {
    id: "recovery-escalated",
    label: "Escalated recovery (UI simulation · not CLI export)",
    summary: "Illustrative WW-11 escalation/acknowledgement UI sequence; no real export checksum.",
    sourceKind: "ui_simulation",
    cliReplayable: false,
    reportedReply: "interrupted",
    journal: {
      schema: "ww.journal.v1",
      stream: "4c92d8f3-0d1b-4c77-a291-0e61d3f4a882",
      head: 8,
      asOfUs: 1798439741005000,
      checksum: "",
      events: [
        { seq: 1, operation: OP_UNAVAIL, stage: 1, kind: "proposal.created", occurredUs: 1798439740001000, deadlineUs: 1798440040000000, window: "", changes: -1, reason: "" },
        { seq: 2, operation: OP_UNAVAIL, stage: 2, kind: "policy.review_required", occurredUs: 1798439740001100, deadlineUs: 0, window: "", changes: -1, reason: "" },
        { seq: 3, operation: OP_UNAVAIL, stage: 3, kind: "review.approved", occurredUs: 1798439740002000, deadlineUs: 1798439980000000, window: "", changes: -1, reason: "" },
        { seq: 4, operation: OP_UNAVAIL, stage: 4, kind: "dispatch.claimed", occurredUs: 1798439740003000, deadlineUs: 0, window: "", changes: -1, reason: "" },
        { seq: 5, operation: OP_UNAVAIL, stage: 5, kind: "readback.observed", occurredUs: 1798439740500000, deadlineUs: 0, window: "unavailable", changes: -1, reason: "" },
        { seq: 6, operation: OP_UNAVAIL, stage: 6, kind: "verdict.UNKNOWN", occurredUs: 1798439740500200, deadlineUs: 0, window: "", changes: -1, reason: "observation_unavailable" },
        { seq: 7, operation: OP_UNAVAIL, stage: 7, kind: "review.required", occurredUs: 1798439740500300, deadlineUs: 0, window: "", changes: -1, reason: "" },
        { seq: 8, operation: OP_UNAVAIL, stage: 8, kind: "review.acknowledged", occurredUs: 1798439741004000, deadlineUs: 0, window: "", changes: -1, reason: "" },
      ],
    },
  },
  {
    id: "partial-gap",
    label: "Partial export (GAP control · not replayable)",
    summary: "Synthetic control intentionally missing seq 6 (verdict) to demonstrate structural gap warnings.",
    sourceKind: "gap_control",
    cliReplayable: false,
    reportedReply: "accepted",
    journal: {
      schema: "ww.journal.v1",
      stream: "7b6e10a4-99f2-4d30-9f88-5c12b407e611",
      head: 6,
      asOfUs: 1798439742009000,
      checksum: "",
      events: [
        { seq: 1, operation: OP_PARTIAL, stage: 1, kind: "proposal.created", occurredUs: 1798439742001000, deadlineUs: 1798440042000000, window: "", changes: -1, reason: "" },
        { seq: 2, operation: OP_PARTIAL, stage: 2, kind: "policy.review_required", occurredUs: 1798439742001100, deadlineUs: 0, window: "", changes: -1, reason: "" },
        { seq: 3, operation: OP_PARTIAL, stage: 3, kind: "review.approved", occurredUs: 1798439742002000, deadlineUs: 1798439982000000, window: "", changes: -1, reason: "" },
        { seq: 4, operation: OP_PARTIAL, stage: 4, kind: "dispatch.claimed", occurredUs: 1798439742003000, deadlineUs: 0, window: "", changes: -1, reason: "" },
        { seq: 5, operation: OP_PARTIAL, stage: 5, kind: "readback.observed", occurredUs: 1798439742008000, deadlineUs: 0, window: "open", changes: 0, reason: "" },
      ],
    },
  },
]
