#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PROJECT_ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"

usage() {
  cat <<EOF
Usage: $(basename "$0") [flags]

Verifies upstream consistency using upstream.json as the single source of truth:
  1. go.mod <= base_revision and files[].sha256 in upstream.json
  2. internal/upstream/testdata/gotypes/*.go and internal/upstream/patches/*.patch drift check
  3. Target revision (default: base_revision from upstream.json; 'latest' for latest GitHub release; 'local' for GOROOT; or explicit tag/commit)

Flags:
  -config <path>   Path to config file (default: upstream.json)
  -target <rev>    Target revision to compare against (default: base_revision from upstream.json; 'latest' for latest GitHub release; 'local' for GOROOT; or explicit tag/commit)
  -h, --help       Show this help message
EOF
  exit 0
}

if [[ "${1:-}" == "-h" || "${1:-}" == "--help" ]]; then
  usage
fi

cd "${PROJECT_ROOT}"
exec go run ./cmd/upstreamchecker -config upstream.json "$@"
