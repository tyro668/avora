#!/usr/bin/env bash
# Isolated real Linux binaries, no network or user data. Requires Go >= 1.27.
set -eu
cd "$(dirname "$0")/.."
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
build() {
  mkdir -p "$2"
  go build -ldflags "-X main.cliVersion=$1 -X main.standalone=yes" -o "$2/avora" ./cmd/avora
  (cd tools/updater && go build -ldflags "-X main.version=$1 -X main.product=cli" -o "$2/avora-updater" .)
}
export CGO_ENABLED=0
build 2.9.0 "$work/seed"
name=avora-cli-2.10.0-$(go env GOOS)-$(go env GOARCH)
build 2.10.0 "$work/$name"
cp docs/headless.md "$work/$name/"
tar -C "$work" -czf "$work/test.tar.gz" "$name"
(cd tools/updater && go test -c -o "$work/worker")
export HOME="$work/home" XDG_CONFIG_HOME="$work/home/.config"
mkdir -p "$HOME"
"$work/seed/avora" update install-user
entry="$HOME/.local/bin/avora"
"$entry" update status --json
if "$entry" update check --json; then exit 1; else test "$?" = 12; fi
old="$HOME/.local/share/avora/versions/2.9.0"
mv "$old/avora-updater" "$old/previous"
cp "$work/worker" "$old/avora-updater"
AVORA_TEST_NEW_ARCHIVE="$work/test.tar.gz" "$old/avora-updater" -test.v -test.run '^TestManagedTransition$'
mv "$old/previous" "$old/avora-updater"
"$entry" update status --json | tee "$work/status"
grep -q '"disk":"2.10.0"' "$work/status"
grep -q '"last":"updated"' "$work/status"
test ! -d "$XDG_CONFIG_HOME/avora"
