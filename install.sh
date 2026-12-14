#!/bin/sh
# cr 一鍵安裝（macOS / Linux；Windows 請用 install.ps1）
#   從 repo 內執行（sh install.sh）：以當前原始碼編譯後安裝（需要 Go）
#   透過 curl | sh 執行：下載 GitHub Release 中對應平台的執行檔後安裝
# 環境變數 CR_DOWNLOAD_URL：指定執行檔網址，並強制走下載模式
set -eu

RELEASE_URL='https://github.com/ayii0111/cc-session-manager/releases/latest/download'
SHARE_DIR="$HOME/.local/share/cr"
DIST_DEST="$SHARE_DIR/cr"
LEGACY_DEST="$SHARE_DIR/cr.js" # Node 版的安裝檔
BIN_DIR="$HOME/.local/bin"
BIN_PATH="$BIN_DIR/cr"
BLOCK_START='# >>> cr shell integration >>>'
BLOCK_END='# <<< cr shell integration <<<'

fail() {
  echo "✗ $1" >&2
  exit 1
}

check_bin_path() {
  if [ -e "$BIN_PATH" ] || [ -L "$BIN_PATH" ]; then
    case "$(readlink "$BIN_PATH" 2>/dev/null || true)" in
      "$DIST_DEST" | "$LEGACY_DEST") ;;
      *) fail "$BIN_PATH 已存在且不屬於本工具，為避免覆蓋已中止" ;;
    esac
  fi
}

# Prints the repo root when running from a local checkout; prints nothing otherwise.
find_repo_dir() {
  [ -z "${CR_DOWNLOAD_URL:-}" ] || return 0
  [ -f "$0" ] || return 0
  repo_dir=$(cd "$(dirname "$0")" && pwd)
  if [ -f "$repo_dir/go.mod" ] && [ -f "$repo_dir/main.go" ]; then
    echo "$repo_dir"
  fi
}

build_from_source() {
  command -v go >/dev/null 2>&1 || fail '從原始碼安裝需要 Go（https://go.dev/dl/）'
  version=$(git -C "$1" describe --tags --match 'v*' --always --dirty 2>/dev/null || echo dev)
  (cd "$1" && go build -trimpath -ldflags "-s -w -X main.version=$version" -o "$2" .) \
    || fail '編譯失敗'
}

release_asset() {
  case "$(uname -s)" in
    Darwin) os=darwin ;;
    Linux) os=linux ;;
    *) fail "不支援的系統：$(uname -s)；Windows 請改用 install.ps1" ;;
  esac
  case "$(uname -m)" in
    arm64 | aarch64) arch=arm64 ;;
    x86_64 | amd64) arch=amd64 ;;
    *) fail "不支援的 CPU 架構：$(uname -m)" ;;
  esac
  echo "cr-$os-$arch"
}

download_release() {
  command -v curl >/dev/null 2>&1 || fail '下載需要 curl'
  url="${CR_DOWNLOAD_URL:-$RELEASE_URL/$(release_asset)}"
  curl -fsSL "$url" -o "$1" || fail "下載執行檔失敗：$url"
  [ -s "$1" ] || fail '下載到的執行檔是空的'
}

# $ZDOTDIR may be a terminal's temporary integration dir (e.g. Terax), so ask a
# clean zsh, which only sees the value the user set in ~/.zshenv.
find_zsh_rc() {
  zsh_dir=$(env -u ZDOTDIR zsh -c 'printf %s "${ZDOTDIR:-$HOME}"' </dev/null 2>/dev/null | tail -n 1 || true)
  echo "${zsh_dir:-$HOME}/.zshrc"
}

find_shell_rc() {
  case "$(basename "${SHELL:-}")" in
    zsh) find_zsh_rc ;;
    bash) echo "$HOME/.bashrc" ;;
  esac
}

write_shell_block() {
  # Keep trailing state intact so uninstall + install leaves the file byte-identical.
  if [ -s "$1" ] && [ -n "$(tail -c 1 "$1")" ]; then
    printf '\n' >> "$1"
  fi
  {
    echo "$BLOCK_START"
    cat <<'EOF'
case ":$PATH:" in
  *":$HOME/.local/bin:"*) ;;
  *) export PATH="$HOME/.local/bin:$PATH" ;;
esac
function cr() {
  command rm -f /tmp/cr-cwd
  command cr "$@"
  local target_dir="$(command cat /tmp/cr-cwd 2>/dev/null)"
  [ -n "$target_dir" ] && cd "$target_dir"
  command rm -f /tmp/cr-cwd
}
EOF
    echo "$BLOCK_END"
  } >> "$1"
}

install_shell_block() {
  shell_rc=$(find_shell_rc)
  if [ -z "$shell_rc" ]; then
    echo '! 目前的 shell 不是 zsh 或 bash，未設定自動 cd；cr 其他功能不受影響'
    echo "  請確認 $BIN_DIR 已在 PATH 中"
    return 0
  fi
  if [ -f "$shell_rc" ] && grep -qxF "$BLOCK_START" "$shell_rc"; then
    echo "✓ shell 整合已存在：$shell_rc"
    return 0
  fi
  write_shell_block "$shell_rc"
  echo "✓ 已寫入 shell 整合：$shell_rc"
}

main() {
  check_bin_path
  repo_dir=$(find_repo_dir)

  mkdir -p "$SHARE_DIR" "$BIN_DIR"
  tmp_file="$DIST_DEST.tmp.$$"
  trap 'rm -f "$tmp_file"' EXIT

  if [ -n "$repo_dir" ]; then
    echo '→ 從原始碼編譯'
    build_from_source "$repo_dir" "$tmp_file"
  else
    echo '→ 下載執行檔'
    download_release "$tmp_file"
  fi

  chmod 755 "$tmp_file"
  mv "$tmp_file" "$DIST_DEST"
  rm -f "$LEGACY_DEST"
  ln -sf "$DIST_DEST" "$BIN_PATH"
  echo "✓ 已安裝指令：$BIN_PATH"

  install_shell_block

  command -v claude >/dev/null 2>&1 || echo '! 找不到 claude 指令，接續或新開會話需要 Claude Code'
  echo '✅ 完成！開新終端機後執行 cr 即可使用'
}

# Everything runs from here, so a truncated `curl | sh` download can't half-execute.
main "$@"
