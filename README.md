# VideoHub

VideoHub contains the Android TV / Google TV video-wall client and the Linux
video ingestion/catalog service previously hosted inside FocusLock.

## Project purpose

The Android app focuses on large-screen browsing, remote-control navigation, and
TV-friendly playback. The Linux service owns AList/115 catalog access, YouTube
downloads, subtitle generation, FFmpeg transcoding, preMedia ingestion, and
scheduled maintenance. FocusLock no longer exposes video APIs or phone video UI.

The UI should be optimized for a 10-foot experience instead of copying the
phone video screens directly. Video catalog browsing, download status, subtitle
selection, resume playback, and server settings should be presented as TV-first
surfaces.

Initial scope:

- Android TV launcher entry through `LEANBACK_LAUNCHER`.
- Optional Android `HOME` entry for TV-box desktop scenarios.
- Remote-control friendly video wall with visible focus states.
- Placeholder surfaces for FocusLock video sync, download queue, subtitle
  support, and playback resume.
- Separate package name from the phone app: `com.focuslock.videohub`.

Integration points:

- Consume the VideoHub video catalog and download metadata.
- Reuse Media3/ExoPlayer playback behavior with TV-focused controls.
- Support local cache playback and subtitle selection.
- Add service settings for the FocusLock server URL.

## Linux video server

The server keeps the existing `/115/FocusLock/video` paths, SQLite schema, and
`FOCUSLOCK_*` media/AList configuration names so the first migration does not
invalidate deployed credentials or the TV client's current AList catalog.

```bash
cd server
go test ./...
python3 -m unittest generate_video_subtitle_test.py convert_115_subtitles_japanese_only_test.py
CGO_ENABLED=0 go build -o videohub-server .
cd ..
sudo ./server/install_videohub_server.sh
```

Runtime details:

- Service: `videohub-server.service`
- Binary: `/opt/videohub/bin/videohub-server`
- Default listener: `0.0.0.0:8094`
- Runtime directory: `server/runtime/`
- Legacy environment file: `/etc/focuslock/focuslockd.env`

### 115 Open automatic QR reauthorization

If the TV cannot read AList metadata or resolve a playback URL, it asks the
VideoHub server to probe `/115/FocusLock`. When the AList service and admin
login are healthy but the 115 Open directory is unavailable, the TV opens a
QR dialog automatically. Scan it with the 115 App and confirm on the phone;
the server updates the `/115` storage, reloads AList, verifies a refreshed
directory read, and the TV retries the original action.

```text
POST /api/alist/115/auth/start
GET  /api/alist/115/auth/status?sessionId=<id>
GET  /api/alist/115/auth/qr?sessionId=<id>&version=<version>
```

Only secret-free status and the QR image reach the TV. Device verifiers and
AList/115 credentials remain in server memory or AList configuration. One
active session is reused, and its QR image renews automatically after four
minutes.

The installer copies active video metadata from
`/home/tao/FocusLock/server/runtime` only when the VideoHub database does not
exist. Video bodies remain in 115/AList and are not copied into the repository
or Android application.

## Router-based TV debugging

Future installation and debugging should go through the router, then use remote
ADB from the router to operate the TV box. Passwordless SSH has been enabled for
`root@192.168.8.1` using this machine's `~/.ssh/id_ed25519_agent_remote` key.

Verified router state on 2026-06-29:

- Router SSH: `root@192.168.8.1`
- Router model/kernel: `GL-MT3000`, Linux `5.4.211`, `aarch64`
- Router LAN: `br-lan 192.168.8.1/24`
- Router WAN/uplink: `eth0 192.168.1.2/24`, default gateway `192.168.1.1`
- Router ADB: `/usr/bin/adb`, Android Debug Bridge `1.0.32`
- Router already has ADB keys under `/root/.android/`
- Existing router TV helper script: `/root/tv_sleep.sh`

`/root/tv_sleep.sh` currently targets `192.168.8.109:5555`, checks
`dumpsys display` for `mScreenState=ON`, then sends a long power key press and
enter key to sleep the TV.

Verified TV target:

- In this project, "TV", "Google TV", and "Google TV box" refer to this
  `192.168.8.109` device unless another target is explicitly named.
- ADB serial: `192.168.8.109:5555`
- Product: `Google TV Streamer`
- Manufacturer: `Google`
- Device: `kirkwood`
- Android: `14`, SDK `34`
- Display: physical `3840x2160`, override `1920x1080`
- TV features: `android.hardware.type.television`,
  `android.software.leanback`, `android.software.leanback_only`,
  `android.software.live_tv`

Other LAN observations:

- DHCP lease `192.168.8.142` is named `65Q9L-Pro-TV`, but ADB did not connect
  during the 2026-06-29 test.
- DHCP lease `192.168.8.118` is named `tg7100c`; ADB did not connect during the
  same test.

The verified workflow is:

```bash
# 1. Build the debug APK locally.
ANDROID_HOME=/opt/android-sdk ANDROID_SDK_ROOT=/opt/android-sdk ./gradlew :app:assembleDebug

# 2. Copy the APK to the router.
scp -i ~/.ssh/id_ed25519_agent_remote app/build/outputs/apk/debug/app-debug.apk root@192.168.8.1:/tmp/videohub-debug.apk

# 3. From this machine, ask the router to connect to the Google TV Streamer.
ssh -i ~/.ssh/id_ed25519_agent_remote root@192.168.8.1 'adb connect 192.168.8.109:5555 && adb devices -l'

# 4. Install or update VideoHub through router-side ADB.
ssh -i ~/.ssh/id_ed25519_agent_remote root@192.168.8.1 'adb -s 192.168.8.109:5555 install -r -d /tmp/videohub-debug.apk'
```

When changing Android client code, finish by building the debug APK and
installing it to the verified Google TV Streamer through this router workflow
before reporting completion.

Useful checks:

```bash
ssh -i ~/.ssh/id_ed25519_agent_remote root@192.168.8.1 'echo SSH_OK'
ssh -i ~/.ssh/id_ed25519_agent_remote root@192.168.8.1 'adb connect 192.168.8.109:5555; adb devices -l'
ssh -i ~/.ssh/id_ed25519_agent_remote root@192.168.8.1 'adb -s 192.168.8.109:5555 shell getprop ro.product.model'
ssh -i ~/.ssh/id_ed25519_agent_remote root@192.168.8.1 'sed -n "1,120p" /root/tv_sleep.sh'
```

Router-side interactive equivalent:

```bash
ssh -i ~/.ssh/id_ed25519_agent_remote root@192.168.8.1
adb connect 192.168.8.109:5555
adb devices
adb -s 192.168.8.109:5555 shell getprop ro.product.model
adb -s 192.168.8.109:5555 install -r -d /tmp/videohub-debug.apk
```

Build:

```bash
ANDROID_HOME=/opt/android-sdk ANDROID_SDK_ROOT=/opt/android-sdk ./gradlew :app:assembleDebug
```
