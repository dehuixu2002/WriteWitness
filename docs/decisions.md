# Engineering decisions

## 1. Commit ownership before sending

A retry after an ambiguous reply could duplicate a business effect. Bind and spend the authorization inside PostgreSQL first. If the acknowledgement is uncertain, tolerate unresolved work and use observation only. A quota lock serializes different slots in one task.

## 2. Keep observation separate from grading

A successful RPC cannot establish finality. The observer reads a restricted window. Only the experiment grader sees independent truth. Deliberately masked worlds remain paired. Missing evidence can lower coverage even for a correct write.

## 3. Preserve recoverability without resurrecting authority

A restored journal can be internally consistent and outdated. Quarantine unfinished retained demo work, preserve the volume, reconcile the target and require a new namespace. This sacrifices automatic continuation after a routine pending stop.

## 4. Keep a single offline regression split

Public fixtures informed implementation. Variant identity alone cannot support independent generalization. Pin the oracle, audit input overlap and defer external claims until a separately generated blind corpus exists.
