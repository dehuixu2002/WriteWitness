# MCP Host compatibility (WW-21)

This record separates three distinct evidence layers so automated SDK tests are never mistaken for a live interactive MCP host run.

## Environment probed

- OS / Arch: macOS (`darwin/arm64`)
- Installed host: **Gemini CLI `0.18.4`** (no `claude`, `codex`, `cursor`, `ollama`, `lms`, or `mlx_lm` found on `PATH`).
- Isolation: ephemeral temp `HOME` and temp project `.gemini/settings.json`; global user configuration was untouched; zero model calls or paid credentials were used.
- Adapter under test: `ww host-stdio` (`WW_HOST_LAB=1`, exposes only `propose_note`, `note_status`, `execute_note` — pending-only, zero DB credentials, zero approval capability, zero fault switches). Existing `ww-pending` (`internal/lab/proposals.go`) remains unchanged.

## 1. Real MCP Host (`gemini 0.18.4`, isolated temp config)

| Step | Status | Evidence / notes |
|---|---|---|
| Stdio launch & MCP connection (`gemini mcp list`) | `PASS` | Returned `✓ writewitness: .../bin/ww host-stdio (stdio) - Connected` with zero model calls |
| Tool listing via interactive prompt | `UNTESTED` | Requires authenticated model call (not authorized in no-key run) |
| Native host approval UX (`--approval-mode`) vs WriteWitness independent approval | `UNTESTED` | Distinct layers: Gemini CLI tool-call confirmation is separate from WriteWitness human approval (`journal.decide`) |
| Operation A: propose → pending execute (0 calls) → reject → execute (0 calls) | `UNTESTED` | Not executed inside live Gemini CLI prompt loop |
| Operation B: propose → approve → execute once → reconnect → read status → repeat (0 extra calls) | `UNTESTED` | `host-stdio` is pending-only and stores in memory; persistent PG execution belongs to `ww demo-serve` / `make walkthrough` |

## 2. Automated SDK contract (`make host-contract`)

| Step | Status | Evidence |
|---|---|---|
| Protocol revision `2026-07-28` & exact tool list (`propose_note`, `note_status`, `execute_note`) | `PASS` | `TestSDKHostContractOperationsAAndBWithReconnect`, `TestRealStdioHostAdapterDiscoveryAndProtocolCheck` |
| Operation A (pending 0 calls, reject 0 calls) | `PASS` | In-memory SDK contract test (`internal/hostcontract`) |
| Operation B (approve, 1 call/1 effect, reconnect status, repeat 0 extra calls) | `PASS` | In-memory SDK contract test (`internal/hostcontract`) |
| `bin/ww host-stdio` real stdio handshake + pending gate | `PASS` | `0.21s` subprocess transport over `mcp.StdioTransport` |

## 3. Transcript replay

No external paid-host transcript was collected or replayed in WW-21.

## Reproducible isolated launch / stop (Gemini CLI)

```sh
TMP_H="$(mktemp -d)"
mkdir -p "$TMP_H/proj/.gemini"
cat > "$TMP_H/proj/.gemini/settings.json" <<JSON
{"mcpServers":{"writewitness":{"command":"$(pwd)/bin/ww","args":["host-stdio"],"env":{"WW_HOST_LAB":"1"}}}}
JSON
(cd "$TMP_H/proj" && HOME="$TMP_H" gemini mcp list)
rm -rf "$TMP_H"   # Stop / remove isolated config cleanly
```

Note: `ww host-stdio` exits immediately when the host closes stdin. Remove `"$TMP_H"` to discard the temporary configuration.

## PostgreSQL-backed SDK lifecycle

`make db-smoke` launches `host-db-lab` with disposable credentials. The driver discovers three tools, tests pending execution, independently rejects A and approves B, then recreates the SDK session and service to read and retry B by the original handle. The SDK ingress uses paired transports in one process. A separate MCP stdio fixture, restricted observer and PostgreSQL grader establish A=0 calls/0 effects and B=1 call/1 effect, including retry. The driver exposes no reviewer tool. This exercises neither the Gemini UI nor an LLM. An isolated Gemini CLI 0.18.4 handshake was repeated successfully. Interactive discovery, approval UX, execution and reconnect still require a separately authorized host session.
