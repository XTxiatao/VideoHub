#!/usr/bin/env bash
set -euo pipefail

repo_root="${VIDEOHUB_REPO_ROOT:-$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)}"
host="${VIDEOHUB_HOST:-0.0.0.0}"
port="${VIDEOHUB_PORT:-8094}"
service_user="${VIDEOHUB_SERVICE_USER:-${SUDO_USER:-$(id -un)}}"
legacy_runtime="${VIDEOHUB_LEGACY_RUNTIME_DIR:-/home/tao/FocusLock/server/runtime}"
bin_dir="/opt/videohub/bin"
bin_path="$bin_dir/videohub-server"
service_file="/etc/systemd/system/videohub-server.service"

if [[ ! -f "$repo_root/server/go.mod" || ! -f "$repo_root/server/generate_video_subtitle.py" ]]; then
  echo "VideoHub server sources are incomplete: $repo_root/server" >&2
  exit 2
fi
if ! command -v go >/dev/null 2>&1; then
  echo "go is not installed" >&2
  exit 3
fi
if ! service_passwd="$(getent passwd "$service_user")"; then
  echo "Service user does not exist: $service_user" >&2
  exit 4
fi
service_group="$(id -gn "$service_user")"
service_home="$(printf '%s' "$service_passwd" | cut -d: -f6)"
path_value="$service_home/.local/bin:$service_home/.npm-global/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"

install -d -o "$service_user" -g "$service_group" "$bin_dir" "$repo_root/server/runtime"

cd "$repo_root/server"
go test ./...
CGO_ENABLED=0 go build -o videohub-server .
install -m 0755 -o "$service_user" -g "$service_group" videohub-server "$bin_path"

if [[ -d "$legacy_runtime" && ! -e "$repo_root/server/runtime/video_library.db" ]]; then
  runtime_files=(
    video_library.db
    youtube_url_config.json
    youtube_source_index.json
    youtube_sync_status.json
    youtube_video_list_cache.ndjson
    115_asset_repair_queue.txt
    115_subtitle_repair_state.json
  )
  for runtime_file in "${runtime_files[@]}"; do
    if [[ -f "$legacy_runtime/$runtime_file" ]]; then
      install -m 0644 -o "$service_user" -g "$service_group" \
        "$legacy_runtime/$runtime_file" "$repo_root/server/runtime/$runtime_file"
    fi
  done
  echo "Migrated legacy video runtime metadata from $legacy_runtime"
fi

sed \
  -e "s|@SERVICE_USER@|$service_user|g" \
  -e "s|@SERVICE_GROUP@|$service_group|g" \
  -e "s|@SERVICE_HOME@|$service_home|g" \
  -e "s|@REPO_ROOT@|$repo_root|g" \
  -e "s|@BIN_PATH@|$bin_path|g" \
  -e "s|@HOST@|$host|g" \
  -e "s|@PORT@|$port|g" \
  -e "s|@PATH_VALUE@|$path_value|g" \
  "$repo_root/server/systemd/videohub-server.service" > "$service_file"

systemctl daemon-reload
systemctl enable --now videohub-server.service >/dev/null
systemctl restart videohub-server.service
echo "Installed videohub-server.service for $repo_root on $host:$port"
