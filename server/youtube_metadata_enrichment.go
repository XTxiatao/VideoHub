package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"os"
	"strconv"
	"strings"
	"time"
)

const defaultWeakYouTubeMetadataRepairLimit = 20

type weakYouTubeMetadataRepairSummary struct {
	Total    int
	Updated  int
	Skipped  int
	Failed   int
	Failures []string
}

func enrichVideoInfoWithTransientYouTubeMetadata(ctx context.Context, info videoInfo, sourceURL string) (videoInfo, bool, error) {
	if !needsTransientYouTubeMetadata(info, sourceURL) {
		return info, false, nil
	}
	metadata, err := fetchTransientYouTubeVideoMetadata(ctx, info.ID, firstNonBlank(sourceURL, info.SourceURL))
	if err != nil {
		return info, false, err
	}
	metadata.InfoURL = ""
	metadata.InfoURLCandidates = nil
	enriched := mergeVideoInfoFallback(info, metadata)
	changed := coreVideoMetadataChanged(info, enriched)
	if changed {
		enriched.UpdatedAt = time.Now().Format(time.RFC3339)
	}
	return enriched, changed, nil
}

func enrichVideoInfoWithLocalVideoDuration(info videoInfo, videoFile string, probe videoDurationProbeFunc) (videoInfo, bool, error) {
	if info.Duration > 0 || strings.TrimSpace(videoFile) == "" || probe == nil {
		return info, false, nil
	}
	duration, err := probe(videoFile)
	if err != nil {
		return info, false, err
	}
	seconds := roundedPositiveSeconds(duration)
	if seconds <= 0 {
		return info, false, nil
	}
	info.Duration = seconds
	info.UpdatedAt = time.Now().Format(time.RFC3339)
	return info, true, nil
}

func fetchTransientYouTubeVideoMetadata(ctx context.Context, videoID string, sourceURL string) (videoInfo, error) {
	targetURL := youtubeVideoMetadataLookupURL(videoID, sourceURL)
	if targetURL == "" {
		return videoInfo{}, fmt.Errorf("missing youtube video metadata lookup url id=%s source=%s", videoID, summarizeVideoURLForLog(sourceURL))
	}
	args := []string{
		"--dump-single-json",
		"--skip-download",
		"--no-playlist",
		"--extractor-args", ytDlpYouTubeExtractorArgs(),
		targetURL,
	}
	cmd, err := buildYtDlpCommand(args...)
	if err != nil {
		return videoInfo{}, err
	}
	cmd.Dir = repoRoot
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), ytDlpMetadataLookupTimeout())
		defer cancel()
	} else {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, ytDlpMetadataLookupTimeout())
		defer cancel()
	}
	output, err := runYtDlpJSONCommand(ctx, cmd, "video-metadata:"+summarizeVideoURLForLog(targetURL))
	if err != nil {
		return videoInfo{}, fmt.Errorf("yt-dlp video metadata failed: %w: %s", err, strings.TrimSpace(string(output)))
	}
	info, err := parseTransientYouTubeVideoMetadata(output, videoID, sourceURL)
	if err != nil {
		return videoInfo{}, err
	}
	return info, nil
}

