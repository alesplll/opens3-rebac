#!/usr/bin/env bash
# Linux x86_64 toolchain used by Proto CI. Run in the repository root.
set -euo pipefail
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
curl --fail --location --retry 3 -o "$tmp/protoc.zip" \
  https://github.com/protocolbuffers/protobuf/releases/download/v36.1/protoc-36.1-linux-x86_64.zip
curl --fail --location --retry 3 -o "$tmp/buf" \
  https://github.com/bufbuild/buf/releases/download/v1.57.2/buf-Linux-x86_64
(
  cd "$tmp"
  sha256sum --check <<'HASHES'
c4bc672d9d49214dc8cafdceadf4df92182d6ca8e3ec65a56b2d7de5602669b4  protoc.zip
644e6fa4a62afc2b0d425d3ac9538d2f512947c0f2e82fc95c41a5eab6729414  buf
HASHES
)
mkdir -p bin
unzip -qo "$tmp/protoc.zip" 'bin/protoc' 'include/*' -d bin/protobuf
ln -sfn protobuf/bin/protoc bin/protoc
install -m 755 "$tmp/buf" bin/buf
make install-deps
