#!/bin/sh
# 构建 Go 内核（cmd/avora_native）为 C 共享库，供桌面端 UI 通过 FFI 加载。
# 用法: [ARCH=arm64|x86_64] scripts/build-kernel.sh [输出目录]   默认输出到 build/kernel/
# -trimpath：产物里不带构建机的源码绝对路径（如 CI 的检出目录）
set -eu
repo_dir=$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd)
out_dir=${1:-"$repo_dir/build/kernel"}
mkdir -p "$out_dir"
out_dir=$(CDPATH='' cd -- "$out_dir" && pwd)
case "$(uname -s)" in
  Darwin) lib=libavora.dylib ;;
  Linux) lib=libavora.so ;;
  *) echo "unsupported host: $(uname -s)" >&2; exit 1 ;;
esac
cd "$repo_dir"
if [ "$(uname -s)" = Darwin ]; then
  arch=${ARCH:-$(uname -m)}
  case "$arch" in
    arm64) goarch=arm64; clang_arch=arm64 ;;
    x86_64|amd64|x64) goarch=amd64; clang_arch=x86_64 ;;
    *) echo "unsupported macOS arch: $arch" >&2; exit 1 ;;
  esac
  tmp_dir=$(mktemp -d)
  trap 'rm -rf "$tmp_dir"' EXIT
  export MACOSX_DEPLOYMENT_TARGET=12.0
  export CGO_CFLAGS="${CGO_CFLAGS:-} -mmacosx-version-min=$MACOSX_DEPLOYMENT_TARGET"
  export CGO_LDFLAGS="${CGO_LDFLAGS:-} -mmacosx-version-min=$MACOSX_DEPLOYMENT_TARGET"
  GOOS=darwin GOARCH="$goarch" CGO_ENABLED=1 CC="clang -arch $clang_arch" \
    go build -trimpath -buildmode=c-shared \
    -ldflags="-s -w -extldflags=-Wl,-headerpad_max_install_names -X main.kernelVersion=${BUILD_NAME:-} -X main.kernelBuild=${BUILD_NUMBER:-0} -X main.kernelCommit=${AVORA_COMMIT:-}" \
    -o "$tmp_dir/$lib" ./cmd/avora_native
  install_name_tool -id "@rpath/$lib" "$tmp_dir/$lib"
  codesign --force --sign - "$tmp_dir/$lib"
  lipo "$tmp_dir/$lib" -verify_arch "$clang_arch" || exit 1
  if [ "$(lipo -archs "$tmp_dir/$lib")" != "$clang_arch" ]; then
    echo "expected single-architecture $clang_arch dylib, got $(lipo -archs "$tmp_dir/$lib")" >&2
    exit 1
  fi
  otool -arch "$clang_arch" -D "$tmp_dir/$lib" | grep -Fx "@rpath/$lib" >/dev/null || exit 1
  otool -arch "$clang_arch" -l "$tmp_dir/$lib" | awk '
    $1 == "minos" { seen=1; if ($2 !~ /^12[.]0([.]0)?$/) exit 1 }
    END { if (!seen) exit 1 }' || { echo "unexpected macOS deployment target for $clang_arch" >&2; exit 1; }
  mv -f "$tmp_dir/$lib" "$out_dir/$lib"
  [ -f "$tmp_dir/libavora.h" ] && mv -f "$tmp_dir/libavora.h" "$out_dir/libavora.h"
else
  go build -trimpath -buildmode=c-shared -ldflags="-s -w" -o "$out_dir/$lib" ./cmd/avora_native
fi
printf 'Kernel built: %s\n' "$out_dir/$lib"
