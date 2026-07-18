#!/usr/bin/env bash
set -euo pipefail

repo_root="${VIDEOHUB_REPO_ROOT:-$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)}"
log_file="${VIDEOHUB_115_ARTIFACT_RECONCILE_LOG:-$repo_root/server/runtime/115_artifact_reconcile_$(date +%Y%m%d_%H%M%S).log}"
server_bin="${VIDEOHUB_SERVER_BIN:-/opt/videohub/bin/videohub-server}"

mkdir -p "$(dirname "$log_file")"
{
  echo "$(date -Is) start artifact reconcile repo=$repo_root"
  set +e
  "$server_bin" --reconcile-115-artifacts
  code=$?
  set -e
  echo "$(date -Is) artifact reconcile exit=$code"
  "$server_bin" --sync-runtime-files
  exit "$code"
} >>"$log_file" 2>&1
