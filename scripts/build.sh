#!/usr/bin/env bash
#
# build.sh — 一键构建 majortom 可执行文件。
#
# 与 Makefile 的区别：Makefile 面向 CI 门禁（build/vet/test/lint），
# 本脚本面向“产出一个能跑的二进制”，并支持交叉编译与版本信息注入。
#
# 用法：
#   ./scripts/build.sh                     # 构建当前平台 → bin/majortom（含前端）
#   ./scripts/build.sh -o dist/majortom    # 指定输出路径
#   ./scripts/build.sh --all               # 交叉编译全部目标平台到 dist/
#   ./scripts/build.sh --os linux --arch arm64
#   ./scripts/build.sh --no-frontend       # 跳过前端，直接用已提交的 frontend/dist
#   ./scripts/build.sh --race              # 带竞态检测器（仅本机）
#   ./scripts/build.sh --check             # 构建前跑 vet + 分层 + 文件大小检查
#   ./scripts/build.sh --clean             # 清理 dist/ 与 bin/
#   ./scripts/build.sh --help
#
set -euo pipefail

# ── 常量与默认值 ────────────────────────────────────────────────────────────
REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$REPO_ROOT"

GO="${GO:-go}"
NPM="${NPM:-npm}"
PKG="./cmd/server"
BIN_NAME="majortom"

OUTPUT=""            # 空 = 用默认值
TARGET_OS=""         # 空 = 当前平台
TARGET_ARCH=""
BUILD_ALL=0
BUILD_FRONTEND=1
BUILD_RACE=0
RUN_CHECKS=0
DO_CLEAN=0
VERBOSE=0

# 交叉编译矩阵：OS/ARCH → 输出后缀
TARGETS=(
  "linux/amd64"
  "linux/arm64"
  "darwin/amd64"
  "darwin/arm64"
  "windows/amd64"
)

# ── 输出辅助 ────────────────────────────────────────────────────────────────
if [ -t 1 ]; then
  C_RESET=$'\033[0m'; C_BLUE=$'\033[34m'; C_GREEN=$'\033[32m'
  C_YELLOW=$'\033[33m'; C_RED=$'\033[31m'; C_DIM=$'\033[2m'
else
  C_RESET=""; C_BLUE=""; C_GREEN=""; C_YELLOW=""; C_RED=""; C_DIM=""
fi

info()  { printf '%s==>%s %s\n' "$C_BLUE" "$C_RESET" "$*"; }
ok()    { printf '%s  ✓%s %s\n' "$C_GREEN" "$C_RESET" "$*"; }
warn()  { printf '%s  !%s %s\n' "$C_YELLOW" "$C_RESET" "$*" >&2; }
die()   { printf '%serror:%s %s\n' "$C_RED" "$C_RESET" "$*" >&2; exit 1; }
run()   { if [ "$VERBOSE" = 1 ]; then printf '%s$ %s%s\n' "$C_DIM" "$*" "$C_RESET" >&2; fi; "$@"; }

usage() {
  # 只打印文件开头的注释块（到第一个非注释行为止），不依赖行号。
  awk 'NR == 1 { next } /^#/ { sub(/^# ?/, ""); print; next } { exit }' "${BASH_SOURCE[0]}"
  exit 0
}

# ── 参数解析 ────────────────────────────────────────────────────────────────
while [ $# -gt 0 ]; do
  case "$1" in
    -o|--output)     [ $# -ge 2 ] || die "--output 需要一个路径"; OUTPUT="$2"; shift 2 ;;
    --os)            [ $# -ge 2 ] || die "--os 需要一个值"; TARGET_OS="$2"; shift 2 ;;
    --arch)          [ $# -ge 2 ] || die "--arch 需要一个值"; TARGET_ARCH="$2"; shift 2 ;;
    --all)           BUILD_ALL=1; shift ;;
    --frontend)      BUILD_FRONTEND=1; shift ;;
    --no-frontend)   BUILD_FRONTEND=0; shift ;;
    --race)          BUILD_RACE=1; shift ;;
    --check)         RUN_CHECKS=1; shift ;;
    --clean)         DO_CLEAN=1; shift ;;
    -v|--verbose)    VERBOSE=1; shift ;;
    -h|--help)       usage ;;
    *)               die "未知参数：$1（用 --help 查看用法）" ;;
  esac
done

