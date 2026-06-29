# VideoHub

VideoHub is a standalone Android TV / Google TV client for the video download
and playback capabilities provided by FocusLock.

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

Build:

```bash
ANDROID_HOME=/opt/android-sdk ANDROID_SDK_ROOT=/opt/android-sdk ./gradlew :app:assembleDebug
```
