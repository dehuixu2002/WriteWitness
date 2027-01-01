# Security boundary

Run this synthetic lab on a trusted single-user host. Keep HTTP on loopback. The PostgreSQL port stays inside Compose. Treat local files, Docker access, launcher settings, binaries, the database owner and the observer's finality guarantees as trusted. Do not connect a production tenant.

| Threat | Control | Residual risk |
|---|---|---|
| Agent changes approved content or tenant | Scoped enrollment, strict JSON, exact target, explicit denial, versioned independent review | A malicious launcher is outside the boundary |
| Duplicate execution or lost reply | Atomic claim and quota, no resend on ambiguity, read-only recovery | A missing effect may remain unresolved |
| Forged success or hidden changes | Independent projection and closure checks | A dishonest observer can invalidate the premise |
| Stale browser authority | Reviewer-specific login, session expiry, CSRF, bounded stream and reset | Local token theft or compromised browser is out of scope |
| Old database restore | Refuse unfinished retained work and isolate restored snapshots | No global monotonic authority across rollback of all stores |
| Report leakage | Synthetic fixtures, minimized exports and sentinel tests | Never attach raw logs, private snapshots or credentials |

See [failure handling](docs/failures.md).

## Report a vulnerability

Use [GitHub private vulnerability reporting](https://github.com/dehuixu2002/WriteWitness/security/advisories/new) to contact the maintainers. Sign in to GitHub and keep security reports out of public issues and pull requests. Include only the revision, affected boundary and a sanitized fixture. Do not publish sensitive reproductions.
