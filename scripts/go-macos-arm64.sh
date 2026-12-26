#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
if [ "$(uname -sm)" != "Darwin arm64" ]; then
  echo "Install Go 1.25+ for your platform." >&2
  exit 1
fi
target=".local/toolchain"
if [ -x "$target/go/bin/go" ]; then
  exec "$target/go/bin/go" version
fi
if [ -e "$target/go" ]; then
  echo "Incomplete local Go installation. Inspect .local/toolchain/go before continuing." >&2
  exit 1
fi
mkdir -p "$target"
temp=$(mktemp -d "$target/bootstrap.XXXXXXXX")
trap 'rm -rf "$temp"' EXIT
curl --fail --silent --show-error --location --proto '=https' --proto-redir '=https' \
  https://go.dev/dl/go1.27.5.darwin-arm64.tar.gz -o "$temp/toolchain.tgz"
printf '%s  %s\n' fc3e42ad253316ca380b8c79650e5949a2070035240bcba14020400eef19d2b0 "$temp/toolchain.tgz" | shasum -a 256 -c -
tar -xzf "$temp/toolchain.tgz" -C "$temp"
mv "$temp/go" "$target/go"
"$target/go/bin/go" version
