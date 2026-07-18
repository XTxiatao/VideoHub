#!/usr/bin/env bash
set -euo pipefail

repo_root="${VIDEOHUB_REPO_ROOT:-$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)}"
log_file="${VIDEOHUB_115_JA_SUBTITLE_CONVERT_LOG:-$repo_root/server/runtime/115_ja_subtitle_convert_$(date +%Y%m%d_%H%M%S).log}"

mkdir -p "$(dirname "$log_file")"
{
  echo "$(date -Is) start Japanese-only subtitle conversion repo=$repo_root args=$*"
  set +e
  "$repo_root/server/scripts/convert_115_subtitles_japanese_only.py" "$@"
  code=$?
  set -e
  echo "$(date -Is) Japanese-only subtitle conversion exit=$code"
  exit "$code"
} >>"$log_file" 2>&1
