# VideoHub

VideoHub is a standalone Android TV / Google TV client for the video download
and playback capabilities provided by FocusLock.

## Project purpose

VideoHub is the TV-wall client for FocusLock's video module. The app should
focus on large-screen browsing, remote-control navigation, TV-friendly playback,
and access to the video download/playback service capabilities already proven in
FocusLock.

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

Planned integration points:

- Consume FocusLock video catalog and download metadata.
- Reuse Media3/ExoPlayer playback behavior with TV-focused controls.
- Support local cache playback and subtitle selection.
- Add service settings for the FocusLock server URL.

## Router-based TV debugging

Future installation and debugging should go through the router, then use remote
ADB from the router to operate the TV box. The expected workflow is:

```bash
# 1. Build the debug APK locally.
ANDROID_HOME=/opt/android-sdk ANDROID_SDK_ROOT=/opt/android-sdk ./gradlew :app:assembleDebug

# 2. Copy the APK to the router once router SSH is available.
scp app/build/outputs/apk/debug/app-debug.apk <router-user>@<router-ip>:/tmp/videohub-debug.apk

# 3. Log in to the router and connect to the TV box over ADB.
ssh <router-user>@<router-ip>
adb connect <tv-box-ip>:5555
adb devices

# 4. Install or update VideoHub on the TV box.
adb install -r -d /tmp/videohub-debug.apk
```

Current local SSH check:

- No passwordless SSH entry for `182.168.8.1` was found.
- `182.168.8.1:22` timed out during non-interactive SSH checks.
- `192.168.8.1` exists in `~/.ssh/known_hosts`, but passwordless login failed
  for users `root`, `admin`, and `tao` with the existing local private keys.

Required before using this workflow:

```bash
ssh -o BatchMode=yes <router-user>@<router-ip> 'echo SSH_OK'
```

Build:

```bash
ANDROID_HOME=/opt/android-sdk ANDROID_SDK_ROOT=/opt/android-sdk ./gradlew :app:assembleDebug
```
