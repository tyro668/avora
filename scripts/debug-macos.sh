#!/bin/sh
# 调试入口：先构建 Go 内核共享库，再以调试模式启动 Rust (CPUI) 桌面端。
# UI 通过环境变量 AVORA_NATIVE_LIB 加载刚构建的内核（见 desktop/src/native_api.rs）。
# 额外参数原样传给 cargo run，例如: scripts/debug-macos.sh --release
set -eu
repo_dir=$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd)
"$repo_dir/scripts/build-kernel.sh" "$repo_dir/build/kernel/debug"
export AVORA_NATIVE_LIB="$repo_dir/build/kernel/debug/libavora.dylib"
version=${BUILD_NAME:-$(sed -n 's/^version *= *"\([^"]*\)".*/\1/p' "$repo_dir/desktop/Cargo.toml" | head -n 1)}
export AVORA_VERSION="$version"
cd "$repo_dir/desktop"
exec cargo run "$@"
