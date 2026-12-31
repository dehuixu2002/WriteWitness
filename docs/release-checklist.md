# Private candidate checklist

1. Verify the exact branch revision and its Actions run. Require the Go inventory, two fresh PostgreSQL volumes, 32 replays, real TypeScript integration, demo smoke and dual-context browser checks.
2. Rebuild the offline evaluation. Inspect group overlap, invalid trials, unresolved outcomes and untested integrations. Review [failure rehearsals](failures.md).
3. Run `python3 scripts/hygiene.py` and `python3 scripts/hygiene.py --history` before distribution review. Check the dependency inventory and the owner's license decision separately.
4. Freeze source, lockfiles, schema, contracts, checksums and supported platforms. Extract into an empty directory. Run `sh scripts/clean-install.sh`, verify demo startup and scoped cleanup, and rehearse rollback on a separate project.
5. Record independent decisions for merge, private use and publication. A local archive does not authorize a tag, release or visibility change.
