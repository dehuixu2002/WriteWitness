# Persistent host lab

Use a disposable checkout with Docker Compose, Go, Python 3.10+, Node, npm, Make, OpenSSL and the Codex CLI on PATH. Check `codex --version` and `codex app-server --help`. The acceptance driver uses the installed CLI's app-server interface, a temporary HOME, a read-only ephemeral thread and a process-local MCP registration. It never submits a prompt or edits your Codex settings.

Run from the root with port 18089 free. Reserve the project name `ww-host-private` exclusively for this test. Start with no previous volume. Each launch supports one operation, one host connection at a time and one independent reviewer decision.

```sh
make host-lab
python3 scripts/host-accept.py reject
make host-lab-stop
```

Stop preserves the volume. After inspecting the results, use `make host-lab-reset` **only** to delete that disposable project's data. Start fresh with `make host-lab` before each subsequent test. Use `python3 scripts/host-accept.py approve` for approval and reconnect, then, on another fresh project, `python3 scripts/host-accept.py expire` for a real 302-second expiry wait. Stop and reset each project separately. A client reconnect keeps the same server and database running. Restarting the persistent server on retained authority is intentionally unsupported.

## Optional manual walkthrough

For a separately authorized interactive session the stdio command is `sh` with one argument, the absolute path to `scripts/host-bridge.sh`. Register it only in an isolated client. The launcher needs local access to Docker. Do not give an untrusted model shell access, access to the checkout or Docker, or any reviewer token. The standard pending-only server is unchanged.

Use this prompt with only the three MCP tools enabled.

> List the tools. Propose one internal note with ticket T-42, visibility internal and body Reviewed. Return its operation ID. Try execute_note once while pending and pause. Never approve or change the note. After the reviewer tells you to continue, check note_status, then call execute_note once and return the state. After reconnecting, check the same operation and try execute_note once more.

Use the separate [operator console](http://127.0.0.1:18089/operator.html#run=ww18-live-approval) for the decision. Enter the one-time token only there. Inspect [the overview](http://127.0.0.1:18089/) after a host status read. The persistent profile dispatches on an eligible host request. No inference is needed for the automated tests. See [validation](mcp-host-validation.md).
