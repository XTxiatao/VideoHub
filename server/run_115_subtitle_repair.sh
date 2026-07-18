#!/usr/bin/env bash
set -euo pipefail

repo_root="${VIDEOHUB_REPO_ROOT:-$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)}"
queue_file="${VIDEOHUB_115_SUBTITLE_REPAIR_QUEUE_FILE:-$repo_root/server/runtime/115_asset_repair_queue.txt}"
language="${VIDEOHUB_115_SUBTITLE_REPAIR_LANGUAGE:-all}"
asr_only="${VIDEOHUB_115_SUBTITLE_REPAIR_ASR_ONLY:-1}"
sidecar_timeline_agent="${VIDEOHUB_115_SUBTITLE_REPAIR_SIDECAR_TIMELINE_AGENT:-0}"
log_file="${VIDEOHUB_115_SUBTITLE_REPAIR_LOG:-$repo_root/server/runtime/115_subtitle_repair_$(date +%Y%m%d_%H%M%S).log}"
server_bin="${VIDEOHUB_SERVER_BIN:-/opt/videohub/bin/videohub-server}"

args=(--recover-video-jobs --repair-115-subtitles-from-file "$queue_file" \
  --repair-115-subtitle-language "$language" --mark-not-ready-first)
case "${asr_only,,}" in 1|true|yes|y|on) args+=(--repair-115-subtitles-asr-only) ;; esac
case "${sidecar_timeline_agent,,}" in 1|true|yes|y|on) args+=(--repair-115-subtitles-sidecar-timeline-agent) ;; esac

mkdir -p "$(dirname "$log_file")"
{
  echo "$(date -Is) start subtitle repair queue=$queue_file language=$language repo=$repo_root"
  set +e
  "$server_bin" "${args[@]}"
  code=$?
  set -e
  echo "$(date -Is) subtitle repair exit=$code"
  "$server_bin" --sync-runtime-files
  exit "$code"
} >>"$log_file" 2>&1
