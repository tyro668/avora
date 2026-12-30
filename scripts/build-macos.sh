#!/bin/sh
# 发布构建：内核（Go FFI 共享库 + CLI）与 UI（Rust / CPUI）分别构建，然后整合进 .app 并签名。
# 本地与 GitHub Actions（.github/workflows/desktop-release.yml）共用。
#
# 可选环境变量：
#   BUILD_NAME / BUILD_NUMBER   注入 AVORA_VERSION / AVORA_BUILD 与 Info.plist（默认取 desktop/Cargo.toml）
#   MACOS_SIGN_IDENTITY         Developer ID Application 身份；为空则 ad-hoc 签名
#   MACOS_KEYCHAIN              签名身份所在钥匙串（CI 临时钥匙串）
#   PACKAGE=1                   额外打包 dist/ 下的 .zip 与 .dmg
#   NOTARIZE=1 + APPLE_ID/APPLE_TEAM_ID/APPLE_APP_PASSWORD  公证并 staple（需 Developer ID 签名）
#   AVORA_ADHOC_PUBLIC_ED_KEY   独立归档公钥；需可信根、AVORA_UPDATE_SEED=yes、正构建号和 PACKAGE=1
set -eu
repo_dir=$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd)

. "$repo_dir/packaging/macos/update-mode.sh"
mac_update_mode

# 1. 内核：FFI 共享库与 CLI（server/pairing 等设备侧命令），arm64 + x86_64 通用二进制
version=${BUILD_NAME:-$(sed -n 's/^version *= *"\([^"]*\)".*/\1/p' "$repo_dir/desktop/Cargo.toml" | head -n 1)}
if [ -z "$version" ]; then
  printf 'Could not determine version from desktop/Cargo.toml\n' >&2
  exit 1
fi
build_number=${BUILD_NUMBER:-0}
AVORA_COMMIT=$(git -C "$repo_dir" rev-parse HEAD 2>/dev/null || echo local)
BUILD_NAME=$version
BUILD_NUMBER=$build_number
export AVORA_COMMIT BUILD_NAME BUILD_NUMBER
kernel_dir="$repo_dir/build/kernel/release"
"$repo_dir/scripts/build-kernel.sh" "$kernel_dir"
cd "$repo_dir"
tmp_work=$(mktemp -d)
trap 'rm -rf "$tmp_work"' EXIT
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags "-X main.cliVersion=$version -X main.cliCommit=$AVORA_COMMIT -X main.cliBuild=$build_number" -o "$tmp_work/cli-arm64" ./cmd/avora
CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 go build -trimpath -ldflags "-X main.cliVersion=$version -X main.cliCommit=$AVORA_COMMIT -X main.cliBuild=$build_number" -o "$tmp_work/cli-amd64" ./cmd/avora
lipo -create -output "$kernel_dir/avora" "$tmp_work/cli-arm64" "$tmp_work/cli-amd64"

# 2. UI：Rust (CPUI) 通用发布构建（arm64 + x86_64，最低部署目标 macOS 12.0）
cd "$repo_dir/desktop"
export MACOSX_DEPLOYMENT_TARGET=12.0
export AVORA_VERSION="$version"
export AVORA_BUILD="$build_number"
export AVORA_MAC_UPDATE_MODE="$mac_mode"
cargo build --release --locked --target aarch64-apple-darwin
cargo build --release --locked --target x86_64-apple-darwin

bin_arm64="$repo_dir/desktop/target/aarch64-apple-darwin/release/avora-desktop"
bin_x86_64="$repo_dir/desktop/target/x86_64-apple-darwin/release/avora-desktop"
if [ ! -f "$bin_arm64" ] || [ ! -f "$bin_x86_64" ]; then
  printf 'Cargo build did not produce both macOS architecture binaries\n' >&2
  exit 1
fi

# 3. 整合：组装 Avora.app（可执行文件、内置 CLI、更新助手、内核共享库、图标与 Info.plist）
app="$repo_dir/build/desktop/macos/Avora.app"
rm -rf "$app"
mkdir -p "$app/Contents/MacOS" "$app/Contents/Frameworks" "$app/Contents/Resources"
lipo -create -output "$app/Contents/MacOS/Avora" "$bin_arm64" "$bin_x86_64"
chmod 0755 "$app/Contents/MacOS/Avora"
cp "$kernel_dir/libavora.dylib" "$app/Contents/Frameworks/libavora.dylib"
cp "$kernel_dir/avora" "$app/Contents/MacOS/avora-cli"
chmod 0755 "$app/Contents/MacOS/avora-cli"
(
  cd "$repo_dir/tools/updater"
  for arch in arm64 amd64; do
    CGO_ENABLED=0 GOOS=darwin GOARCH=$arch go build -mod=readonly -trimpath \
      -ldflags "-s -w -X main.product=desktop -X main.version=$version -X main.build=$build_number -X main.commit=$AVORA_COMMIT -X main.official=${AVORA_UPDATE_SEED:-no} -X main.macMode=$mac_mode -X main.macPublicKey=${AVORA_ADHOC_PUBLIC_ED_KEY:-}" \
      -o "$tmp_work/helper-$arch" .
  done
)
lipo -create -output "$app/Contents/MacOS/avora-updater" "$tmp_work/helper-arm64" "$tmp_work/helper-amd64"
chmod 0755 "$app/Contents/MacOS/avora-updater"
cp "$repo_dir/packaging/macos/AppIcon.icns" "$app/Contents/Resources/AppIcon.icns"
cp "$repo_dir/packaging/macos/Info.plist.in" "$app/Contents/Info.plist"
plutil -replace CFBundleShortVersionString -string "$version" "$app/Contents/Info.plist"
plutil -replace CFBundleVersion -string "$build_number" "$app/Contents/Info.plist"
plutil -lint "$app/Contents/Info.plist" >/dev/null

