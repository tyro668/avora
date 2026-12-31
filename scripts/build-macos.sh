#!/bin/sh
# 发布构建：内核（Go FFI 共享库）与 UI（Rust / CPUI）按架构分别构建，整合进 .app 并签名。
# 本地与 GitHub Actions（.github/workflows/desktop-release.yml）共用。
#
# 可选环境变量：
#   ARCH                        目标架构：arm64 | x86_64 | all（默认当前宿主机架构）
#   BUILD_NAME / BUILD_NUMBER   注入 AVORA_VERSION / AVORA_BUILD 与 Info.plist（默认取 desktop/Cargo.toml）
#   MACOS_SIGN_IDENTITY         Developer ID Application 身份；为空则 ad-hoc 签名
#   MACOS_KEYCHAIN              签名身份所在钥匙串（CI 临时钥匙串）
#   PACKAGE=1                   额外打包 dist/ 下的 .zip 与 .dmg（ULMO LZMA 压缩）
#   NOTARIZE=1 + APPLE_ID/APPLE_TEAM_ID/APPLE_APP_PASSWORD  公证并 staple（需 Developer ID 签名）
#   AVORA_ADHOC_PUBLIC_ED_KEY   独立归档公钥；需可信根、AVORA_UPDATE_SEED=yes、正构建号和 PACKAGE=1
set -eu
repo_dir=$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd)

. "$repo_dir/packaging/macos/update-mode.sh"
mac_update_mode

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

requested_arch=${ARCH:-$(uname -m)}
case "$requested_arch" in
  all) arches="arm64 x86_64" ;;
  arm64) arches="arm64" ;;
  x86_64|amd64|x64) arches="x86_64" ;;
  *) printf 'Unsupported macOS ARCH: %s (expected arm64, x86_64, or all)\n' "$requested_arch" >&2; exit 1 ;;
esac

tmp_work=$(mktemp -d)
trap 'rm -rf "$tmp_work"' EXIT

notarize() {
  xcrun notarytool submit "$1" --apple-id "$APPLE_ID" --team-id "$APPLE_TEAM_ID" \
    --password "$APPLE_APP_PASSWORD" --wait --timeout 30m
}

build_one() {
  arch="$1"
  case "$arch" in
    arm64)
      platform=macos-arm64
      goarch=arm64
      rust_target=aarch64-apple-darwin
      ;;
    x86_64)
      platform=macos-x64
      goarch=amd64
      rust_target=x86_64-apple-darwin
      ;;
    *)
      printf 'Invalid arch: %s\n' "$arch" >&2
      return 1
      ;;
  esac

  # 1. 内核：单架构 Go FFI 共享库（-s -w，最低部署目标 macOS 12.0）
  kernel_dir="$repo_dir/build/kernel/release-$arch"
  ARCH="$arch" "$repo_dir/scripts/build-kernel.sh" "$kernel_dir"

  # 2. UI：单架构 Rust (CPUI) 发布构建
  cd "$repo_dir/desktop"
  export MACOSX_DEPLOYMENT_TARGET=12.0
  export AVORA_VERSION="$version"
  export AVORA_BUILD="$build_number"
  export AVORA_MAC_UPDATE_MODE="$mac_mode"
  cargo build --release --locked --target "$rust_target"

  built_bin="$repo_dir/desktop/target/$rust_target/release/avora-desktop"
  if [ ! -f "$built_bin" ]; then
    printf 'Cargo build did not produce %s\n' "$built_bin" >&2
    return 1
  fi

  # 3. 整合：组装 Avora.app（可执行文件、更新助手、内核共享库、图标与 Info.plist）
  app="$repo_dir/build/desktop/$platform/Avora.app"
  rm -rf "$app"
  mkdir -p "$app/Contents/MacOS" "$app/Contents/Frameworks" "$app/Contents/Resources"
  cp "$built_bin" "$app/Contents/MacOS/Avora"
  chmod 0755 "$app/Contents/MacOS/Avora"
  cp "$kernel_dir/libavora.dylib" "$app/Contents/Frameworks/libavora.dylib"
  (
    cd "$repo_dir/tools/updater"
    CGO_ENABLED=0 GOOS=darwin GOARCH="$goarch" go build -mod=readonly -trimpath \
      -ldflags "-s -w -X main.product=desktop -X main.version=$version -X main.build=$build_number -X main.commit=$AVORA_COMMIT -X main.official=${AVORA_UPDATE_SEED:-no} -X main.macMode=$mac_mode -X main.macPublicKey=${AVORA_ADHOC_PUBLIC_ED_KEY:-}" \
      -o "$app/Contents/MacOS/avora-updater" .
  )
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
    codesign --force --sign - "$app/Contents/MacOS/avora-updater"
    codesign --force --sign - "$app"
    codesign --verify --deep --strict --all-architectures "$app"
  fi
  printf 'Built %s\n' "$app"

  # 5. 打包（可选）
  [ "${PACKAGE:-0}" = 1 ] || return 0
  dist="$repo_dir/dist"
  mkdir -p "$dist"
  zip="$dist/Avora-$version-$platform.zip"
  dmg="$dist/Avora-$version-$platform.dmg"
  rm -f "$zip" "$dmg"

  if [ "${NOTARIZE:-0}" = 1 ]; then
    [ -n "${MACOS_SIGN_IDENTITY:-}" ] || { echo 'NOTARIZE=1 requires MACOS_SIGN_IDENTITY' >&2; return 1; }
    ditto -c -k --keepParent "$app" "$tmp_work/notarize-$arch.zip"
    notarize "$tmp_work/notarize-$arch.zip"
    xcrun stapler staple "$app"
  fi
  if [ "$mac_mode" = adhoc ]; then
    # The independent extractor only accepts the signed app tree, no AppleDouble.
    ditto -c -k --norsrc --keepParent "$app" "$zip"
    (
      cd "$repo_dir/tools/updater"
      AVORA_CHECK_ADHOC_ZIP="$zip" AVORA_CHECK_ADHOC_ARCH="$goarch" go test -mod=readonly -count=1 -run '^TestAdHocPackaging$' .
    )
  else
    ditto -c -k --sequesterRsrc --keepParent "$app" "$zip"
  fi

  stage="$tmp_work/dmg-$arch"
  rm -rf "$stage"
  mkdir -p "$stage"
  cp -R "$app" "$stage/"
  ln -s /Applications "$stage/Applications"
  hdiutil create -volname Avora -srcfolder "$stage" -ov -format ULMO "$dmg"
  if [ -n "${MACOS_SIGN_IDENTITY:-}" ]; then
    set -- --force --timestamp --sign "$MACOS_SIGN_IDENTITY"
    [ -n "${MACOS_KEYCHAIN:-}" ] && set -- "$@" --keychain "$MACOS_KEYCHAIN"
    codesign "$@" "$dmg"
    if [ "${NOTARIZE:-0}" = 1 ]; then notarize "$dmg"; xcrun stapler staple "$dmg"; fi
  fi
  printf 'Packaged %s\n%s\n' "$zip" "$dmg"
}

for arch in $arches; do
  build_one "$arch"
done
