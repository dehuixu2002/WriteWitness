# Source candidate checklist

For unreleased 0.1.0-rc.3 follow the [candidate procedure](candidate.md).

1. Verify the exact branch revision and its Actions run. Require the Go inventory, two fresh PostgreSQL volumes, 32 replays, real TypeScript integration, demo smoke and dual-context browser checks.
2. Rebuild the offline evaluation. Inspect group overlap, invalid trials, unresolved outcomes and untested integrations. Review [failure rehearsals](failures.md).
3. Run `python3 scripts/hygiene.py` and `python3 scripts/hygiene.py --history` before distribution review. Check the dependency inventory and the packaged MIT license.
4. Freeze source, lockfiles, schema, contracts, checksums and supported platforms. Extract into an empty directory. Run `sh scripts/clean-install.sh`, verify demo startup and scoped cleanup, and rehearse rollback on a separate project.
5. Record independent decisions for merge, tagging and publication. A local archive does not authorize a tag, release or visibility change.
