# CLAUDE.md

This file is the Claude Code project instruction file for VideoHub. Keep it in
sync with `AGENTS.md`, `.cursorrules`, and the router debugging section of
`README.md`.

## Project Identity

VideoHub owns both the Android TV / Google TV video-wall client and the Linux
video service. The server provides video ingestion, catalog, AList/115 access,
YouTube/yt-dlp downloads, subtitle generation, FFmpeg transcoding, and scheduled
maintenance. FocusLock no longer contains a phone video module or video server.

The package name is `com.focuslock.videohub`.

## Required TV Context

When a task mentions "TV", "Google TV", "Google TV box", "install", "launch",
"screenshot", or "ADB" in this repository, assume the target is the verified
Google TV Streamer unless the user explicitly names another device.

- Router SSH: `root@192.168.8.1`
- SSH key: `~/.ssh/id_ed25519_agent_remote`
- Router ADB path: `/usr/bin/adb`
- TV ADB serial: `192.168.8.109:5555`
- TV product: `Google TV Streamer`
- TV device: `kirkwood`
- Android: `14`, SDK `34`
- Display: physical `3840x2160`, override `1920x1080`

Do not conclude that no TV is available only because local `adb devices` is
empty. The verified path is local machine -> router SSH -> router-side ADB ->
Google TV Streamer.

## Build

```bash
ANDROID_HOME=/opt/android-sdk ANDROID_SDK_ROOT=/opt/android-sdk ./gradlew :app:assembleDebug

# Linux video server (default port 8094)
cd server && go test ./... && CGO_ENABLED=0 go build -o videohub-server .
```

The debug APK is:

```text
app/build/outputs/apk/debug/app-debug.apk
```

Install or update the Linux service with:

```bash
sudo ./server/install_videohub_server.sh
```

The service is `videohub-server.service`, the installed binary is
`/opt/videohub/bin/videohub-server`, and runtime data is stored in
`server/runtime/`. The first install copies the active video database and
configuration from `/home/tao/FocusLock/server/runtime` only when VideoHub has
no database yet. Existing `FOCUSLOCK_*` media/AList environment names and the
`/115/FocusLock/video` layout remain compatible during this migration.

## 115 QR Reauthorization

When the TV client's direct AList metadata or playback URL request fails, it
asks the VideoHub server to distinguish an AList outage from an expired 115
Open authorization. If AList is reachable but `/115/FocusLock` is not, the TV
automatically displays a 115 App QR dialog, polls the server, and retries the
original refresh or playback after the server verifies recovery.

- `POST /api/alist/115/auth/start` — probe storage and create/reuse one QR session
- `GET /api/alist/115/auth/status?sessionId=` — return the secret-free session state
- `GET /api/alist/115/auth/qr?sessionId=&version=` — return the current PNG QR code

The server alone owns the device verifier and 115/AList credentials. Never
return or log the verifier, access token, refresh token, or AList admin token.
The active QR renews automatically after four minutes. On scan confirmation,
the server updates the matching `/115` `115 Open` storage, reloads AList, and
must refresh-read `/115/FocusLock` before reporting success.

## Install, Launch, And Screenshot

After a successful Android build, install through the router when the task asks
for validation on TV, a screenshot, or an installed APK:

```bash
scp -i ~/.ssh/id_ed25519_agent_remote app/build/outputs/apk/debug/app-debug.apk root@192.168.8.1:/tmp/videohub-debug.apk
ssh -i ~/.ssh/id_ed25519_agent_remote root@192.168.8.1 'adb connect 192.168.8.109:5555 && adb devices -l'
ssh -i ~/.ssh/id_ed25519_agent_remote root@192.168.8.1 'adb -s 192.168.8.109:5555 install -r -d /tmp/videohub-debug.apk'
```

Launch:

```bash
ssh -i ~/.ssh/id_ed25519_agent_remote root@192.168.8.1 'adb -s 192.168.8.109:5555 shell monkey -p com.focuslock.videohub 1'
```

Screenshot through the router:

```bash
ssh -i ~/.ssh/id_ed25519_agent_remote root@192.168.8.1 'adb -s 192.168.8.109:5555 exec-out screencap -p' > videohub_google_tv.png
```

If the user expects the screenshot in the Android client chat, upload the full
image as an Agent attachment. Do not rely on a local file path or Markdown image
link as delivery.

## Useful Checks

```bash
ssh -i ~/.ssh/id_ed25519_agent_remote root@192.168.8.1 'echo SSH_OK'
ssh -i ~/.ssh/id_ed25519_agent_remote root@192.168.8.1 'adb connect 192.168.8.109:5555; adb devices -l'
ssh -i ~/.ssh/id_ed25519_agent_remote root@192.168.8.1 'adb -s 192.168.8.109:5555 shell getprop ro.product.model'
ssh -i ~/.ssh/id_ed25519_agent_remote root@192.168.8.1 'adb -s 192.168.8.109:5555 shell wm size'
```

## Development Rules

- Optimize UI for TV remote navigation and visible focus states.
- Prefer the VideoHub server catalog, metadata, artwork, subtitles, and playback
  URLs. Do not duplicate video bodies into the Android app or repository; media
  bodies remain in 115/AList.
- Keep build and debugging instructions synchronized across `AGENTS.md`,
  `CLAUDE.md`, `.cursorrules`, and `README.md`.
- Any server or Android code change must finish with the affected build/tests
  and a local git commit. Do not report completion with uncommitted changes.
- When changing Android client code, build successfully and install the debug
  APK to the verified Google TV Streamer through the router workflow above
  before reporting completion. If a screenshot is requested, capture it after
  installing and launching the app.
