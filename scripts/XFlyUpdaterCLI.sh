#!/usr/bin/env bash
# xflyupdater-cli launcher for bash: Git Bash/MSYS/Cygwin, WSL and Linux.
# It forwards every argument unchanged to the native Go binary for this OS.
set -euo pipefail

script_dir="$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
system="$(uname -s 2>/dev/null || echo unknown)"

case "$system" in
  MINGW*|MSYS*|CYGWIN*)
    binary="$script_dir/XFlyUpdaterCLI.exe"
    ;;
  Linux*)
    case "$(uname -m)" in
      x86_64|amd64) binary="$script_dir/XFlyUpdaterCLI-linux-amd64" ;;
      *)
        printf 'xflyupdater-cli: unsupported Linux architecture: %s\n' "$(uname -m)" >&2
        exit 2
        ;;
    esac
    if [[ -f "$binary" && ! -x "$binary" ]]; then
      chmod +x "$binary" 2>/dev/null || true
    fi
    ;;
  *)
    printf 'xflyupdater-cli: this launcher supports Git Bash, WSL and Linux; got %s\n' "$system" >&2
    printf 'See docs/XFlyUpdaterCLI.md for other platforms.\n' >&2
    exit 2
    ;;
esac

if [[ ! -f "$binary" ]]; then
  printf 'xflyupdater-cli: missing native binary %s\n' "$binary" >&2
  printf 'Build it with scripts/build-server.sh first.\n' >&2
  exit 1
fi

exec "$binary" "$@"
