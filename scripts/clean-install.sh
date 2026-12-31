#!/bin/sh
# Run this only in an extracted source archive.
set -eu
for name in .git .local bin artifacts web/node_modules db/node_modules; do
  test ! -e "$name" || { echo "Expected fresh source, found $name" >&2; exit 2; }
done
for tool in go node npm make python3 docker openssl; do command -v "$tool" >/dev/null; done
unset WW_LOCAL_MODEL WW_LOCAL_DIGEST OPENAI_API_KEY GEMINI_API_KEY
go version
node --version
make db-config validate verify-report evaluate
go vet -tags dbintegration ./...
make policy-replay-test host-contract bench-fault budget-test bench-perf pilot-local
python3 scripts/privacy.py
make db-smoke
node scripts/demo-lab-smoke.mjs
