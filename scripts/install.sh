#!/bin/sh
set -eu

# 通过管道安装时，脚本下载中断不会执行未读完的函数。
main() {
  case "$(uname -s)-$(uname -m)" in
    Linux-x86_64|Linux-amd64) architecture=amd64 ;;
    Linux-aarch64|Linux-arm64) architecture=arm64 ;;
    *) echo "Textend requires Linux on x64 or ARM64." >&2; exit 1 ;;
  esac

  usage="Usage: sh install.sh [ARCHIVE | --uninstall]"

  if [ "$#" -gt 1 ]; then
    echo "$usage" >&2
    exit 2
  fi
  case "${1:-}" in
    --uninstall) exec sh "$HOME/.local/textend.app/install.sh" --uninstall ;;
    -h|--help) echo "$usage"; return ;;
    -*) echo "$usage" >&2; exit 2 ;;
  esac

  work=$(mktemp -d)
  trap 'rm -rf "$work"' EXIT
  trap 'exit 1' HUP INT TERM

  archive=${1:-}

  if [ -z "$archive" ]; then
    archive="$work/textend.tar.gz"
    curl -fsSL "https://github.com/textend-dev/editor/releases/latest/download/textend-linux-$architecture.tar.gz" -o "$archive"
  fi

  tar -xzf "$archive" -C "$work" install.sh
  sh "$work/install.sh" "$archive"
}

main "$@"
