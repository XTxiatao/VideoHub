package main

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	defaultAListVideoDBRelative        = "video/database/video_library.db"
	defaultAListVideoDBBackupDir       = "video/database/backups"
	defaultAListRuntimeFileSyncDelay   = 45 * time.Second
	defaultAListRuntimeFileSyncTimeout = 10 * time.Minute
)

var alistRuntimeFileSyncEnabled bool

var videoDBAListSyncState struct {
	sync.Mutex
	timer   *time.Timer
	running bool
	pending bool
	reason  string
}

func configureAListRuntimeFileSync() {
	alistRuntimeFileSyncEnabled = !envBoolFalse("FOCUSLOCK_ALIST_RUNTIME_FILE_SYNC")
}

func alistVideoDBRelative() string {
	return firstNonBlank(cleanAListRelativePath(os.Getenv("FOCUSLOCK_VIDEO_DB_ALIST_RELATIVE")), defaultAListVideoDBRelative)
}

func alistVideoDBBackupDir() string {
	return firstNonBlank(cleanAListRelativePath(os.Getenv("FOCUSLOCK_VIDEO_DB_ALIST_BACKUP_DIR")), defaultAListVideoDBBackupDir)
}

func alistRuntimeFileSyncDelay() time.Duration {
	return envDurationSeconds("FOCUSLOCK_ALIST_RUNTIME_FILE_SYNC_DELAY_SECONDS", defaultAListRuntimeFileSyncDelay)
}

func alistRuntimeFileSyncTimeout() time.Duration {
	return envDurationSeconds("FOCUSLOCK_ALIST_RUNTIME_FILE_SYNC_TIMEOUT_SECONDS", defaultAListRuntimeFileSyncTimeout)
}

func scheduleVideoDatabaseAListSync(reason string) {
	if !alistRuntimeFileSyncEnabled || envBoolFalse("FOCUSLOCK_VIDEO_DB_ALIST_SYNC") {
		return
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "video db changed"
	}
	delay := alistRuntimeFileSyncDelay()
	videoDBAListSyncState.Lock()
	defer videoDBAListSyncState.Unlock()
	videoDBAListSyncState.pending = true
	videoDBAListSyncState.reason = reason
	if videoDBAListSyncState.timer != nil {
		videoDBAListSyncState.timer.Stop()
	}
	videoDBAListSyncState.timer = time.AfterFunc(delay, runScheduledVideoDatabaseAListSync)
}

func runScheduledVideoDatabaseAListSync() {
	videoDBAListSyncState.Lock()
	if videoDBAListSyncState.running {
		videoDBAListSyncState.pending = true
		videoDBAListSyncState.Unlock()
		return
	}
	reason := videoDBAListSyncState.reason
	videoDBAListSyncState.pending = false
	videoDBAListSyncState.running = true
	videoDBAListSyncState.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), alistRuntimeFileSyncTimeout())
	err := syncVideoDatabaseToAList(ctx, reason)
	cancel()
	if err != nil {
		log.Printf("[VIDEO_DB][ALIST] sync failed reason=%s err=%v", reason, err)
	} else {
		log.Printf("[VIDEO_DB][ALIST] sync completed reason=%s", reason)
	}

	videoDBAListSyncState.Lock()
	videoDBAListSyncState.running = false
	pending := videoDBAListSyncState.pending
	videoDBAListSyncState.Unlock()
	if pending {
		scheduleVideoDatabaseAListSync("pending video db change")
	}
}

func syncRuntimeFilesToAList(ctx context.Context) error {
	if _, _, err := syncVideoDatabaseSnapshotToAList(ctx, "manual runtime sync", true); err != nil {
		return err
	}
	return nil
}

func syncVideoDatabaseToAList(ctx context.Context, reason string) error {
	_, _, err := syncVideoDatabaseSnapshotToAList(ctx, reason, true)
	return err
}

func syncVideoDatabaseSnapshotToAList(ctx context.Context, reason string, includeBackup bool) (string, string, error) {
	snapshot, cleanup, err := createVideoDatabaseSnapshot(ctx)
	if err != nil {
		return "", "", err
	}
	defer cleanup()

	currentRelative := alistVideoDBRelative()
	if err := alistUploadFile(ctx, snapshot, currentRelative); err != nil {
		return "", "", fmt.Errorf("upload video db snapshot failed path=%s reason=%s: %w", currentRelative, reason, err)
	}
	backupRelative := ""
	if includeBackup {
		backupRelative = joinAListRelative(
			alistVideoDBBackupDir(),
			fmt.Sprintf("video_library_%s.db", time.Now().Format("20060102_150405")),
		)
		if err := alistUploadFile(ctx, snapshot, backupRelative); err != nil {
			return "", "", fmt.Errorf("upload video db backup failed path=%s reason=%s: %w", backupRelative, reason, err)
		}
	}
	log.Printf("[VIDEO_DB][ALIST] uploaded current=%s backup=%s reason=%s", currentRelative, backupRelative, reason)
	return currentRelative, backupRelative, nil
}

func createVideoDatabaseSnapshot(ctx context.Context) (string, func(), error) {
	dbPath := videoSourceDBPath()
	if _, err := os.Stat(dbPath); err != nil {
		return "", func() {}, err
	}
	tempDir, err := os.MkdirTemp("", "focuslock-video-db-snapshot-*")
	if err != nil {
		return "", func() {}, err
	}
	cleanup := func() { _ = os.RemoveAll(tempDir) }
	snapshot := filepath.Join(tempDir, "video_library.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		cleanup()
		return "", func() {}, err
	}
	defer db.Close()
	_, _ = db.ExecContext(ctx, "PRAGMA busy_timeout = 5000")
	if _, err := db.ExecContext(ctx, "VACUUM INTO "+sqliteStringLiteral(snapshot)); err != nil {
		cleanup()
		return "", func() {}, err
	}
	if info, err := os.Stat(snapshot); err != nil {
		cleanup()
		return "", func() {}, err
	} else if info.Size() <= 0 {
		cleanup()
		return "", func() {}, fmt.Errorf("empty video db snapshot")
	}
	return snapshot, cleanup, nil
}

func sqliteStringLiteral(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}
