#!/usr/bin/env bash
# Build the release-side CLI from Bash (Linux, WSL or Windows Git Bash).
set -euo pipefail

project="$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$project"

if [[ -z "${GO:-}" ]]; then
  if command -v go >/dev/null 2>&1; then
    GO="$(command -v go)"
  elif [[ -x /d/Tools/go/bin/go.exe ]]; then
    GO=/d/Tools/go/bin/go.exe
    export GOPATH="${GOPATH:-D:/Tools/gopath}"
    export GOMODCACHE="${GOMODCACHE:-D:/Tools/gopath/pkg/mod}"
    export GOCACHE="${GOCACHE:-D:/Tools/gocache}"
    export GOPROXY="${GOPROXY:-https://goproxy.cn,direct}"
  else
    printf 'build-server.sh: go was not found; set GO=/path/to/go\n' >&2
    exit 1
  fi
fi

mkdir -p dist
case "$(uname -s 2>/dev/null || echo unknown)" in
  MINGW*|MSYS*|CYGWIN*)
    "$GO" build -trimpath -ldflags "-s -w" -o dist/XFlyUpdaterCLI.exe ./cmd/xflyupdater-cli
    ;;
  *)
    "$GO" build -trimpath -ldflags "-s -w" -o dist/XFlyUpdaterCLI-linux-amd64 ./cmd/xflyupdater-cli
    ;;
esac

# Always also produce the Linux x86-64 binary used by WSL and Linux bash.
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 \
  "$GO" build -trimpath -ldflags "-s -w" -o dist/XFlyUpdaterCLI-linux-amd64 ./cmd/xflyupdater-cli

cp scripts/XFlyUpdaterCLI.sh dist/XFlyUpdaterCLI.sh
chmod +x dist/XFlyUpdaterCLI.sh dist/XFlyUpdaterCLI-linux-amd64 2>/dev/null || true
printf 'Built: %s\n' "$project/dist"
