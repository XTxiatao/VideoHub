package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type publishedAListVideoAssets struct {
	VideoRelative     string
	ThumbnailRelative string
	SubtitleRelative  string
	SubtitleLanguage  string
	SubtitleFormat    string
	SubtitleSource    string
}

var verifyAListNonEmptyRelativeRun = verifyAListNonEmptyRelative

func registerReadyAListVideo(ctx context.Context, info videoInfo, assets publishedAListVideoAssets, sourceRefs []string) (videoInfo, error) {
	assets.VideoRelative = cleanAListRelativePath(assets.VideoRelative)
	assets.ThumbnailRelative = cleanAListRelativePath(assets.ThumbnailRelative)
	assets.SubtitleRelative = cleanAListRelativePath(assets.SubtitleRelative)
	if assets.VideoRelative == "" {
		return videoInfo{}, fmt.Errorf("missing published video path id=%s", info.ID)
	}
	if assets.ThumbnailRelative == "" {
		return videoInfo{}, fmt.Errorf("missing published thumbnail path id=%s video=%s", info.ID, assets.VideoRelative)
	}
	videoFile, err := verifyAListNonEmptyRelativeRun(ctx, assets.VideoRelative)
	if err != nil {
		return videoInfo{}, fmt.Errorf("published video validation failed id=%s path=%s: %w", info.ID, assets.VideoRelative, err)
	}
	if _, err := verifyAListNonEmptyRelativeRun(ctx, assets.ThumbnailRelative); err != nil {
		return videoInfo{}, fmt.Errorf("published thumbnail validation failed id=%s path=%s: %w", info.ID, assets.ThumbnailRelative, err)
	}
	if assets.SubtitleRelative != "" {
		if _, err := verifyAListNonEmptyRelativeRun(ctx, assets.SubtitleRelative); err != nil {
			return videoInfo{}, fmt.Errorf("published subtitle validation failed id=%s path=%s: %w", info.ID, assets.SubtitleRelative, err)
		}
	}
	now := time.Now().Format(time.RFC3339)
	if strings.TrimSpace(info.ID) == "" {
		info.ID = strings.TrimSuffix(filepath.Base(assets.VideoRelative), filepath.Ext(assets.VideoRelative))
	}
	if strings.TrimSpace(info.Title) == "" {
		info.Title = info.ID
	}
	info.UpdatedAt = firstNonBlank(info.UpdatedAt, now)
	info.DownloadedAt = firstNonBlank(info.DownloadedAt, now)
	info.VideoURL = assets.VideoRelative
	info.VideoURLCandidates = []string{info.VideoURL}
	info.DirectVideoURLCandidates = nil
	info.DirectVideoURLExpiresAt = ""
	info.DirectVideoURLExpiresAtMs = 0
	info.ThumbnailURL = assets.ThumbnailRelative
	info.ThumbnailURLCandidates = []string{info.ThumbnailURL}
	if assets.SubtitleRelative != "" {
		info.SubtitleURL = assets.SubtitleRelative
		info.SubtitleURLCandidates = []string{info.SubtitleURL}
		info.SubtitleSourceKind = normalizeSubtitleSourceKind(firstNonBlank(assets.SubtitleSource, info.SubtitleSourceKind))
		subtitleLanguage := firstNonBlank(assets.SubtitleLanguage, info.SourceLanguage, "und")
		subtitleFormat := firstNonBlank(assets.SubtitleFormat, strings.TrimPrefix(strings.ToLower(filepath.Ext(assets.SubtitleRelative)), "."))
		info.Subtitles = []subtitleInfo{{
			Language:      subtitleLanguage,
			Label:         subtitleLabel(subtitleLanguage),
			URL:           info.SubtitleURL,
			URLCandidates: []string{info.SubtitleURL},
			Format:        subtitleFormat,
		}}
	} else {
		info.SubtitleURL = ""
		info.SubtitleURLCandidates = nil
		info.SubtitleSourceKind = ""
		info.Subtitles = nil
	}
	info.InfoURL = ""
	info.InfoURLCandidates = nil
	info.Size = firstPositiveInt64(info.Size, videoFile.Size)
	info.RelativePath = assets.VideoRelative
	info = withVideoLibraryMetadata(info)
	if err := deleteVideoInfoRowsForRelativePathExcept(assets.VideoRelative, info.ID); err != nil {
		return videoInfo{}, err
	}
	if err := upsertVideoInfoRecord(info, assets.VideoRelative, sourceRefs, "ready"); err != nil {
		return videoInfo{}, err
	}
	return info, nil
}

func deleteVideoInfoRowsForRelativePathExcept(relativePath string, keepID string) error {
	relativePath = cleanAListRelativePath(relativePath)
	keepID = strings.TrimSpace(keepID)
	if relativePath == "" || keepID == "" {
		return nil
	}
	db, err := openVideoSourceDB()
	if err != nil {
		return err
	}
	defer db.Close()
	result, err := db.Exec(`DELETE FROM videos WHERE relative_path = ? AND video_id != ?`, relativePath, keepID)
	if err != nil {
		return err
	}
	if rows, err := result.RowsAffected(); err == nil && rows > 0 {
		log.Printf("[VIDEO_PREMEDIA][ALIST] removed stale video rows for replaced path path=%s keep=%s rows=%d", relativePath, keepID, rows)
	}
	return nil
}

