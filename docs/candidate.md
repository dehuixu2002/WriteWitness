# Pre-release 0.1.0-rc.3

GitHub published [v0.1.0-rc.3](https://github.com/dehuixu2002/WriteWitness/releases/tag/v0.1.0-rc.3) on 2027-01-01 from [17d4b92](https://github.com/dehuixu2002/WriteWitness/commit/17d4b92a2d99b86ef158a5e79b55833dca0c0845). To verify the published package, use a clean checkout of that tag. Download the matching archive and checksum into `artifacts/candidate/` and run the verification commands below. The packaged documentation and metadata reflect the pre-publication freeze.

Scope is the synthetic local verifier, reviewer, read-only recovery and regression harness. See [changes](../CHANGELOG.md), [demo materials](demo.md), [review](release-review.md), [compatibility](host-compatibility.md) and [runbook](failures.md). The public source uses the [MIT license](../LICENSE). Live [model trials](agent-study.md) are separate from the deterministic scorecard. There is no production connector.

## Local builds

To build a separate local candidate, preserve existing reports and archives outside the output paths, then run `make candidate` from a clean checkout. The producer uses the committed tree and requires fresh matching evaluation, full file trials and reduced benchmark evidence. It writes an archive under `artifacts/candidate` with a detached checksum. CANDIDATE.json binds the source revision, runtime versions, protocol, schema files and dependency locks. SHA256SUMS is the complete member inventory except itself. Verify the detached digest against a trusted local copy before extracting. Checksums do not authenticate the author.

## Verify and install

```sh
set -eu
archive="WriteWitness-$(cat VERSION)-$(git rev-parse HEAD | cut -c1-12).tar.gz"
cd artifacts/candidate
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

The verifier compares the archive against the current checkout’s committed HEAD, including executable modes. Use a trusted checkout at that exact revision. The [version](../VERSION) is independent of the MCP and journal protocol identifiers. Keep the earlier private RC1 archive and the annotated v0.1.0-rc.2 tag unchanged. Verify RC1 separately using its original verifier and detached checksum.

Require exact-revision CI, clean installation and review of the [checklist](release-checklist.md). A merge that creates a new commit requires fresh verification and packaging. Interactive model UI tests, the six-hour grid and peer review remain outside this gate.
