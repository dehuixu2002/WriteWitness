---
inclusion: always
---

# Technology

Use the official MCP Go SDK with stdio for the local lab. Keep domain decisions pure and independent of SDK types. Use PostgreSQL 17 for the subsequent persistent boundary, React and TypeScript for browser presentation, and Python only for optional offline analysis. Prefer a modular monolith.

Run `make test` and `make race` after Go edits. Run `make web-build` for the report viewer. Never print logs to stdout of an MCP server. Avoid unbounded reads, retries after an uncertain send, raw note bodies in reports, hidden credentials and live APIs in CI. Pin external dependencies and review lockfile changes. An in-memory result is not evidence of durability.
