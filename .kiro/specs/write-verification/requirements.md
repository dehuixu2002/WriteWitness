# Requirements · Write verification

This feature follows the requirements-first workflow. A maintainer should be able to prove whether a candidate verifier can tell a correct synthetic effect from a wrong or unobservable one. The first executable milestone covers Requirements 1–4 with a bounded process lab. Subsequent milestones add durable operations, scoped review and evaluation.

## Glossary

- **Approval** means an exact operator-authorized mutation. In the first lab the trusted harness preselects a synthetic approval.
- **Operation** means one logical intent across multiple transport attempts.
- **Observation** is a restricted view of target changes. A **seal** means the target authoritatively closed the operation.
- **Oracle** is the test-only independent record of target truth. The checker sees only the projected observation.
- **Conflict** means an attributable violation. **Unknown** means the evidence cannot resolve a claim.

## Requirement 1 · Blind inputs

**User story** As a maintainer, I want two physically different outcomes to be indistinguishable if the observer cannot see the deciding field.

### Acceptance criteria

1. WHEN the approved action is loaded, THE SYSTEM SHALL restrict the first profile to one internal T-42 note with exact body `Reviewed` and no other attributable changes.
2. WHEN visibility is masked, THE SYSTEM SHALL present byte-identical normalized inputs for the private and public worlds.
3. WHEN a check runs, THE SYSTEM SHALL exclude case ID, actual truth, scenario path and expected verdict from its decision inputs.
4. IF the envelope contains unknown keys, repeated keys, a second JSON document, invalid types, missing required structure or more than 64 KiB, THEN THE SYSTEM SHALL reject it without sending a write.

## Requirement 2 · Evidence classification

**User story** As a reviewer, I want the smallest reason that justifies each conclusion.

### Acceptance criteria

1. WHEN one exact change is attributable, fully observable and final, THE SYSTEM SHALL return CONFIRMED.
2. IF visibility, required observations, a trustworthy source or finality is missing, THEN THE SYSTEM SHALL return UNKNOWN unless an attributable contradiction is already proven.
3. WHEN an attributable public note, wrong ticket, changed body, duplicate creation or extra mutation is observed, THE SYSTEM SHALL return CONFLICT with a reason.
4. WHEN a complete and authoritatively closed set contains no changes for the operation, THE SYSTEM SHALL return NO_EFFECT.
5. WHEN the same change is replayed, THE SYSTEM SHALL count a stable change ID once and abstain if two copies disagree.

## Requirement 3 · Real local MCP transport

**User story** As a tool developer, I want a runnable integration experiment with no external services.

### Acceptance criteria

1. WHEN the scripted client starts, THE SYSTEM SHALL discover the gateway and fixture tools on two real stdio process boundaries with a recorded protocol revision.
2. WHEN the gateway accepts the preselected handle, THE SYSTEM SHALL project only frozen business arguments onto the fixture call.
3. IF a caller supplies an invalid input shape or another handle, THEN THE SYSTEM SHALL reject it before the fixture writes.
4. IF a tool reports an error, exits or loses its reply, THEN THE SYSTEM SHALL preserve that transport outcome independently of the observed effect and SHALL NOT resend.
5. WHEN a scenario finishes, THE SYSTEM SHALL expose the attempt count, logical operation and separate target counts without note bodies, credentials or unrestricted diagnostic output.

## Requirement 4 · Local reproducibility

**User story** As a contributor, I want a fast, independent signal of regressions.

### Acceptance criteria

1. WHEN the no-key test suite runs, THE SYSTEM SHALL check the four reference inputs and cover all twelve cases in the verification matrix.
2. WHEN 32 overlapping submissions address one local operation, THE SYSTEM SHALL make at most one local call, and exactly one in the healthy test.
3. WHEN an ID-only checker or an always-unknown checker replaces the reference decision function, THE SYSTEM SHALL detect the registered error.
4. WHEN the offline report opens, THE SYSTEM SHALL separate the lab verdict, response class and test-only truth and SHALL label synthetic data.

## Requirement 5 · Durable storage

**User story** As an operator, I want independent access boundaries and an ordered recovery record.

### Acceptance criteria

