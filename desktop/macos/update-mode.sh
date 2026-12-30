# Build-time distribution binding. There is no run-time mode switch: a
# notarized build can never fall back to the lower-trust ad-hoc path.
mac_update_mode() {
  mac_mode=disabled
  if [ -n "${AVORA_SPARKLE_PUBLIC_ED_KEY:-}" ]; then
    mac_mode=sparkle  # sparkle_prepare validates the Apple identity and key
  fi
  if [ -n "${AVORA_ADHOC_PUBLIC_ED_KEY:-}" ]; then
    if [ "$mac_mode" != disabled ] || [ -n "${MACOS_SIGN_IDENTITY:-}" ] ||
       [ "${NOTARIZE:-0}" != 0 ] || [ "${PACKAGE:-0}" != 1 ] ||
       [ "${AVORA_UPDATE_SEED:-no}" != yes ] || [ ! -s "$repo_dir/tools/updater/trust/root.json" ]; then
      echo 'Ad-hoc updates require a dedicated seed, public root and PACKAGE=1 without Apple or Sparkle signing.' >&2
      return 1
    fi
    python3 - <<'PY' || return 1
import base64, binascii, os, re, sys
try:
    value = os.environ['AVORA_ADHOC_PUBLIC_ED_KEY']
    key = base64.b64decode(value, validate=True)
    if len(key) != 32 or not any(key) or base64.b64encode(key).decode() != value:
        raise ValueError
except (ValueError, binascii.Error):
    sys.exit('Invalid ad-hoc Ed25519 public key')
number = os.environ.get('BUILD_NUMBER', '')
if not re.fullmatch('[1-9][0-9]{0,9}', number) or int(number) >= 2**32:
    sys.exit('Invalid ad-hoc build number')
PY
    mac_mode=adhoc
  fi
  if [ "$mac_mode" = disabled ] && [ "${AVORA_UPDATE_SEED:-no}" = yes ]; then
    echo 'No signing configuration for this desktop seed.' >&2
    return 1
  fi
}
