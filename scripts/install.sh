#!/usr/bin/env bash
set -euo pipefail

usage() {
  cat <<'EOF'
Usage: bash scripts/install.sh [--fresh] [--bin-dir <directory>] [--server <existing-server>]

Builds and installs Alloy from this checkout, creates the default server on a
fresh setup, enables per-user startup/crash recovery, and prints login guidance.
--fresh replaces the startup service for this Alloy home, even if it is stale
or edited. Existing servers, credentials, and data are kept.
Requires Go and a signed-in macOS launchd or Linux systemd user session. No sudo.
EOF
}

bin_dir=""
server=""
fresh=""
while [[ $# -gt 0 ]]; do
  case "$1" in
    --help|-h) usage; exit 0 ;;
    --fresh)
      [[ -z "$fresh" ]] || { usage >&2; exit 2; }
      fresh=--fresh; shift ;;
    --bin-dir)
      [[ $# -ge 2 && -z "$bin_dir" && -n "$2" && "$2" != --* ]] || { usage >&2; exit 2; }
      bin_dir="$2"; shift 2 ;;
    --server)
      [[ $# -ge 2 && -z "$server" && -n "$2" && "$2" != --* ]] || { usage >&2; exit 2; }
      server="$2"; shift 2 ;;
    *) usage >&2; exit 2 ;;
  esac
done

case "$(uname -s)" in
  Darwin|Linux) ;;
  *) printf 'Alloy installation currently supports macOS and Linux only.\n' >&2; exit 1 ;;
esac
[[ "$(id -u)" != 0 ]] || { printf 'Run this installer as your normal user, not with sudo.\n' >&2; exit 1; }
command -v go >/dev/null || { printf 'Go is required to build Alloy from this checkout.\n' >&2; exit 1; }

checkout="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
if [[ -z "$bin_dir" ]]; then
  bin_dir="$(go env GOBIN)"
  if [[ -z "$bin_dir" ]]; then
    go_path="$(go env GOPATH)"
    bin_dir="${go_path%%:*}/bin"
  fi
fi
mkdir -p "$bin_dir"
bin_dir="$(cd "$bin_dir" && pwd)"
target="$bin_dir/alloy"
[[ ! -L "$target" && ( ! -e "$target" || -f "$target" ) ]] || { printf 'Refusing to replace a symlink or nonregular destination: %s\n' "$target" >&2; exit 1; }

temporary="$(mktemp "$bin_dir/.alloy-install.XXXXXX")"
trap 'rm -f "$temporary"' EXIT
printf 'Building Alloy from %s...\n' "$checkout"
(
  cd "$checkout"
  go build -o "$temporary" ./cmd/alloy
)
chmod 0755 "$temporary"
mv -f "$temporary" "$target"
printf 'Installed binary: %s\n' "$target"
install_args=(install)
if [[ -n "$fresh" ]]; then
  install_args+=("$fresh")
fi
if [[ -n "$server" ]]; then
  install_args+=(--server "$server")
fi
"$target" "${install_args[@]}"
case ":$PATH:" in
  *":$bin_dir:"*) ;;
  *) printf '\nAdd %s to PATH to use the alloy command from any directory.\n' "$bin_dir" ;;
esac
resolved="$(command -v alloy || true)"
if [[ -n "$resolved" && "$resolved" != "$target" ]]; then
  printf '\nPATH currently selects another Alloy binary: %s\nUse %s or update PATH.\n' "$resolved" "$target"
fi
