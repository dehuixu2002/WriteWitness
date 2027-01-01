# Source candidate checklist

See the [candidate procedure](candidate.md) for the published pre-release [v0.1.0-rc.3](https://github.com/dehuixu2002/WriteWitness/releases/tag/v0.1.0-rc.3).

1. Verify the exact branch revision and its Actions run. Require the Go inventory, two fresh PostgreSQL volumes, 32 replays, real TypeScript integration, demo smoke and dual-context browser checks.
2. Rebuild the offline evaluation. Inspect group overlap, invalid trials, unresolved outcomes and untested integrations. Review [failure rehearsals](failures.md).
3. Run `python3 scripts/hygiene.py` and `python3 scripts/hygiene.py --history` before distribution review. Check the dependency inventory and the packaged MIT license.
4. Freeze source, lockfiles, schema, contracts, checksums and supported platforms. Extract into an empty directory. Run `sh scripts/clean-install.sh`, verify demo startup and scoped cleanup, and rehearse rollback on a separate project.
5. Record independent decisions for merge, tagging and publication. A local archive does not authorize a tag, release or visibility change. Use absolute, tag-specific links in release notes and check the rendered links on GitHub after publication.

## Stable releases

1. Prepare the intended stable version in a reviewed change. For example, set `VERSION` to `0.1.0` with one trailing newline, start the changelog with `## Release · 0.1.0` below its title and use `# Release 0.1.0` in the candidate guide. Preserve earlier release history. Update the README install example for the new tag.
2. Before tagging, run `python3 -B scripts/candidate.py --release-notes v0.1.0` with the intended version. Check the generated links, the candidate and the clean install. Merge the reviewed revision to main and verify its checks.
3. A maintainer publishes by pushing the matching stable Git tag. This triggers **Verify**. The `publish-stable` job depends on the three test jobs, confirms main ancestry and version identity, builds the tagged archive, verifies checksums and creates the GitHub release with tag-specific links. Branch pushes, pull requests and RC tags do not publish. Never move a published tag.
4. Check the public links, download and verify the assets against the tag, then exercise the tagged CLI installation outside the checkout. If the workflow stops, inspect its logs and existing release assets before retrying.
