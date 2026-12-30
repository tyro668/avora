#!/bin/sh
# 发布构建：内核（Go FFI 共享库 + CLI）与 UI（Flutter）分别构建，然后整合进 .app 并签名。
# 本地与 GitHub Actions（.github/workflows/desktop-release.yml）共用。
#
# 可选环境变量：
#   BUILD_NAME / BUILD_NUMBER   传给 flutter --build-name/--build-number（默认取 pubspec）
#   MACOS_SIGN_IDENTITY         Developer ID Application 身份；为空则 ad-hoc 签名
#   MACOS_KEYCHAIN              签名身份所在钥匙串（CI 临时钥匙串）
#   PACKAGE=1                   额外打包 dist/ 下的 .zip 与 .dmg
#   NOTARIZE=1 + APPLE_ID/APPLE_TEAM_ID/APPLE_APP_PASSWORD  公证并 staple（需 Developer ID 签名）
#   AVORA_SPARKLE_PUBLIC_ED_KEY  可选 Sparkle Ed25519 公钥；仅限 Developer ID + 打包 + 公证
#   AVORA_ADHOC_PUBLIC_ED_KEY   独立归档公钥；需可信根、AVORA_UPDATE_SEED=yes、正构建号和 PACKAGE=1
#   USE_LIPO_SHIM=1             启用 scripts/shims/lipo（Xcode 27 兼容；默认开启）
set -eu
repo_dir=$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd)

. "$repo_dir/desktop/macos/update-mode.sh"
mac_update_mode

# 1. 内核：FFI 共享库与 CLI（server/pairing 等设备侧命令），arm64 + x86_64 通用二进制
version=${BUILD_NAME:-$(sed -n 's/^version: *\([^+]*\).*/\1/p' "$repo_dir/desktop/pubspec.yaml")}
AVORA_COMMIT=$(git -C "$repo_dir" rev-parse HEAD 2>/dev/null || echo local)
BUILD_NAME=$version
export AVORA_COMMIT BUILD_NAME
kernel_dir="$repo_dir/build/kernel/release"
"$repo_dir/scripts/build-kernel.sh" "$kernel_dir"
cd "$repo_dir"
tmp_cli=$(mktemp -d)
trap 'rm -rf "$tmp_cli"' EXIT
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags "-X main.cliVersion=$version -X main.cliCommit=$AVORA_COMMIT -X main.cliBuild=${BUILD_NUMBER:-0}" -o "$tmp_cli/arm64" ./cmd/avora
CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 go build -trimpath -ldflags "-X main.cliVersion=$version -X main.cliCommit=$AVORA_COMMIT -X main.cliBuild=${BUILD_NUMBER:-0}" -o "$tmp_cli/amd64" ./cmd/avora
lipo -create -output "$kernel_dir/avora" "$tmp_cli/arm64" "$tmp_cli/amd64"

# 2. UI：Flutter 发布构建（shims 目录修复 Xcode 27 lipo 与 Flutter 工具的兼容问题）
app="$repo_dir/desktop/build/macos/Build/Products/Release/Avora.app"
rm -rf "$app"
cd "$repo_dir/desktop"
set -- --no-version-check build macos --release "--dart-define=AVORA_MAC_UPDATE_MODE=$mac_mode" "--dart-define=AVORA_VERSION=$version" "--dart-define=AVORA_BUILD=${BUILD_NUMBER:-0}" "--dart-define=AVORA_COMMIT=$AVORA_COMMIT"
[ -n "${BUILD_NAME:-}" ] && set -- "$@" --build-name "$BUILD_NAME"
[ -n "${BUILD_NUMBER:-}" ] && set -- "$@" --build-number "$BUILD_NUMBER"
. "$repo_dir/desktop/macos/sparkle.sh"
sparkle_prepare
if [ "${USE_LIPO_SHIM:-1}" = 1 ]; then
  PATH="$repo_dir/scripts/shims:$PATH" flutter "$@"
else
  flutter "$@"
fi
if [ ! -f "$app/Contents/MacOS/Avora" ]; then
  printf 'Flutter build did not produce Avora.app\n' >&2
  exit 1
fi

# 3. 整合：共享库放到 Contents/Frameworks（native_api.dart 的加载路径），CLI 放到 Contents/MacOS
mkdir -p "$app/Contents/Frameworks"
sparkle_embed
cp "$kernel_dir/libavora.dylib" "$app/Contents/Frameworks/"
cp "$kernel_dir/avora" "$app/Contents/MacOS/avora-cli"
(
  cd "$repo_dir/tools/updater"
  for arch in arm64 amd64; do
    CGO_ENABLED=0 GOOS=darwin GOARCH=$arch go build -mod=readonly -trimpath \
      -ldflags "-s -w -X main.product=desktop -X main.version=$version -X main.build=${BUILD_NUMBER:-0} -X main.commit=$AVORA_COMMIT -X main.official=${AVORA_UPDATE_SEED:-no} -X main.macMode=$mac_mode -X main.macPublicKey=${AVORA_ADHOC_PUBLIC_ED_KEY:-}" \
      -o "$tmp_cli/helper-$arch" .
  done
)
lipo -create -output "$app/Contents/MacOS/avora-updater" "$tmp_cli/helper-arm64" "$tmp_cli/helper-amd64"

# 4. 签名：有 Developer ID 时由内向外逐个签名并开启 Hardened Runtime；否则 ad-hoc
entitlements="$repo_dir/desktop/macos/Runner/Release.entitlements"
if [ -n "${MACOS_SIGN_IDENTITY:-}" ]; then
  set -- --force --timestamp --options runtime --sign "$MACOS_SIGN_IDENTITY"
  [ -n "${MACOS_KEYCHAIN:-}" ] && set -- "$@" --keychain "$MACOS_KEYCHAIN"
  sparkle_sign_helpers "$@"
  find "$app/Contents/Frameworks" -depth \( -name '*.dylib' -o -name '*.framework' \) -print | while IFS= read -r item; do
    codesign "$@" "$item"
  done
  codesign "$@" "$app/Contents/MacOS/avora-cli"
  codesign "$@" "$app/Contents/MacOS/avora-updater"
  codesign "$@" --entitlements "$entitlements" "$app"
  codesign --verify --deep --strict --verbose=2 "$app"
  sparkle_verify_identity
elif [ "$mac_mode" = adhoc ]; then
  plist="$app/Contents/Info.plist"
  plutil -insert AvoraAdHocUpdates -bool YES "$plist"
  plutil -insert AvoraAdHocPublicKey -string "$AVORA_ADHOC_PUBLIC_ED_KEY" "$plist"
  find "$app/Contents/Frameworks" -depth \( -name '*.dylib' -o -name '*.framework' \) -print | while IFS= read -r item; do
    codesign --force --sign - "$item"
  done
  codesign --force --sign - "$app/Contents/MacOS/avora-cli"
  codesign --force --sign - "$app/Contents/MacOS/avora-updater"
  codesign --force --sign - "$app"
  codesign --verify --deep --strict --all-architectures "$app"
else
  codesign --force --deep --sign - "$app"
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
  ditto -c -k --keepParent "$app" "$tmp_cli/notarize.zip"
  notarize "$tmp_cli/notarize.zip"
  xcrun stapler staple "$app"
  if [ -n "${AVORA_SPARKLE_PUBLIC_ED_KEY:-}" ]; then xcrun stapler validate "$app"; fi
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

stage="$tmp_cli/dmg"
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