func parseTransientYouTubeVideoMetadata(data []byte, fallbackID string, sourceURL string) (videoInfo, error) {
	if strings.TrimSpace(string(data)) == "" {
		return videoInfo{}, fmt.Errorf("empty yt-dlp video metadata output id=%s", fallbackID)
	}
	var raw struct {
		ID               string  `json:"id"`
		Title            string  `json:"title"`
		FullTitle        string  `json:"fulltitle"`
		Uploader         string  `json:"uploader"`
		Channel          string  `json:"channel"`
		Description      string  `json:"description"`
		Duration         float64 `json:"duration"`
		UploadDate       string  `json:"upload_date"`
		ReleaseDate      string  `json:"release_date"`
		Timestamp        int64   `json:"timestamp"`
		ReleaseTimestamp int64   `json:"release_timestamp"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return videoInfo{}, fmt.Errorf("parse yt-dlp video metadata failed id=%s: %w", fallbackID, err)
	}
	videoID := firstNonBlank(raw.ID, fallbackID)
	uploadDate := firstNonBlank(raw.UploadDate, raw.ReleaseDate)
	now := time.Now().Format(time.RFC3339)
	return videoInfo{
		ID:           videoID,
		Title:        firstNonBlank(raw.Title, raw.FullTitle),
		Uploader:     firstNonBlank(raw.Uploader, raw.Channel),
		Description:  strings.TrimSpace(raw.Description),
		Duration:     roundedPositiveSeconds(raw.Duration),
		UploadDate:   strings.TrimSpace(uploadDate),
		PublishedAt:  videoPublishedAt(uploadDate, raw.Timestamp, raw.ReleaseTimestamp),
		UpdatedAt:    now,
		DownloadedAt: now,
		SourceURL:    strings.TrimSpace(sourceURL),
		SourceTitle:  firstNonBlank(raw.Channel, raw.Uploader),
	}, nil
}

func repairWeakYouTubeReadyMetadataRows(ctx context.Context) (weakYouTubeMetadataRepairSummary, error) {
	summary := weakYouTubeMetadataRepairSummary{}
	db, err := openVideoSourceDB()
	if err != nil {
		return summary, err
	}
	defer db.Close()
	ids, err := listWeakYouTubeReadyMetadataIDs(ctx, db, weakYouTubeMetadataRepairLimit())
	if err != nil {
		return summary, err
	}
	summary.Total = len(ids)
	for _, videoID := range ids {
		if ctx != nil {
			if err := ctx.Err(); err != nil {
				return summary, err
			}
		}
		info, sourceRefs, ok := readVideoInfoFromDBByQuery(db, "video_id", videoID)
		if !ok {
			summary.Skipped++
			continue
		}
		enriched, changed, err := enrichVideoInfoWithTransientYouTubeMetadata(ctx, info, info.SourceURL)
		if err != nil {
			summary.Failed++
			summary.Failures = append(summary.Failures, fmt.Sprintf("%s: %v", videoID, err))
			log.Printf("[YOUTUBE][METADATA] repair failed id=%s title=%s duration=%d err=%v", videoID, summarizeText(info.Title, 80), info.Duration, err)
			continue
		}
		if !changed {
			summary.Skipped++
			log.Printf("[YOUTUBE][METADATA] repair skipped no enriched fields id=%s title=%s duration=%d", videoID, summarizeText(info.Title, 80), info.Duration)
			continue
		}
		enriched.InfoURL = ""
		enriched.InfoURLCandidates = nil
		if err := upsertVideoInfoRecord(enriched, info.RelativePath, sourceRefs, "ready"); err != nil {
			summary.Failed++
			summary.Failures = append(summary.Failures, fmt.Sprintf("%s: %v", videoID, err))
			log.Printf("[YOUTUBE][METADATA] repair upsert failed id=%s err=%v", videoID, err)
			continue
		}
		summary.Updated++
		log.Printf("[YOUTUBE][METADATA] repair updated id=%s title=%s->%s duration=%d->%d", videoID, summarizeText(info.Title, 80), summarizeText(enriched.Title, 80), info.Duration, enriched.Duration)
	}
	if summary.Failed > 0 {
		return summary, fmt.Errorf("%d youtube metadata repair(s) failed", summary.Failed)
	}
	return summary, nil
}

func listWeakYouTubeReadyMetadataIDs(ctx context.Context, db *sql.DB, limit int) ([]string, error) {
	if db == nil {
		return nil, nil
	}
	query := `
		SELECT video_id
		FROM videos
		WHERE deleted_at = ''
			AND ready_state = 'ready'
			AND has_video = 1
			AND has_thumbnail = 1
			AND has_subtitle = 1
			AND (
				source_kind = ?
				OR relative_path LIKE ?
				OR source_url LIKE ?
				OR source_url LIKE ?
			)
			AND (
				trim(title) = ''
				OR trim(title) = video_id
				OR duration <= 0
			)
		ORDER BY db_updated_at DESC, video_id ASC`
	args := []any{
		videoSourceKindYouTubeSubscription,
		videoYoutubeLibraryRootRelative + "/%",
		"%youtube.com/%",
		"%youtu.be/%",
	}
	if limit > 0 {
		query += " LIMIT ?"
		args = append(args, limit)
	}
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var videoID string
		if err := rows.Scan(&videoID); err != nil {
			return nil, err
		}
		ids = append(ids, videoID)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return ids, nil
}

func needsTransientYouTubeMetadata(info videoInfo, sourceURL string) bool {
	if !looksLikeYouTubeSourceURL(firstNonBlank(sourceURL, info.SourceURL)) && !isLikelyYouTubeVideoID(info.ID) {
		return false
	}
	return weakVideoTitle(info) ||
		info.Duration <= 0 ||
		strings.TrimSpace(info.Uploader) == "" ||
		strings.TrimSpace(info.UploadDate) == "" ||
		strings.TrimSpace(info.PublishedAt) == ""
}

func weakVideoTitle(info videoInfo) bool {
	title := strings.TrimSpace(info.Title)
	id := strings.TrimSpace(info.ID)
	if title == "" {
		return true
	}
	return id != "" && strings.EqualFold(title, id)
}

func coreVideoMetadataChanged(before videoInfo, after videoInfo) bool {
	return strings.TrimSpace(before.Title) != strings.TrimSpace(after.Title) ||
		strings.TrimSpace(before.Uploader) != strings.TrimSpace(after.Uploader) ||
		strings.TrimSpace(before.Description) != strings.TrimSpace(after.Description) ||
		before.Duration != after.Duration ||
		strings.TrimSpace(before.UploadDate) != strings.TrimSpace(after.UploadDate) ||
		strings.TrimSpace(before.PublishedAt) != strings.TrimSpace(after.PublishedAt) ||
		strings.TrimSpace(before.SourceTitle) != strings.TrimSpace(after.SourceTitle)
}

func youtubeVideoMetadataLookupURL(videoID string, sourceURL string) string {
	sourceURL = strings.TrimSpace(sourceURL)
	if isYouTubeVideoURL(sourceURL) {
		return sourceURL
	}
	videoID = strings.TrimSpace(videoID)
	if isLikelyYouTubeVideoID(videoID) {
		return "https://www.youtube.com/watch?v=" + videoID
	}
	return ""
}

func roundedPositiveSeconds(value float64) int64 {
	if value <= 0 || math.IsNaN(value) || math.IsInf(value, 0) {
		return 0
	}
	seconds := int64(math.Round(value))
	if seconds <= 0 {
		return 1
	}
	return seconds
}

func ytDlpMetadataLookupTimeout() time.Duration {
	value := strings.TrimSpace(os.Getenv("FOCUSLEARNING_YTDLP_METADATA_TIMEOUT"))
	if value == "" {
		return 90 * time.Second
	}
	duration, err := time.ParseDuration(value)
	if err != nil || duration <= 0 {
		return 90 * time.Second
	}
	return duration
}

func weakYouTubeMetadataRepairLimit() int {
	value := strings.TrimSpace(os.Getenv("FOCUSLOCK_YOUTUBE_METADATA_REPAIR_LIMIT"))
	if value == "" {
		return defaultWeakYouTubeMetadataRepairLimit
	}
	limit, err := strconv.Atoi(value)
	if err != nil || limit < 0 {
		return defaultWeakYouTubeMetadataRepairLimit
	}
	return limit
}
