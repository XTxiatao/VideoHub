#!/usr/bin/env bash
set -euo pipefail

repo_root="${VIDEOHUB_REPO_ROOT:-$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)}"
language="${VIDEOHUB_115_MISSING_SUBTITLE_LANGUAGE:-all}"
log_file="${VIDEOHUB_115_MISSING_SUBTITLE_LOG:-$repo_root/server/runtime/115_missing_subtitles_$(date +%Y%m%d_%H%M%S).log}"
server_bin="${VIDEOHUB_SERVER_BIN:-/opt/videohub/bin/videohub-server}"

mkdir -p "$(dirname "$log_file")"
{
  echo "$(date -Is) start missing subtitle generation language=$language repo=$repo_root"
  set +e
  "$server_bin" --recover-video-jobs --generate-115-missing-subtitles \
    --generate-115-missing-subtitle-language "$language"
  code=$?
  set -e
  echo "$(date -Is) missing subtitle generation exit=$code"
  "$server_bin" --sync-runtime-files
  exit "$code"
} >>"$log_file" 2>&1
