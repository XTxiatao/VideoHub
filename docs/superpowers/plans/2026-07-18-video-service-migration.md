# Video Service Migration Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Move the complete FocusLock video ingestion, catalog, subtitle, transcoding, and AList runtime into VideoHub, then remove the FocusLock server and Android video modules.

**Architecture:** VideoHub gains an independent Go service on port 8094, owns `server/runtime`, and keeps the existing `/115/FocusLock/video` layout, SQLite schema, and `FOCUSLOCK_*` media environment variables for a low-risk first migration. FocusLock keeps only the generic AList operations needed by OTA, while all `/api/videos/*`, media schedulers, maintenance commands, and Android video surfaces are removed.

**Tech Stack:** Go 1.25, modernc SQLite, AList/115, yt-dlp, FFmpeg/ffprobe, Python subtitle tooling, systemd, Android Kotlin/Room.

---

### Task 1: Establish VideoHub server boundaries with failing tests

**Files:**
- Create: `server/main_test.go`
- Create: `server/router_test.go`
- Create: `server/runtime_paths_test.go`
- Create: `server/*_test.go` migrated from FocusLock video tests

- [ ] **Step 1: Copy the existing video behavior tests before production files**

Copy `alist_client_test.go`, `child_process_linux_test.go`, `video_library_paths_test.go`, `video_premedia_alist_test.go`, `video_processing_jobs_test.go`, `video_subtitle_generation_test.go`, `video_test_helpers_test.go`, and `youtube_handlers_test.go` from `FocusLock/server/message_center` into `VideoHub/server`.

- [ ] **Step 2: Add service-boundary tests**

Test that `router` serves `/api/health` as module `videohub_server`, keeps `/api/videos` available, rejects FocusLock-only `/api/version/latest`, and that `isVideoHubRepoRoot` recognizes a repository containing `server/generate_video_subtitle.py`.

- [ ] **Step 3: Run tests and verify RED**

Run: `cd /home/tao/VideoHub/server && go test ./...`

Expected: compilation fails because the VideoHub server production package does not exist yet.

### Task 2: Move the complete video service into VideoHub

**Files:**
- Create: `server/go.mod`, `server/go.sum`
- Create: `server/alist_client.go`, `server/alist_runtime_files.go`
- Create: `server/child_process_linux.go`, `server/http_json_helpers.go`
- Create: `server/video_*.go`, `server/youtube_*.go`
- Create: `server/generate_video_subtitle.py`
- Create: `server/generate_video_subtitle_test.py`
- Create: `server/convert_115_subtitles_japanese_only_test.py`
- Create: `server/scripts/convert_115_subtitles_japanese_only.py`
- Create: `server/main.go`, `server/router.go`, `server/runtime_paths.go`

- [ ] **Step 1: Mechanically migrate the proven video implementation**

Copy the listed production sources from `FocusLock/server/message_center`, preserving logic and tests. Retain `/115/FocusLock/video` and existing `FOCUSLOCK_*` media variables so the database, AList paths, and deployed credentials remain compatible.

- [ ] **Step 2: Implement the VideoHub process boundary**

Create a video-only router for `/api/health`, `/api/videos`, `/api/videos/sync-status`, direct/resource/transcode URLs, media raw paths, download/sync/subtitle-offset, and playback-failure. Create a video-only `main` with the existing maintenance flags and four independent schedulers, defaulting to `0.0.0.0:8094`.

- [ ] **Step 3: Re-home runtime paths**

Use `VIDEOHUB_REPO_ROOT`, `VIDEOHUB_RUNTIME_DIR`, and `/home/tao/VideoHub` fallbacks. Update subtitle script lookup and repair queue lookup to VideoHub paths, and update auto-repair guidance to the VideoHub installer.

- [ ] **Step 4: Run tests and verify GREEN**

Run: `cd /home/tao/VideoHub/server && go test ./...`

Expected: all migrated and new Go tests pass.

- [ ] **Step 5: Run Python tests**

Run: `cd /home/tao/VideoHub/server && python3 -m unittest generate_video_subtitle_test.py convert_115_subtitles_japanese_only_test.py`

Expected: all subtitle tests pass.

### Task 3: Add VideoHub service operations and project documentation

**Files:**
- Create: `server/install_videohub_server.sh`
- Create: `server/systemd/videohub-server.service`
- Create: `server/run_115_artifact_reconcile.sh`
- Create: `server/run_115_japanese_subtitle_convert.sh`
- Create: `server/run_115_missing_subtitle_generation.sh`
- Create: `server/run_115_subtitle_repair.sh`
- Modify: `.gitignore`
- Modify: `AGENTS.md`, `CLAUDE.md`, `.cursorrules`, `README.md`

- [ ] **Step 1: Add a systemd installer**

Build `/opt/videohub/bin/videohub-server`, install `videohub-server.service`, load `/etc/focuslock/focuslockd.env` for credential compatibility, default to port 8094, and migrate the active video database/config/cache files from `FocusLock/server/runtime` only when their VideoHub targets do not exist.

- [ ] **Step 2: Move maintenance launchers**

Point all four 115 maintenance scripts at `/opt/videohub/bin/videohub-server` or the VideoHub source scripts and write logs under `VideoHub/server/runtime`.

- [ ] **Step 3: Synchronize all project identity documents**

Document VideoHub as the owner of both the TV client and Linux video service, including build, install, runtime, port, AList compatibility, and the rule that video bodies remain in 115/AList.

- [ ] **Step 4: Build the VideoHub server**

Run: `cd /home/tao/VideoHub/server && CGO_ENABLED=0 go build -o videohub-server .`

Expected: exit code 0 and a Linux server binary.

- [ ] **Step 5: Commit VideoHub**

