# Third-party notices and release boundary

The [dependency inventory](docs/dependencies.csv) records the Go module graph and npm lockfile entries, including development and optional packages. Recreate it with `go mod download all` and `python3 scripts/inventory.py` in a configured Go environment. License labels are provisional metadata. Review the original notices before redistributing. In particular the MCP Go SDK includes a licensing transition notice and mixed contribution terms.

The source package does not vendor dependencies, container images, toolchains or model weights. PostgreSQL 17 is obtained separately. The optional WebAssembly guest downloads the artifacts pinned in [sources.sha256](db/isolated/sources.sha256), including a kernel and firmware. Review their individual upstream terms before bundling any of them. Retain applicable copyright notices and full license texts for any future binary or web bundle distribution.

No project license has been selected. The owner may consider MIT, Apache-2.0 or continued private distribution. Public release is on hold pending that choice and a final third-party review.