# ── 清理 ────────────────────────────────────────────────────────────────────
if [ "$DO_CLEAN" = 1 ]; then
  info "清理构建产物"
  rm -rf "$REPO_ROOT/dist"
  rm -f "$REPO_ROOT/bin/$BIN_NAME" "$REPO_ROOT/bin/$BIN_NAME-race"
  ok "已清理 dist/ 与 bin/"
  [ $# -eq 0 ] || exit 0
fi

# ── 环境检查 ────────────────────────────────────────────────────────────────
command -v "$GO" >/dev/null 2>&1 || die "找不到 go，请先安装 Go 工具链（go.mod 要求 1.27.3+）"

GO_VERSION="$("$GO" version | awk '{print $3}' | sed 's/^go//')"
info "Go $GO_VERSION · 目标包 $PKG"

# ── 版本信息注入 ────────────────────────────────────────────────────────────
# 优先用 git describe，退化到短 commit，再退化到 dev。
GIT_SHA="$(git rev-parse --short HEAD 2>/dev/null || echo unknown)"
GIT_TAG="$(git describe --tags --always --dirty 2>/dev/null || echo "$GIT_SHA")"
BUILD_TIME="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
VERSION="${VERSION:-$GIT_TAG}"

# 注意：cmd/server/run 目前没有 version 变量，-X 注入会被 Go 静默忽略。
# 一旦在 run 包中加上 `var version = "dev"`，这里就会自动生效。
LDFLAGS="-s -w -X github.com/xichan96/majortom/cmd/server/run.version=${VERSION}"
LDFLAGS="${LDFLAGS} -X github.com/xichan96/majortom/cmd/server/run.commit=${GIT_SHA}"
LDFLAGS="${LDFLAGS} -X github.com/xichan96/majortom/cmd/server/run.buildTime=${BUILD_TIME}"

# ── 重建内嵌前端（默认开启，--no-frontend 可跳过） ──────────────────────────
if [ "$BUILD_FRONTEND" = 1 ]; then
  command -v "$NPM" >/dev/null 2>&1 || die "找不到 npm，无法重建前端"
  info "重建内嵌 web 控制台（frontend/dist 是提交进仓库的）"
  ( cd frontend && run "$NPM" ci && run "$NPM" run build )
  ok "前端已重建"
fi

# ── 可选：构建前检查 ────────────────────────────────────────────────────────
if [ "$RUN_CHECKS" = 1 ]; then
  info "构建前检查：vet / 分层 / 文件大小"
  run "$GO" vet ./...
  [ -x ./scripts/check-layers.sh ] && run ./scripts/check-layers.sh
  [ -x ./scripts/check-file-sizes.sh ] && run ./scripts/check-file-sizes.sh
  ok "检查通过"
fi

# ── 构建函数 ────────────────────────────────────────────────────────────────
# build_one <os> <arch> <输出路径>
build_one() {
  local os="$1" arch="$2" out="$3"
  local ext=""
  [ "$os" = "windows" ] && ext=".exe"

  mkdir -p "$(dirname "$out")"
  info "编译 $os/$arch → ${out#"$REPO_ROOT"/}"

  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" \
    run "$GO" build -trimpath -ldflags "$LDFLAGS" -o "${out}${ext}" "$PKG"

  local size
  size="$(du -h "${out}${ext}" | awk '{print $1}')"
  ok "${out#"$REPO_ROOT"/}${ext} ($size)"
}

# ── 执行构建 ────────────────────────────────────────────────────────────────
if [ "$BUILD_ALL" = 1 ]; then
  info "交叉编译全部目标平台到 dist/"
  for t in "${TARGETS[@]}"; do
    os="${t%%/*}"; arch="${t##*/}"
    build_one "$os" "$arch" "$REPO_ROOT/dist/${BIN_NAME}-${os}-${arch}"
  done
  ok "全部平台构建完成"
  exit 0
fi

# 单平台构建：默认当前平台
if [ -z "$TARGET_OS" ]; then
  TARGET_OS="$("$GO" env GOOS)"
fi
if [ -z "$TARGET_ARCH" ]; then
  TARGET_ARCH="$("$GO" env GOARCH)"
fi

HOST_OS="$("$GO" env GOOS)"
HOST_ARCH="$("$GO" env GOARCH)"

# -race 需要 CGO，且只能本机架构
if [ "$BUILD_RACE" = 1 ]; then
  if [ "$TARGET_OS" != "$HOST_OS" ] || [ "$TARGET_ARCH" != "$HOST_ARCH" ]; then
    die "--race 只能构建本机平台（当前 $HOST_OS/$HOST_ARCH）"
  fi
  OUT="${OUTPUT:-$REPO_ROOT/bin/$BIN_NAME-race}"
  info "编译（竞态检测器）$TARGET_OS/$TARGET_ARCH → ${OUT#"$REPO_ROOT"/}"
  mkdir -p "$(dirname "$OUT")"
  CGO_ENABLED=1 run "$GO" build -race -trimpath -ldflags "$LDFLAGS" -o "$OUT" "$PKG"
  ok "${OUT#"$REPO_ROOT"/} ($(du -h "$OUT" | awk '{print $1}'))"
  exit 0
fi

OUT="${OUTPUT:-$REPO_ROOT/bin/$BIN_NAME}"
build_one "$TARGET_OS" "$TARGET_ARCH" "$OUT"

printf '\n'
ok "构建完成：${OUT#"$REPO_ROOT"/}"
printf '%s    %s%s\n' "$C_DIM" "$("${OUT}" --version 2>/dev/null || echo '（--version 未实现）')" "$C_RESET"
printf '%s    版本 %s · commit %s · %s%s\n' "$C_DIM" "$VERSION" "$GIT_SHA" "$BUILD_TIME" "$C_RESET"