Run: `git add` only tracked migration files plus the plan, then `git commit -m "迁移视频服务到VideoHub"`.

Expected: one local commit; unrelated untracked screenshots remain untouched.

### Task 4: Remove the FocusLock server video module

**Files:**
- Modify: `server/message_center/main.go`, `routes.go`, `server_runtime.go`, `state.go`, `http_json_helpers.go`, `db_web_handlers.go`, `alist_client.go`
- Delete: `server/message_center/video_*.go`, `server/message_center/youtube_*.go`, migrated Python files and their tests
- Delete: `server/run_115_*.sh`, `server/scripts/convert_115_subtitles_japanese_only.py`
- Modify: `server/README.md`, `AGENTS.md`, `CLAUDE.md`

- [ ] **Step 1: Add a server regression test**

Add a test asserting `/api/videos`, `/api/videos/sync`, and `/video/library/...` return 404 while `/api/health` and `/api/version/latest` remain registered.

- [ ] **Step 2: Run the focused test and verify RED**

Run: `cd /home/tao/FocusLock/server && go test ./message_center -run TestRouterDoesNotExposeVideoModule`

Expected: failure because the old video routes still exist.

- [ ] **Step 3: Remove routes, flags, schedulers, paths, and files**

Reduce `message_center` startup to OTA/log/auth/notification/supervisor responsibilities. Keep the generic AList client methods required by OTA and move its three generic formatting helpers out of the deleted YouTube file. Remove the video database from the local DB web page.

- [ ] **Step 4: Verify FocusLock Go tests and build**

Run: `cd /home/tao/FocusLock/server && go test ./... && CGO_ENABLED=0 go build -o /tmp/focuslock-message-center ./message_center`

Expected: all packages pass and the reduced message center builds.

### Task 5: Remove the FocusLock Android video module

**Files:**
- Delete: `FocusLock/app/src/main/java/com/focuslock/video/**`
- Delete: `FocusLock/app/src/main/java/com/focuslock/ui/VideoLibraryActivity.kt`, `VideoLibraryFullscreenRestorePolicy.kt`, `VideoPlaybackQueueResolver.kt`, `VideoSortSelectionOutlineView.kt`
- Delete: `FocusLock/app/src/main/java/com/focuslock/data/VideoResourceDao.kt`, `VideoResourceEntity.kt`
- Delete: `FocusLock/app/src/main/java/com/focuslock/learning/VideoReviewQuizRequest.kt`
- Delete: corresponding unit tests and video-only layouts/drawables
- Modify: `AndroidManifest.xml`, `LockScheduleDatabase.kt`, `FloatingDockManager.kt`, `FloatingDockShellController.kt`, `DailyLearningContentGenerator.kt`, `AiFeatureRoute.kt`, strings and Gradle dependencies

- [ ] **Step 1: Add migration coverage**

Add a version-30 database fixture containing `video_resources`, migrate to version 31, and assert the table is absent while non-video records remain.

- [ ] **Step 2: Run the migration test and verify RED**

Run: `cd /home/tao/FocusLock/FocusLock && ./gradlew :app:testDebugUnitTest --tests com.focuslock.data.LockScheduleDatabaseMigrationTest`

Expected: failure because migration 30→31 and database version 31 do not exist.

- [ ] **Step 3: Implement database and UI removal**

Remove the Room entity/DAO, add `MIGRATION_30_31` with `DROP TABLE IF EXISTS video_resources`, remove the floating-dock video button and launcher, remove video-review routing, remove manifest components, delete video-only resources/tests, and rename the shared dock background/chrome terminology so generic screens do not retain a video-module dependency.

- [ ] **Step 4: Update the app description**

State in the “版本与更新” project overview that phone video browsing/playback has moved to the standalone VideoHub project.

- [ ] **Step 5: Verify Android tests**

Run: `cd /home/tao/FocusLock/FocusLock && ./gradlew :app:testDebugUnitTest -PcommitMessage="迁移视频服务并移除手机视频模块"`

Expected: all unit tests pass.

### Task 6: Commit, deploy in single-writer order, and verify

**Files:**
- Commit all intended FocusLock changes with the required atomic script.

- [ ] **Step 1: Run the FocusLock atomic build and commit once**

Run: `cd /home/tao/FocusLock && ./server/atomic_commit_build_notify.sh -CommitMessage "迁移视频服务并移除手机视频模块"`

Expected: Android APK build succeeds and a local Chinese commit is created.

- [ ] **Step 2: Install the reduced FocusLock service first**

Run the FocusLock service installer, then restart only the `message_center` child through its supervisor-compatible lifecycle so the old writer is gone before VideoHub starts.

- [ ] **Step 3: Install and start VideoHub server**

Run: `cd /home/tao/VideoHub && sudo ./server/install_videohub_server.sh`

Expected: runtime database/config is migrated once, `videohub-server.service` is active on port 8094, and no second video writer remains in FocusLock.

- [ ] **Step 4: Install the FocusLock APK if local ADB is connected**

Run `adb devices`; when exactly one device is available, run `adb install -r -d /home/tao/FocusLock/FocusLock/app/build/outputs/apk/debug/app-debug.apk`.

- [ ] **Step 5: Final verification**

Run fresh Go tests/builds, FocusLock Android unit tests/build, `curl http://127.0.0.1:8094/api/health`, `curl http://127.0.0.1:8094/api/videos`, and confirm `curl -k https://127.0.0.1:8090/api/videos` returns 404 while FocusLock OTA health remains available.

- [ ] **Step 6: Review diffs and commits**

Check both repositories for accidental files, ensure VideoHub screenshots remain untracked, verify the two commit records, and fix any Critical or Important review findings before reporting completion.
