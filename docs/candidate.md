# Private candidate 0.1.0-rc.1

Scope is the synthetic local verifier, reviewer, read-only recovery and regression harness. See [changes](../CHANGELOG.md), [demo materials](demo.md), [review](release-review.md), [compatibility](host-compatibility.md) and [runbook](failures.md). No production connector, real model score or public license is included.

From a clean Git checkout run `make candidate`. The producer uses the committed tree and requires fresh matching evaluation, full file trials and reduced benchmark evidence. It writes an archive under `artifacts/candidate` with a detached checksum. CANDIDATE.json binds the source revision, runtime versions, protocol, schema files and dependency locks. SHA256SUMS is the complete member inventory except itself. Verify the detached digest against a trusted local copy before extracting. Checksums do not authenticate the author.

```sh
cd artifacts/candidate
# Choose the archive for the revision under review.
archive="WriteWitness-0.1.0-rc.1-$(git rev-parse --short=12 HEAD).tar.gz"
shasum -a 256 -c "$archive.sha256"
python3 ../../scripts/candidate.py "$archive"
dest=$(mktemp -d)
tar -xzf "$archive" -C "$dest"
cd "$dest"
shasum -a 256 -c SHA256SUMS
sh scripts/clean-install.sh
node scripts/demo-chromium-e2e.mjs --require-chromium
```

The archive ships source and sanitized reports. The original measurements in `evidence/` retain the source SHA. Rebuilding outside Git reports an unknown revision. First setup needs dependency network access. Use Go 1.27.5, Node 24 or 25 with npm, Python 3.10+, Make, C compiler, OpenSSL, Docker Compose v2 and PostgreSQL 17. Linux amd64 is exercised by CI, macOS arm64 locally. No native Windows support is claimed.

## Rollback and decision

Stop the current project and preserve evidence. Verify the previous trusted archive or export the prior reviewed commit into a clean directory. Run it with a new, isolated project and port, never with the newer data volume. Check the synthetic healthy and refusal controls, inspect a replay, stop and remove only the rollback test project. Retire old handles and credentials before any future use.

Hold merge and private distribution until the exact SHA passes all required jobs, clean extraction, rehearsal and evidence review. Keep the final run-specific decision next to the detached checksum. Public release remains on hold pending an owner-selected license, third-party review and explicit publication authority. Unavailable interactive model tests, the six-hour grid and peer review are excluded from this scope.
