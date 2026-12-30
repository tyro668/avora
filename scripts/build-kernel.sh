#!/bin/sh
# 构建 Go 内核（cmd/avora_native）为 C 共享库，供 Flutter UI 通过 FFI 加载。
# 用法: scripts/build-kernel.sh [输出目录]   默认输出到 build/kernel/
# -trimpath：产物里不带构建机的源码绝对路径（如 CI 的检出目录）
set -eu
repo_dir=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
out_dir=${1:-"$repo_dir/build/kernel"}
mkdir -p "$out_dir"
out_dir=$(CDPATH= cd -- "$out_dir" && pwd)
case "$(uname -s)" in
  Darwin) lib=libavora.dylib ;;
  Linux) lib=libavora.so ;;
  *) echo "unsupported host: $(uname -s)" >&2; exit 1 ;;
esac
cd "$repo_dir"
if [ "$(uname -s)" = Darwin ]; then
  tmp_dir=$(mktemp -d)
  trap 'rm -rf "$tmp_dir"' EXIT
  export MACOSX_DEPLOYMENT_TARGET=12.0
  export CGO_CFLAGS="${CGO_CFLAGS:-} -mmacosx-version-min=$MACOSX_DEPLOYMENT_TARGET"
  export CGO_LDFLAGS="${CGO_LDFLAGS:-} -mmacosx-version-min=$MACOSX_DEPLOYMENT_TARGET"
  slice() {
    GOOS=darwin GOARCH="$1" CGO_ENABLED=1 CC="clang -arch $2" \
      go build -trimpath -buildmode=c-shared -ldflags="-extldflags=-Wl,-headerpad_max_install_names -X main.kernelVersion=${BUILD_NAME:-} -X main.kernelBuild=${BUILD_NUMBER:-0} -X main.kernelCommit=${AVORA_COMMIT:-}" \
      -o "$tmp_dir/$1.dylib" ./cmd/avora_native
    install_name_tool -id "@rpath/$lib" "$tmp_dir/$1.dylib"
    codesign --force --sign - "$tmp_dir/$1.dylib"
  }
  slice arm64 arm64
  slice amd64 x86_64
  lipo -create -output "$out_dir/$lib" "$tmp_dir/arm64.dylib" "$tmp_dir/amd64.dylib"
  for arch in arm64 x86_64; do
    lipo "$out_dir/$lib" -verify_arch "$arch" || exit 1
    otool -arch "$arch" -D "$out_dir/$lib" | grep -Fx "@rpath/$lib" >/dev/null || exit 1
    otool -arch "$arch" -l "$out_dir/$lib" | awk '
      $1 == "minos" { seen=1; if ($2 !~ /^12[.]0([.]0)?$/) exit 1 }
      END { if (!seen) exit 1 }' || { echo "unexpected macOS deployment target for $arch" >&2; exit 1; }
  done
else
  go build -trimpath -buildmode=c-shared -o "$out_dir/$lib" ./cmd/avora_native
fi
printf 'Kernel built: %s\n' "$out_dir/$lib"
