package main

import (
	"bufio"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	videoPlaybackStatusDirectOK        = "direct_ok"
	videoPlaybackStatusDirectFailed    = "direct_failed"
	videoPlaybackStatusTranscodeQueued = "transcode_queued"
	videoPlaybackStatusTranscoding     = "transcoding"
	videoPlaybackStatusPlayableReady   = "playable_ready"
	videoPlaybackStatusTranscodeFailed = "transcode_failed"

	videoAssetKindOriginal = "original"
	videoAssetKindPlayable = "playable"

	defaultVideoTranscodeTargetProfile = "mp4_h264_aac_1080p"
)

type videoPlaybackFailureRequest struct {
	Context         string `json:"context"`
	FailedAssetKind string `json:"failedAssetKind"`
	ErrorCode       string `json:"errorCode"`
	ErrorMessage    string `json:"errorMessage"`
	TargetProfile   string `json:"targetProfile"`
	DeviceModel     string `json:"deviceModel"`
	AndroidVersion  string `json:"androidVersion"`
}

type videoTranscodeRequest struct {
	VideoID       string
	InputURL      string
	OutputPath    string
	TargetProfile string
	Duration      int64
}

type videoTranscodeProgress struct {
	Percent               int
	EncodedSeconds        float64
	Speed                 float64
	EstimatedReadySeconds int64
}

type videoTranscodeJob struct {
	ID                    string
	VideoID               string
	TargetProfile         string
	Status                string
	Progress              int
	EstimatedReadySeconds int64
	StartedAt             time.Time
	UpdatedAt             time.Time
}

var (
	videoTranscodeRunner = runFFmpegVideoTranscode

	videoTranscodeMu   sync.Mutex
	videoTranscodeJobs = map[string]*videoTranscodeJob{}
)

