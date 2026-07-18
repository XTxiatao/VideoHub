# VideoHub 115 QR Reauthorization Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add automatic TV-displayed 115 QR reauthorization that securely refreshes the AList `115 Open` storage on the VideoHub server.

**Architecture:** A Go in-memory session manager owns device-code creation, polling, QR proxying, and AList storage updates. A focused Kotlin client/model layer drives a TV dialog and retries the failed AList operation only after the server verifies recovery.

**Tech Stack:** Go `net/http` and `httptest`, AList admin API, AList 115 OAuth helper API, Kotlin/JVM, Android Views, JUnit 4.

---

### Task 1: Server session contract

**Files:**
- Create: `server/one_one_five_auth.go`
- Create: `server/one_one_five_auth_test.go`
- Modify: `server/router.go`

- [ ] Write a failing router test for `POST /api/alist/115/auth/start`, status lookup, and QR retrieval.
- [ ] Run `cd server && go test ./...` and confirm the new route is missing.
- [ ] Define JSON response types, session states, and one-active-session synchronization.
- [ ] Register the three routes and rerun the focused tests.

### Task 2: 115 OAuth lifecycle

**Files:**
- Modify: `server/one_one_five_auth.go`
- Modify: `server/one_one_five_auth_test.go`

- [ ] Write failing tests using an `httptest.Server` for device-code creation, QR image download, waiting responses, successful token exchange, and QR renewal after expiry.
- [ ] Run the focused tests and confirm each fails for the missing behavior.
- [ ] Implement configurable HTTP endpoints, bounded request timeouts, secret-free public status, polling, and QR byte storage.
- [ ] Rerun focused and full Go tests.

### Task 3: AList storage update and recovery proof

**Files:**
- Modify: `server/one_one_five_auth.go`
- Modify: `server/one_one_five_auth_test.go`
- Modify: `server/alist_client.go`

- [ ] Write failing tests for healthy-directory short circuit, AList-unavailable rejection, `115 Open` storage selection, preservation of storage fields, credential replacement, `load_all`, and refreshed directory verification.
- [ ] Run the focused tests and verify expected failures.
- [ ] Add authenticated AList admin JSON helpers and implement the minimal storage update flow.
- [ ] Rerun full Go tests and Python server tests.

### Task 4: TV status model and API client

**Files:**
- Create: `app/src/main/java/com/focuslock/videohub/OneOneFiveAuth.kt`
- Create: `app/src/test/java/com/focuslock/videohub/OneOneFiveAuthTest.kt`
- Modify: `app/build.gradle.kts`

- [ ] Add JUnit and JSON test dependencies, then write failing parsing tests for active, successful, failed, and QR-version-changing responses.
- [ ] Run `./gradlew :app:testDebugUnitTest` and confirm the model is absent.
- [ ] Implement immutable response models and the HTTP client for start, status, and QR download.
- [ ] Rerun Android unit tests.

### Task 5: TV dialog and automatic retry

**Files:**
- Modify: `app/src/main/java/com/focuslock/videohub/MainActivity.kt`
- Modify: `app/src/main/java/com/focuslock/videohub/OneOneFiveAuth.kt`

- [ ] Add model tests for terminal-state and retry decisions, run them red, then implement those decisions.
- [ ] Add a remote-friendly rounded dialog with QR image, status text, cancel action, two-second polling, QR-version reload, and lifecycle cleanup.
- [ ] Connect startup and manual AList refresh failures to the dialog; on verified success automatically repeat the original refresh.
- [ ] Rerun Android unit tests.

### Task 6: Documentation, build, deployment, and Git completion

**Files:**
- Modify: `README.md`
- Modify: `AGENTS.md`
- Modify: `CLAUDE.md`
- Modify: `.cursorrules`

- [ ] Document the three endpoints, service ownership, TV behavior, and troubleshooting flow in all synchronized project instructions.
- [ ] Run `cd server && go test ./... && python3 -m unittest generate_video_subtitle_test.py convert_115_subtitles_japanese_only_test.py && CGO_ENABLED=0 go build -o videohub-server .`.
- [ ] Run `ANDROID_HOME=/opt/android-sdk ANDROID_SDK_ROOT=/opt/android-sdk ./gradlew :app:testDebugUnitTest :app:assembleDebug`.
- [ ] Deploy with `sudo ./server/install_videohub_server.sh`, verify service health and auth route behavior without invalidating the live token.
- [ ] Install `app-debug.apk` through router ADB to `192.168.8.109:5555`.
- [ ] Commit only intended files, excluding existing untracked screenshots, and push `main`.
- [ ] Create annotated FocusLock tag `v4.7` at `03582f6c`, push FocusLock `main` and `v4.7`, then verify remote refs.
