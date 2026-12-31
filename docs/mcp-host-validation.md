# MCP acceptance evidence

[Setup and cleanup](mcp-host-setup.md) · [Compatibility matrix](host-compatibility.md)

The tested client is Codex CLI 0.180.0-alpha.5.1 App Server on macOS arm64. It drives real MCP over stdio, a container-local Unix socket, the production lab proposal service, PostgreSQL and the existing target. A separate Python harness submits the operator HTTP decision. Tool calls never receive reviewer credentials. No model turn, native host approval UI or external account was exercised.

| Case | Required evidence |
|---|---|
| Discovery | Exactly propose_note, note_status and execute_note |
| Pending | Original operation still pending, 0 calls, 0 effects |
| Rejection | DENIED through repeat and fresh Codex process, 0 effects |
| Approval | CONFIRMED with one call and one target change through repeat and fresh Codex process |
| Expiry | APPROVED before waiting, EXPIRED on execution after 302 s |
| Boundaries | Wrong ticket, public visibility, changed note, unknown UUID and another run’s operation all refused |

Initial runs passed all scenarios. The unknown UUID is a nonexistent handle control. The follow-up also checks that status and execution refuse an existing operation from another seeded run under the same subject. The separate PostgreSQL proposal test checks access to an existing handle from another subject. The initial unclaimed counters were inferred from absence of a claim or window. The follow-up checks target rows by operation even without a target window and binds the status snapshot and repeated results to the requested handle. Call counts for unclaimed operations still follow the claim invariant. They are not a network capture. A failed grader query yields unknown rather than zero.

The 302-second expiry observation predates this additional check. Rejection and approval were repeated with it. Results are separate from model tool selection, SDK-only tests and the Gemini CLI handshake.
