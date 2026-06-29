# CLAUDE.md

This file is the Claude Code project instruction file for VideoHub. Keep it in
sync with `AGENTS.md`, `.cursorrules`, and the router debugging section of
`README.md`.

## Project Identity

VideoHub is the Android TV / Google TV video-wall client for the video services
provided by FocusLock. It should behave as a large-screen FocusLock AList/video
client, not as an independent scanner or media server.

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
```

The debug APK is:

```text
app/build/outputs/apk/debug/app-debug.apk
```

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
- Prefer FocusLock-provided catalog, metadata, artwork, subtitles, and playback
  URLs. Do not duplicate video bodies into this app.
- Keep build and debugging instructions synchronized across `AGENTS.md`,
  `CLAUDE.md`, `.cursorrules`, and `README.md`.
- When changing Android client code, build successfully and install the debug
  APK to the verified Google TV Streamer through the router workflow above
  before reporting completion. If a screenshot is requested, capture it after
  installing and launching the app.