func publishedAListVideoAssetsFromInfo(info videoInfo) (publishedAListVideoAssets, error) {
	videoRelative, err := strictAListVideoRelativePath(info)
	if err != nil {
		return publishedAListVideoAssets{}, err
	}
	info.RelativePath = videoRelative
	thumbnailRelative, err := singleAListResourcePath(info, append([]string{info.ThumbnailURL}, info.ThumbnailURLCandidates...), "thumbnail")
	if err != nil {
		return publishedAListVideoAssets{}, err
	}
	subtitleValues := append([]string{info.SubtitleURL}, info.SubtitleURLCandidates...)
	subtitleLanguage := ""
	subtitleFormat := ""
	if len(info.Subtitles) > 0 {
		subtitleValues = append(subtitleValues, info.Subtitles[0].URL)
		subtitleValues = append(subtitleValues, info.Subtitles[0].URLCandidates...)
		subtitleLanguage = info.Subtitles[0].Language
		subtitleFormat = info.Subtitles[0].Format
	}
	subtitleRelative, err := singleAListResourcePath(info, subtitleValues, "subtitle")
	if err != nil {
		return publishedAListVideoAssets{}, err
	}
	return publishedAListVideoAssets{
		VideoRelative:     videoRelative,
		ThumbnailRelative: thumbnailRelative,
		SubtitleRelative:  subtitleRelative,
		SubtitleLanguage:  subtitleLanguage,
		SubtitleFormat:    subtitleFormat,
		SubtitleSource:    normalizeSubtitleSourceKind(info.SubtitleSourceKind),
	}, nil
}

func normalizeSubtitleSourceKind(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "sidecar", "external", "external_sidecar", "外挂", "外挂字幕":
		return "sidecar"
	case "embedded", "internal", "内嵌", "内置", "内置字幕":
		return "embedded"
	case "asr_codex", "codex":
		return "asr_codex"
	case "asr_claude", "claude":
		return "asr_claude"
	case "asr":
		return "asr"
	case "sidecar_timeline_agent", "timeline_agent", "sidecar_agent":
		return "timeline_agent"
	default:
		return ""
	}
}

func uploadLocalPublishedAListVideoAssets(ctx context.Context, assets publishedAListVideoAssets) error {
	for _, relative := range uniqueNonBlank([]string{assets.VideoRelative, assets.ThumbnailRelative, assets.SubtitleRelative}) {
		localPath, ok := localMediaPathForAListRelative(relative)
		if !ok {
			return fmt.Errorf("local published asset missing path=%s", relative)
		}
		if err := alistUploadFile(ctx, localPath, relative); err != nil {
			return fmt.Errorf("published asset upload failed path=%s local=%s: %w", relative, localPath, err)
		}
	}
	return nil
}

func localMediaPathForAListRelative(relative string) (string, bool) {
	relative = cleanAListRelativePath(relative)
	if relative == "" {
		return "", false
	}
	for _, root := range uniqueNonBlank([]string{youtubeMediaDir, youtubeHostedMediaDir}) {
		path := filepath.Join(root, filepath.FromSlash(relative))
		if stat, err := os.Stat(path); err == nil && !stat.IsDir() {
			return path, true
		}
	}
	return "", false
}

func cleanupPublishedLocalVideoDir(dir string, videoID string) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return
	}
	cleanDir, err := filepath.Abs(dir)
	if err != nil {
		log.Printf("[VIDEO][PUBLISH] cleanup skipped id=%s dir=%s err=%v", videoID, dir, err)
		return
	}
	allowed := false
	for _, root := range uniqueNonBlank([]string{youtubeMediaDir, youtubeHostedMediaDir}) {
		cleanRoot, rootErr := filepath.Abs(root)
		if rootErr != nil || cleanRoot == "" || cleanDir == cleanRoot {
			continue
		}
		if rel, relErr := filepath.Rel(cleanRoot, cleanDir); relErr == nil && rel != "." && !strings.HasPrefix(filepath.ToSlash(rel), "../") {
			allowed = true
			break
		}
	}
	if !allowed {
		log.Printf("[VIDEO][PUBLISH] cleanup skipped outside media root id=%s dir=%s", videoID, cleanDir)
		return
	}
	if err := os.RemoveAll(cleanDir); err != nil {
		log.Printf("[VIDEO][PUBLISH] cleanup failed id=%s dir=%s err=%v", videoID, cleanDir, err)
		return
	}
	log.Printf("[VIDEO][PUBLISH] cleaned local published dir id=%s dir=%s", videoID, cleanDir)
}

func singleAListResourcePath(info videoInfo, values []string, resourceKind string) (string, error) {
	candidates, err := strictAListResourceRelativePathCandidates(info, values, resourceKind)
	if err != nil {
		return "", err
	}
	if len(candidates) == 0 {
		return "", fmt.Errorf("missing published %s path id=%s", resourceKind, info.ID)
	}
	return candidates[0], nil
}

func firstPositiveInt64(values ...int64) int64 {
	for _, value := range values {
		if value > 0 {
			return value
		}
	}
	return 0
}