# 4. 签名：有 Developer ID 时由内向外逐个签名并开启 Hardened Runtime；否则 ad-hoc
entitlements="$repo_dir/packaging/macos/Release.entitlements"
if [ -n "${MACOS_SIGN_IDENTITY:-}" ]; then
  set -- --force --timestamp --options runtime --sign "$MACOS_SIGN_IDENTITY"
  [ -n "${MACOS_KEYCHAIN:-}" ] && set -- "$@" --keychain "$MACOS_KEYCHAIN"
  find "$app/Contents/Frameworks" -depth \( -name '*.dylib' -o -name '*.framework' \) -print | while IFS= read -r item; do
    codesign "$@" "$item"
  done
  codesign "$@" "$app/Contents/MacOS/avora-cli"
  codesign "$@" "$app/Contents/MacOS/avora-updater"
  codesign "$@" --entitlements "$entitlements" "$app"
  codesign --verify --deep --strict --verbose=2 "$app"
else
  if [ "$mac_mode" = adhoc ]; then
    plist="$app/Contents/Info.plist"
    plutil -insert AvoraAdHocUpdates -bool YES "$plist"
    plutil -insert AvoraAdHocPublicKey -string "$AVORA_ADHOC_PUBLIC_ED_KEY" "$plist"
  fi
  find "$app/Contents/Frameworks" -depth \( -name '*.dylib' -o -name '*.framework' \) -print | while IFS= read -r item; do
    codesign --force --sign - "$item"
  done
  codesign --force --sign - "$app/Contents/MacOS/avora-cli"
  codesign --force --sign - "$app/Contents/MacOS/avora-updater"
  codesign --force --sign - "$app"
  codesign --verify --deep --strict --all-architectures "$app"
fi
printf 'Built %s\n' "$app"

# 5. 打包（可选）
[ "${PACKAGE:-0}" = 1 ] || exit 0
dist="$repo_dir/dist"
mkdir -p "$dist"
zip="$dist/Avora-$version-macos-universal.zip"
dmg="$dist/Avora-$version-macos-universal.dmg"
rm -f "$zip" "$dmg"

notarize() {
  xcrun notarytool submit "$1" --apple-id "$APPLE_ID" --team-id "$APPLE_TEAM_ID" \
    --password "$APPLE_APP_PASSWORD" --wait --timeout 30m
}
if [ "${NOTARIZE:-0}" = 1 ]; then
  [ -n "${MACOS_SIGN_IDENTITY:-}" ] || { echo 'NOTARIZE=1 requires MACOS_SIGN_IDENTITY' >&2; exit 1; }
  ditto -c -k --keepParent "$app" "$tmp_work/notarize.zip"
  notarize "$tmp_work/notarize.zip"
  xcrun stapler staple "$app"
fi
if [ "$mac_mode" = adhoc ]; then
  # The independent extractor only accepts the signed app tree, no AppleDouble.
  ditto -c -k --norsrc --keepParent "$app" "$zip"
  (
    cd "$repo_dir/tools/updater"
    AVORA_CHECK_ADHOC_ZIP="$zip" go test -mod=readonly -count=1 -run '^TestAdHocPackaging$' .
  )
else
  ditto -c -k --sequesterRsrc --keepParent "$app" "$zip"
fi

stage="$tmp_work/dmg"
mkdir -p "$stage"
cp -R "$app" "$stage/"
ln -s /Applications "$stage/Applications"
hdiutil create -volname Avora -srcfolder "$stage" -ov -format UDZO "$dmg"
if [ -n "${MACOS_SIGN_IDENTITY:-}" ]; then
  set -- --force --timestamp --sign "$MACOS_SIGN_IDENTITY"
  [ -n "${MACOS_KEYCHAIN:-}" ] && set -- "$@" --keychain "$MACOS_KEYCHAIN"
  codesign "$@" "$dmg"
  if [ "${NOTARIZE:-0}" = 1 ]; then notarize "$dmg"; xcrun stapler staple "$dmg"; fi
fi
printf 'Packaged %s\n%s\n' "$zip" "$dmg"