func handleVideoPlaybackFailure(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/api/videos/")
	id = strings.TrimSuffix(id, "/playback-failure")
	id = strings.Trim(id, "/")
	if decodedID, err := url.PathUnescape(id); err == nil {
		id = decodedID
	}
	if strings.TrimSpace(id) == "" {
		sendJSON(w, http.StatusBadRequest, map[string]string{"error": "missing video id"})
		return
	}
	var req videoPlaybackFailureRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		sendJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	if !isPlaybackDecodeFailure(req.ErrorCode, req.ErrorMessage) {
		sendJSON(w, http.StatusBadRequest, map[string]string{"error": "playback failure is not a decode failure"})
		return
	}
	info, ok, err := readReadyVideoInfoFromDBByID(id)
	if err != nil {
		sendJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if !ok {
		sendJSON(w, http.StatusNotFound, map[string]string{"error": "video not found"})
		return
	}
	updated, err := ensureVideoTranscodeJob(r.Context(), info, req.TargetProfile, req)
	if err != nil {
		sendJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	sendJSON(w, http.StatusOK, withVideoLibraryMetadata(decorateVideoTranscodeRuntime(updated)))
}

func handleVideoTranscodeStatus(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/api/videos/")
	id = strings.TrimSuffix(id, "/transcode-status")
	id = strings.Trim(id, "/")
	if decodedID, err := url.PathUnescape(id); err == nil {
		id = decodedID
	}
	info, ok, err := readReadyVideoInfoFromDBByID(id)
	if err != nil {
		sendJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if !ok {
		sendJSON(w, http.StatusNotFound, map[string]string{"error": "video not found"})
		return
	}
	info = decorateVideoTranscodeRuntime(info)
	sendJSON(w, http.StatusOK, map[string]any{
		"id":                     info.ID,
		"playbackStatus":         info.PlaybackStatus,
		"assetKind":              info.AssetKind,
		"transcodeJobId":         info.TranscodeJobID,
		"transcodeTargetProfile": info.TranscodeTargetProfile,
		"transcodeProgress":      info.TranscodeProgress,
		"estimatedReadySeconds":  info.EstimatedReadySeconds,
		"transcodeError":         info.TranscodeError,
	})
}

func isPlaybackDecodeFailure(errorCode string, message string) bool {
	value := strings.ToUpper(strings.TrimSpace(errorCode + " " + message))
	if value == "" {
		return false
	}
	return strings.Contains(value, "DECOD") ||
		strings.Contains(value, "FORMAT_UNSUPPORTED") ||
		strings.Contains(value, "DECODER_INIT") ||
		strings.Contains(value, "AUDIO_TRACK_INIT")
}

func ensureVideoTranscodeJob(ctx context.Context, info videoInfo, targetProfile string, failure videoPlaybackFailureRequest) (videoInfo, error) {
	_ = ctx
	targetProfile = canonicalVideoTranscodeTargetProfile(targetProfile)
	info = normalizeVideoPlaybackFields(info)
	if info.PlaybackStatus == videoPlaybackStatusPlayableReady && strings.TrimSpace(info.PlayableVideoURL) != "" {
		return info, nil
	}
	originalRelative, err := originalVideoRelativePath(info)
	if err != nil {
		return videoInfo{}, err
	}
	jobID := videoTranscodeJobID(info.ID, originalRelative, targetProfile)
	now := time.Now().Format(time.RFC3339)

	videoTranscodeMu.Lock()
	if job, ok := videoTranscodeJobs[jobID]; ok {
		info.PlaybackStatus = job.Status
		info.AssetKind = videoAssetKindOriginal
		info.TranscodeJobID = job.ID
		info.TranscodeTargetProfile = job.TargetProfile
		info.TranscodeProgress = job.Progress
		info.EstimatedReadySeconds = job.EstimatedReadySeconds
		videoTranscodeMu.Unlock()
		_ = updateVideoTranscodeProgressInDB(info.ID, job.Status, job.ID, job.TargetProfile, job.Progress, job.EstimatedReadySeconds, "")
		return info, nil
	}
	job := &videoTranscodeJob{
		ID:                    jobID,
		VideoID:               info.ID,
		TargetProfile:         targetProfile,
		Status:                videoPlaybackStatusTranscoding,
		EstimatedReadySeconds: initialTranscodeEstimateSeconds(info),
		StartedAt:             time.Now(),
		UpdatedAt:             time.Now(),
	}
	videoTranscodeJobs[jobID] = job
	videoTranscodeMu.Unlock()

	if err := markVideoTranscodingInDB(info, job, now); err != nil {
		return videoInfo{}, err
	}
	log.Printf("[YOUTUBE][TRANSCODE] queued id=%s job=%s target=%s code=%s device=%s", info.ID, jobID, targetProfile, failure.ErrorCode, failure.DeviceModel)
	go runVideoTranscodeJob(jobID, originalRelative)

	latest, ok, err := readReadyVideoInfoFromDBByID(info.ID)
	if err != nil || !ok {
		return info, err
	}
	return latest, nil
}

func normalizeVideoPlaybackFields(info videoInfo) videoInfo {
	if strings.TrimSpace(info.AssetKind) == "" {
		info.AssetKind = videoAssetKindOriginal
	}
	if strings.TrimSpace(info.OriginalVideoURL) == "" {
		info.OriginalVideoURL = firstNonBlank(strings.TrimSpace(info.VideoURL), strings.TrimSpace(info.RelativePath))
	}
	return info
}

func decorateVideoTranscodeRuntime(info videoInfo) videoInfo {
	info = normalizeVideoPlaybackFields(info)
	videoTranscodeMu.Lock()
	defer videoTranscodeMu.Unlock()
	if info.TranscodeJobID == "" {
		return info
	}
	job, ok := videoTranscodeJobs[info.TranscodeJobID]
	if !ok {
		return info
	}
	info.PlaybackStatus = job.Status
	info.TranscodeProgress = job.Progress
	info.EstimatedReadySeconds = job.EstimatedReadySeconds
	info.TranscodeTargetProfile = job.TargetProfile
	return info
}

func videoShouldHoldOriginalDirectURL(info videoInfo) bool {
	status := strings.TrimSpace(info.PlaybackStatus)
	if strings.TrimSpace(info.PlayableVideoURL) != "" && status == videoPlaybackStatusPlayableReady {
		return false
	}
	return status == videoPlaybackStatusTranscodeQueued || status == videoPlaybackStatusTranscoding
}

func canonicalVideoTranscodeTargetProfile(profile string) string {
	switch strings.TrimSpace(profile) {
	case defaultVideoTranscodeTargetProfile:
		return defaultVideoTranscodeTargetProfile
	default:
		return defaultVideoTranscodeTargetProfile
	}
}

func originalVideoRelativePath(info videoInfo) (string, error) {
	candidates := []string{
		strings.TrimSpace(info.OriginalVideoURL),
		strings.TrimSpace(info.RelativePath),
	}
	if strings.TrimSpace(info.AssetKind) != videoAssetKindPlayable {
		candidates = append(candidates, strings.TrimSpace(info.VideoURL))
	}
	candidates = append(candidates, info.VideoURLCandidates...)
	for _, candidate := range uniqueNonBlank(candidates) {
		if relative := alistVideoRelativePathFromURL(candidate); isConcreteVideoRelativePath(relative) {
			if strings.Contains(relative, "/playable/") {
				continue
			}
			return relative, nil
		}
		cleaned := cleanAListRelativePath(candidate)
		if isConcreteVideoRelativePath(cleaned) && !strings.Contains(cleaned, "/playable/") {
			return cleaned, nil
		}
	}
	return "", fmt.Errorf("missing original video relative path id=%s", info.ID)
}

func playableVideoRelativePath(originalRelative string, targetProfile string) string {
	dir := filepath.ToSlash(filepath.Dir(cleanAListRelativePath(originalRelative)))
	fileStem := strings.TrimPrefix(canonicalVideoTranscodeTargetProfile(targetProfile), "mp4_")
	file := strings.TrimSuffix(fileStem, ".mp4") + ".mp4"
	// 转码后的 mp4 和原始 mkv、vtt、jpg 在同一级目录，
	// 确保 strictAListResourceRelativePathCandidates 目录匹配检查通过。
	return joinAListRelative(dir, file)
}

func videoTranscodeJobID(videoID string, originalRelative string, targetProfile string) string {
	h := sha1.Sum([]byte(videoID + "\n" + originalRelative + "\n" + targetProfile))
	return "transcode-" + hex.EncodeToString(h[:8])
}

func initialTranscodeEstimateSeconds(info videoInfo) int64 {
	if info.Duration > 0 {
		return maxInt64(60, info.Duration)
	}
	return 15 * 60
}

func runVideoTranscodeJob(jobID string, originalRelative string) {
	ctx := context.Background()
	videoTranscodeMu.Lock()
	job := videoTranscodeJobs[jobID]
	videoTranscodeMu.Unlock()
	if job == nil {
		return
	}
	info, ok, err := readReadyVideoInfoFromDBByID(job.VideoID)
	if err != nil || !ok {
		markVideoTranscodeFailed(jobID, job.VideoID, fmt.Errorf("video not found: %w", err))
		return
	}
	inputURL, _, err := alistRawURLForRelativeFresh(ctx, originalRelative)
	if err != nil {
		markVideoTranscodeFailed(jobID, job.VideoID, err)
		return
	}
	if webDAVURL, webDAVErr := alistWebDAVURLForRelative(originalRelative); webDAVErr == nil {
		inputURL = webDAVURL
		log.Printf("[YOUTUBE][TRANSCODE] using webdav media input id=%s job=%s relative=%s url=%s", job.VideoID, jobID, originalRelative, summarizeVideoURLForLog(inputURL))
	} else {
		log.Printf("[YOUTUBE][TRANSCODE] webdav media input unavailable id=%s job=%s relative=%s err=%v", job.VideoID, jobID, originalRelative, webDAVErr)
	}
	playableRelative := playableVideoRelativePath(originalRelative, job.TargetProfile)
	outputDir := filepath.Join(runtimeDir, "video_transcode")
	if err := os.MkdirAll(outputDir, 0o755); err != nil {
		markVideoTranscodeFailed(jobID, job.VideoID, err)
		return
	}
	outputPath := filepath.Join(outputDir, jobID+".mp4")
	_ = os.Remove(outputPath)
	req := videoTranscodeRequest{
		VideoID:       job.VideoID,
		InputURL:      inputURL,
		OutputPath:    outputPath,
		TargetProfile: job.TargetProfile,
		Duration:      info.Duration,
	}
	err = videoTranscodeRunner(ctx, req, func(progress videoTranscodeProgress) {
		updateVideoTranscodeJobProgress(jobID, progress)
	})
	if err != nil {
		markVideoTranscodeFailed(jobID, job.VideoID, err)
		return
	}
	if err := alistUploadFile(ctx, outputPath, playableRelative); err != nil {
		markVideoTranscodeFailed(jobID, job.VideoID, err)
		return
	}
	if err := markVideoTranscodeReadyInDB(info, originalRelative, playableRelative, jobID, job.TargetProfile, outputPath); err != nil {
		markVideoTranscodeFailed(jobID, job.VideoID, err)
		return
	}
	videoTranscodeMu.Lock()
	job.Status = videoPlaybackStatusPlayableReady
	job.Progress = 100
	job.EstimatedReadySeconds = 0
	job.UpdatedAt = time.Now()
	delete(videoTranscodeJobs, jobID)
	videoTranscodeMu.Unlock()
	_ = os.Remove(outputPath)
	log.Printf("[YOUTUBE][TRANSCODE] ready id=%s job=%s playable=%s", job.VideoID, jobID, playableRelative)
}

func runFFmpegVideoTranscode(ctx context.Context, req videoTranscodeRequest, progress func(videoTranscodeProgress)) error {
	ffmpeg, err := resolveFFmpegBinary()
	if err != nil {
		return err
	}
	args := []string{
		"-y",
		"-hide_banner",
		"-nostats",
	}
	args = append(args, ffmpegInputArgs(req.InputURL)...)
	args = append(args,
		"-map", "0:v:0",
		"-map", "0:a:0?",
		"-vf", "scale='min(1920,iw)':-2,format=yuv420p",
		"-c:v", "libx264",
		"-preset", "veryfast",
		"-crf", "23",
		"-c:a", "aac",
		"-b:a", "160k",
		"-movflags", "+faststart",
		"-progress", "pipe:1",
		req.OutputPath,
	)
	cmd := exec.CommandContext(ctx, ffmpeg, args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	var stderrText strings.Builder
	stderrDone := make(chan struct{})
	go func() {
		defer close(stderrDone)
		scanner := bufio.NewScanner(stderr)
		for scanner.Scan() {
			if stderrText.Len() < 8192 {
				stderrText.WriteString(scanner.Text())
				stderrText.WriteByte('\n')
			}
		}
	}()
	scanFFmpegTranscodeProgress(stdout, req.Duration, progress)
	err = cmd.Wait()
	<-stderrDone
	if err != nil {
		return fmt.Errorf("ffmpeg transcode failed: %w %s", err, summarizeText(stderrText.String(), 1000))
	}
	if info, err := os.Stat(req.OutputPath); err != nil {
		return err
	} else if info.Size() <= 0 {
		return fmt.Errorf("ffmpeg transcode produced empty output")
	}
	return nil
}

func scanFFmpegTranscodeProgress(stdout interface {
	Read([]byte) (int, error)
}, duration int64, progress func(videoTranscodeProgress)) {
	scanner := bufio.NewScanner(stdout)
	current := map[string]string{}
	for scanner.Scan() {
		key, value, ok := strings.Cut(scanner.Text(), "=")
		if !ok {
			continue
		}
		current[key] = value
		if key == "progress" {
			progress(ffmpegProgressFromMap(current, duration))
			current = map[string]string{}
		}
	}
}

func ffmpegProgressFromMap(values map[string]string, duration int64) videoTranscodeProgress {
	outTimeMs, _ := strconv.ParseInt(strings.TrimSpace(values["out_time_ms"]), 10, 64)
	speedText := strings.TrimSuffix(strings.TrimSpace(values["speed"]), "x")
	speed, _ := strconv.ParseFloat(speedText, 64)
	encodedSeconds := float64(outTimeMs) / 1_000_000
	percent := 0
	var eta int64
	if duration > 0 && encodedSeconds > 0 {
		percent = int((encodedSeconds / float64(duration)) * 100)
		if speed > 0 {
			eta = int64((float64(duration) - encodedSeconds) / speed)
		}
	}
	return videoTranscodeProgress{
		Percent:               clampVideoPercent(percent),
		EncodedSeconds:        encodedSeconds,
		Speed:                 speed,
		EstimatedReadySeconds: maxInt64(0, eta),
	}
}

func updateVideoTranscodeJobProgress(jobID string, progress videoTranscodeProgress) {
	videoTranscodeMu.Lock()
	job := videoTranscodeJobs[jobID]
	if job == nil {
		videoTranscodeMu.Unlock()
		return
	}
	if progress.Percent > job.Progress {
		job.Progress = progress.Percent
	}
	if progress.EstimatedReadySeconds > 0 {
		job.EstimatedReadySeconds = progress.EstimatedReadySeconds
	}
	job.UpdatedAt = time.Now()
	status := job.Status
	videoID := job.VideoID
	target := job.TargetProfile
	jobProgress := job.Progress
	eta := job.EstimatedReadySeconds
	videoTranscodeMu.Unlock()
	_ = updateVideoTranscodeProgressInDB(videoID, status, jobID, target, jobProgress, eta, "")
}

func markVideoTranscodeFailed(jobID string, videoID string, err error) {
	message := ""
	if err != nil {
		message = err.Error()
	}
	target := defaultVideoTranscodeTargetProfile
	videoTranscodeMu.Lock()
	if job := videoTranscodeJobs[jobID]; job != nil {
		job.Status = videoPlaybackStatusTranscodeFailed
		job.EstimatedReadySeconds = 0
		job.UpdatedAt = time.Now()
		target = job.TargetProfile
	}
	delete(videoTranscodeJobs, jobID)
	videoTranscodeMu.Unlock()
	_ = updateVideoTranscodeProgressInDB(videoID, videoPlaybackStatusTranscodeFailed, jobID, target, 0, 0, message)
	log.Printf("[YOUTUBE][TRANSCODE] failed id=%s job=%s err=%v", videoID, jobID, err)
}

func markVideoTranscodingInDB(info videoInfo, job *videoTranscodeJob, now string) error {
	originalURL := firstNonBlank(strings.TrimSpace(info.OriginalVideoURL), strings.TrimSpace(info.VideoURL))
	db, err := openVideoSourceDB()
	if err != nil {
		return err
	}
	defer db.Close()
	_, err = db.Exec(`
		UPDATE videos
		SET original_video_url = COALESCE(NULLIF(original_video_url, ''), ?),
			playback_status = ?,
			asset_kind = ?,
			transcode_job_id = ?,
			transcode_target_profile = ?,
			transcode_progress = ?,
			transcode_estimated_ready_seconds = ?,
			transcode_error = '',
			transcode_updated_at = ?,
			db_updated_at = ?
		WHERE video_id = ? AND deleted_at = ''`,
		originalURL,
		videoPlaybackStatusTranscoding,
		videoAssetKindOriginal,
		job.ID,
		job.TargetProfile,
		job.Progress,
		job.EstimatedReadySeconds,
		now,
		now,
		info.ID,
	)
	if err == nil {
		scheduleVideoDatabaseAListSync("video transcode started")
	}
	return err
}

func updateVideoTranscodeProgressInDB(videoID string, status string, jobID string, target string, progress int, eta int64, errorText string) error {
	db, err := openVideoSourceDB()
	if err != nil {
		return err
	}
	defer db.Close()
	now := time.Now().Format(time.RFC3339)
	_, err = db.Exec(`
		UPDATE videos
		SET playback_status = ?,
			transcode_job_id = ?,
			transcode_target_profile = ?,
			transcode_progress = ?,
			transcode_estimated_ready_seconds = ?,
			transcode_error = ?,
			transcode_updated_at = ?,
			db_updated_at = ?
		WHERE video_id = ? AND deleted_at = ''`,
		status,
		jobID,
		target,
		clampVideoPercent(progress),
		maxInt64(0, eta),
		strings.TrimSpace(errorText),
		now,
		now,
		videoID,
	)
	return err
}

func markVideoTranscodeReadyInDB(info videoInfo, originalRelative string, playableRelative string, jobID string, targetProfile string, outputPath string) error {
	playableURL := playableRelative
	originalURL := firstNonBlank(strings.TrimSpace(info.OriginalVideoURL), originalRelative)
	size := info.Size
	if stat, err := os.Stat(outputPath); err == nil && stat.Size() > 0 {
		size = stat.Size()
	}
	db, err := openVideoSourceDB()
	if err != nil {
		return err
	}
	defer db.Close()
	now := time.Now().Format(time.RFC3339)
	_, err = db.Exec(`
		UPDATE videos
		SET video_url = ?,
			video_candidates_json = ?,
			direct_video_candidates_json = '[]',
			direct_video_expires_at = '',
			original_video_url = ?,
			playable_video_url = ?,
			playback_status = ?,
			asset_kind = ?,
			transcode_job_id = ?,
			transcode_target_profile = ?,
			transcode_progress = 100,
			transcode_estimated_ready_seconds = 0,
			transcode_error = '',
			transcode_updated_at = ?,
			size = ?,
			updated_at = ?,
			db_updated_at = ?
		WHERE video_id = ? AND deleted_at = ''`,
		playableURL,
		encodeJSONValue([]string{playableURL}),
		originalURL,
		playableURL,
		videoPlaybackStatusPlayableReady,
		videoAssetKindPlayable,
		jobID,
		targetProfile,
		now,
		size,
		now,
		now,
		info.ID,
	)
	if err == nil {
		scheduleVideoDatabaseAListSync("video transcode ready")
	}
	return err
}

func resetVideoTranscodeQueueForTest() {
	videoTranscodeMu.Lock()
	defer videoTranscodeMu.Unlock()
	videoTranscodeJobs = map[string]*videoTranscodeJob{}
}

func clampVideoPercent(value int) int {
	if value < 0 {
		return 0
	}
	if value > 100 {
		return 100
	}
	return value
}
