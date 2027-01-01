# Contributing

Use synthetic data in a disposable namespace. Start with a failing pair and identify the requirement, affected boundary and claim. Keep write permission out of model responses. Check in the smallest reproducible test with the fix.

1. Use [input-04](bench/visibility/inputs/input-04.json) as an observation template. Copy it to a scratch directory. Keep truth and labels separate, as in the [fixture guide](bench/visibility/README.md). Run `make build` and `bin/ww check < bench/visibility/inputs/input-04.json`.
2. Run `make validate db-config evaluate`, `go vet -tags dbintegration ./...` and `git diff --check`. A C toolchain is required for the race detector. For SQL or workflow changes run `make rehearse-failures`. For browser changes run `node scripts/demo-chromium-e2e.mjs --require-chromium` with Chromium on PATH or WW_CHROMIUM_BIN set.
3. Review the diff, push the feature branch and check Verify for its exact SHA. Explain changes to the oracle or fixture inventory separately. Leave merging and publication to the maintainer.

Verify a new source export with `sh scripts/clean-install.sh` from the extracted root. It expects no previous installs or database. The optional isolated guest also needs curl and the pinned inputs in [database setup](db/README.md). No production credentials are required.

## Repository maintenance

Use the GitHub noreply address from your email settings if you want to keep your personal address out of new commits. Keep editor workspaces local. The two screenshots in `docs/images/` come from the disposable Chromium demo. Review any replacement for credentials and identifiers before updating its exact file digest in `scripts/hygiene.py`. Run the source guard and candidate tests after replacing a capture.

For releases, follow the [tag checklist](docs/release-checklist.md#stable-releases).
