# scripts/build-macos.sh 引用。未配置签名更新时不下载、不链接，也不要求本地安装 Sparkle。
# Sparkle 2.11.0 官方 Package.swift 的 binaryTarget；升级时同时复核签名策略及嵌套程序。
sparkle_prepare() {
  [ -n "${AVORA_SPARKLE_PUBLIC_ED_KEY:-}" ] || return 0
  if [ -z "${MACOS_SIGN_IDENTITY:-}" ] || [ "${PACKAGE:-0}" != 1 ] || [ "${NOTARIZE:-0}" != 1 ]; then
    echo 'Sparkle requires Developer ID, PACKAGE=1 and NOTARIZE=1' >&2
    return 1
  fi
  python3 - <<'PY'
import base64, binascii, os, re, sys
try:
    value = os.environ['AVORA_SPARKLE_PUBLIC_ED_KEY']
    key = base64.b64decode(value, validate=True)
    if len(key) != 32 or not any(key) or base64.b64encode(key).decode() != value:
        raise ValueError
except (ValueError, binascii.Error):
    sys.exit('Invalid Sparkle Ed25519 public key')
if not re.fullmatch(r'[A-Z0-9]{10}', os.environ.get('APPLE_TEAM_ID', '')):
    sys.exit('Invalid Apple Team ID')
PY
  if [ -n "${XCODE_XCCONFIG_FILE:-}" ]; then
    echo 'Conflicting XCODE_XCCONFIG_FILE for Sparkle build' >&2
    return 1
  fi
  archive="$tmp_cli/Sparkle.zip"
  curl -qfsSL --proto '=https' --proto-redir '=https' --max-time 180 \
    https://github.com/sparkle-project/Sparkle/releases/download/2.11.0/Sparkle-for-Swift-Package-Manager.zip \
    -o "$archive"
  echo "f5328479d1cc4474e22ee872b4bba05f1db736490aedf9edfa50cf07f98a6c15  $archive" | shasum -a 256 -c -
  ditto -x -k "$archive" "$tmp_cli/sparkle"
  # 仅本次 xcodebuild。Swift 通过 framework module 自动链接，不改 Podfile/lock 或检出目录。
  export XCODE_XCCONFIG_FILE="$tmp_cli/Sparkle.xcconfig"
  cat > "$XCODE_XCCONFIG_FILE" <<EOF
FRAMEWORK_SEARCH_PATHS = \$(inherited) "$tmp_cli/sparkle/Sparkle.xcframework/macos-arm64_x86_64"
SWIFT_ACTIVE_COMPILATION_CONDITIONS = \$(inherited) AVORA_SPARKLE
EOF
}

sparkle_embed() {
  [ -n "${AVORA_SPARKLE_PUBLIC_ED_KEY:-}" ] || return 0
  for arch in arm64 x86_64; do
    if ! otool -arch "$arch" -L "$app/Contents/MacOS/Avora" | grep -Fq '@rpath/Sparkle.framework/Versions/B/Sparkle '; then
      echo "Missing Sparkle linkage for $arch" >&2
      return 1
    fi
  done
  framework="$app/Contents/Frameworks/Sparkle.framework"
  ditto "$tmp_cli/sparkle/Sparkle.xcframework/macos-arm64_x86_64/Sparkle.framework" "$framework"
  for dir in Headers PrivateHeaders Modules; do
    rm -rf "$framework/$dir" "$framework/Versions/B/$dir"
  done
  cp "$tmp_cli/sparkle/LICENSE" "$app/Contents/Resources/Sparkle-LICENSE.txt"
  plist="$app/Contents/Info.plist"
  plutil -insert AvoraSparkleTeamID -string "$APPLE_TEAM_ID" "$plist"
  plutil -insert SUPublicEDKey -string "$AVORA_SPARKLE_PUBLIC_ED_KEY" "$plist"
  for key in SURequireSignedFeed SURequireFeedBundleIdentifier SUVerifyUpdateBeforeExtraction; do
    plutil -insert "$key" -bool YES "$plist"
  done
  # 不能因时间流逝改为接受未签名 feed，亦不接受仅凭 Developer ID 的归档换钥。
  plutil -insert SUSignedFeedFailureExpirationInterval -integer 0 "$plist"
  for key in SUAllowsKeyRotationBeforeExtraction SUAllowsPackageUpdates SUEnableAutomaticChecks \
             SUAutomaticallyUpdate SUAllowsAutomaticUpdates SUEnableSystemProfiling SUSendProfileInfo; do
    plutil -insert "$key" -bool NO "$plist"
  done
}

sparkle_sign_helpers() {
  [ -n "${AVORA_SPARKLE_PUBLIC_ED_KEY:-}" ] || return 0
  # 官方手动签名顺序；随后由外层循环签 framework，再签宿主。不能用 --deep 代签。
  helpers="$app/Contents/Frameworks/Sparkle.framework/Versions/B"
  # Xcode 27 仅支持一次校验一个架构。
  for binary in Sparkle Autoupdate Updater.app/Contents/MacOS/Updater \
                XPCServices/Installer.xpc/Contents/MacOS/Installer \
                XPCServices/Downloader.xpc/Contents/MacOS/Downloader; do
    lipo "$helpers/$binary" -verify_arch arm64
    lipo "$helpers/$binary" -verify_arch x86_64
  done
  codesign "$@" "$helpers/XPCServices/Installer.xpc"
  codesign "$@" --preserve-metadata=entitlements "$helpers/XPCServices/Downloader.xpc"
  codesign "$@" "$helpers/Autoupdate"
  codesign "$@" "$helpers/Updater.app"
}

sparkle_verify_identity() {
  [ -n "${AVORA_SPARKLE_PUBLIC_ED_KEY:-}" ] || return 0
  requirement='anchor apple generic and certificate 1[field.1.2.840.113635.100.6.2.6] exists and certificate leaf[field.1.2.840.113635.100.6.1.13] exists'
  codesign --verify --strict --all-architectures \
    -R="$requirement and identifier \"dev.avora.desktop\" and certificate leaf[subject.OU] = \"$APPLE_TEAM_ID\"" "$app"
}