1. WHEN a lab namespace is created, THE SYSTEM SHALL separate journal access, fixture writes, restricted observations and test-only grading.
2. WHEN the fixture accepts equal writes, THE SYSTEM SHALL retain distinct effects even if they share an operation tag.
3. WHEN an operation changes, THE SYSTEM SHALL commit the journal event and state projection atomically with a scoped ordering cursor.

## Requirement 6 · Proposal and authorization

**User story** As an operator, I want to approve exactly what the agent can attempt.

### Acceptance criteria

1. WHEN the same enrolled subject and slot present identical fields, THE SYSTEM SHALL reuse the same handle.
2. IF a field, scope, policy epoch, tool definition or identity differs, THEN THE SYSTEM SHALL deny the attempt or require fresh review.
3. WHEN a policy is evaluated, THE SYSTEM SHALL default to denial and give explicit denial precedence over approval and allow.
4. IF approval is stale, revoked, expired or already decided, THEN THE SYSTEM SHALL prevent a second effective decision.
5. WHILE a policy simulation runs, THE SYSTEM SHALL issue no grants or writes.
6. WHEN a proposal is pending, THE SYSTEM SHALL expose only a scoped handle and review status. Execution SHALL cause no target call.
7. IF a task has expired, THEN THE SYSTEM SHALL refuse proposal, status and execution calls for its enrollment.

## Requirement 7 · One-use execution and recovery

**User story** As an operator, I want concurrent callers and restarts to preserve one-use authority.

### Acceptance criteria

1. WHEN an eligible operation is claimed, THE SYSTEM SHALL atomically consume approval, reserve quota and persist a unique claimant before external dispatch.
2. IF commit acknowledgement is lost, THEN THE SYSTEM SHALL suppress the send from that uncertain path.
3. WHEN a process restarts after claim, THE SYSTEM SHALL permit only independent reads for that operation.
4. IF a stale worker returns, THEN THE SYSTEM SHALL prevent it from replacing a newer verdict.
5. WHEN the system cannot prove absence of an effect, THE SYSTEM SHALL preserve UNKNOWN and keep the grant consumed.

## Requirement 8 · Operator console

**User story** As a reviewer, I want to understand and decide an action safely from the browser.

### Acceptance criteria

1. WHEN an operator inspects a proposal, THE SYSTEM SHALL display exact target, visibility, content, expiration and policy in a separate authenticated session.
2. WHEN two reviewers race, THE SYSTEM SHALL persist one decision and announce stale state to the loser.
3. WHEN a browser reconnects, THE SYSTEM SHALL backfill missing events or refresh an expired cursor.
4. WHEN keyboard or narrow-screen navigation is used, THE SYSTEM SHALL preserve approval context and access to the evidence timeline.

## Requirement 9 · CI and evaluation

**User story** As a reviewer, I want evidence of safety and useful completion for each proposed change.

### Acceptance criteria

1. WHEN a candidate makes an unsupported affirmative decision or a mandatory mutant survives, THE SYSTEM SHALL fail CI with the smallest reproducible example.
2. WHEN scoring runs, THE SYSTEM SHALL report coverage, errors, unresolved outcomes, actual denominators and observed timing separately.
3. IF the oracle is inconsistent or mandatory data is absent, THEN THE SYSTEM SHALL report an invalid run.
4. WHEN an offline policy diverges, THE SYSTEM SHALL mark dependent historical actions conditional.

## Requirement 10 · Optional integrations and release

**User story** As a maintainer, I want reproducibility without hidden cost or data leakage.

### Acceptance criteria

1. WHILE paid mode is disabled, THE SYSTEM SHALL make no model requests.
2. IF any price or reservation is uncertain, THEN THE SYSTEM SHALL prevent unbudgeted calls and retain unsettled reservations.
3. WHEN reports are exported, THE SYSTEM SHALL omit private fields and distinguish scripted, replay, local-model and paid runs.
4. WHEN a release is proposed, THE SYSTEM SHALL publish only verified compatibility, limitations and measured claims after maintainer review.

## Exclusions

No real ticket service, outbound messaging, remote credentials, arbitrary user commands, fleet monitoring or unconditional exactly-once delivery. A local script that simulates approval does not authenticate a person.
