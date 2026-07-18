package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	alistPreMediaRootRelative         = videoIncoming115RootRelative
	alistLegacyPreMediaRootRelative   = videoLegacyPreMediaRootRelative
	alistOtherVideoRootRelative       = videoArchive115RootRelative
	oneOneFiveAssetRepairQueueFile    = "115_asset_repair_queue.txt"
	oneOneFiveSubtitleRepairStateFile = "115_subtitle_repair_state.json"
)

var (
	parentheticalYearPattern                 = regexp.MustCompile(`\s*[\(\[（【]\s*(?:19|20)\d{2}\s*[\)\]）】]\s*`)
	seasonSuffixPattern                      = regexp.MustCompile(`(?i)(?:^|[\s._-])s(?:eason)?\s*0*([0-9]{1,2})\s*$`)
	chineseSeasonPattern                     = regexp.MustCompile(`第\s*([0-9一二三四五六七八九十]{1,3})\s*季\s*$`)
	preMediaSxxEyyPattern                    = regexp.MustCompile(`(?i)(?:^|[\s._\-\[\(])s(?:eason)?\s*0*[0-9]{1,2}\s*[\s._-]*e(?:p(?:isode)?)?\s*0*([0-9]{1,3})(?:$|[\s._\-\]\)])`)
	preMediaEpisodePattern                   = regexp.MustCompile(`(?i)(?:^|[\s._\-\[\(])(?:ep(?:isode)?|e)\s*0*([0-9]{1,3})(?:$|[\s._\-\]\)])`)
	preMediaChineseEpPattern                 = regexp.MustCompile(`第\s*([0-9一二三四五六七八九十]{1,3})\s*[集话話]`)
	listAListRelative                        = alistListRelative
	listAListRelativeFresh                   = alistListRelativeFresh
	processPreMediaSeriesRun                 = processAListPreMediaSeriesFromRoot
	collectArtifactPathsRun                  = collectOneOneFiveArtifactRelativeSet
	extractEmbeddedSubtitleRun               = extractEmbeddedSubtitle
	generateAListASRSubtitleRun              = generateAListASRSubtitle
	rebuildSidecarTimelineSubtitleWithASRRun = rebuildSidecarTimelineSubtitleWithASR
	processPreMediaSkipExisting              = false
)

type alistPreMediaVideo struct {
	SeriesName     string
	LanguageHint   string
	SourceRelative string
	Name           string
	Size           int64
}

type alistEpisodeTarget struct {
	SeriesName         string
	SeriesSlug         string
	EpisodeNumber      int
	EpisodeID          string
	VideoRelative      string
	VideoSize          int64
	SourceLanguageHint string
}

type alistEpisodeAssets struct {
	Duration          int64
	SourceLanguage    string
	ThumbnailRelative string
	SubtitleRelative  string
	SubtitleLanguage  string
	SubtitleFormat    string
	SubtitleSource    string
}

type alistAssetRepairSummary struct {
	Total    int
	Updated  int
	Failed   int
	Failures []string
}

type oneOneFiveExistingSubtitleRegistrationSummary struct {
	Total    int
	Updated  int
	Skipped  int
	Failed   int
	Failures []string
}

type oneOneFiveSubtitleRepairOptions struct {
	QueuePath            string
	Language             string
	ASROnly              bool
	SidecarTimelineAgent bool
	MarkNotReadyFirst    bool
	DryRun               bool
}

type oneOneFiveSubtitleRepairRow struct {
	Info        videoInfo
	ReadyState  string
	HasSubtitle bool
}

type oneOneFiveSubtitleRepairSummary struct {
	Total    int
	Updated  int
	Failed   int
	Failures []string
}

type oneOneFiveArtifactReconcileSummary struct {
	Total             int
	Updated           int
	Deleted           int
	MissingThumbnails int
	MissingSubtitles  int
	Failed            int
	Failures          []string
}

type oneOneFiveSubtitleRepairState struct {
	StartedAt string   `json:"startedAt"`
	UpdatedAt string   `json:"updatedAt"`
	QueuePath string   `json:"queuePath"`
	Language  string   `json:"language"`
	Total     int      `json:"total"`
	Updated   int      `json:"updated"`
	Failed    int      `json:"failed"`
	CurrentID string   `json:"currentId"`
	Failures  []string `json:"failures"`
	Done      bool     `json:"done"`
}

type alistEpisodeSidecarSubtitleCandidate struct {
	Relative string
	Name     string
	Format   string
	Size     int64
	Score    int
}

type oneOneFiveAssetRepairQueueConfig struct {
	Entries     []string
	IncludeRest bool
	Path        string
}

type alistAssetRepairRow struct {
	Info        videoInfo
	NeedsAssets bool
}

func processAListPreMediaDirectories(ctx context.Context) error {
	return processAListPreMediaDirectoriesFromRoots(ctx, defaultAListPreMediaRoots())
}

func defaultAListPreMediaRoots() []string {
	return []string{alistPreMediaRootRelative, alistLegacyPreMediaRootRelative}
}

func processAListPreMediaDirectoriesFromRoots(ctx context.Context, roots []string) error {
	var seriesFailures []string
	var scannedSeries int
	for _, root := range uniqueNonBlank(roots) {
		root = cleanAListRelativePath(root)
		entries, err := listAListRelative(ctx, root)
		if err != nil {
			if isAListNotFoundError(err) {
				continue
			}
			return err
		}
		if aListPreMediaRootContainsVideos(entries) {
			parent, seriesName := splitAListPreMediaSeriesRoot(root)
			if seriesName == "" {
				continue
			}
			scannedSeries++
			if err := processPreMediaSeriesRun(ctx, parent, seriesName); err != nil {
				seriesFailures = append(seriesFailures, fmt.Sprintf("%s/%s: %v", parent, seriesName, err))
				log.Printf("[VIDEO_PREMEDIA][ALIST] series failed root=%s series=%s err=%v", parent, seriesName, err)
			}
			continue
		}
		for _, entry := range entries {
			if !entry.IsDir {
				continue
			}
			if isAListPreMediaIgnoredRootEntry(entry.Name) {
				continue
			}
			if language := preMediaLanguageDirectory(entry.Name); language != "" {
				languageRoot := joinAListRelative(root, entry.Name)
				seriesEntries, err := listAListRelative(ctx, languageRoot)
				if err != nil {
					if isAListNotFoundError(err) {
						continue
					}
					return err
				}
				for _, seriesEntry := range seriesEntries {
					if !seriesEntry.IsDir || isAListPreMediaIgnoredRootEntry(seriesEntry.Name) {
						continue
					}
					scannedSeries++
					if err := processPreMediaSeriesRun(ctx, languageRoot, seriesEntry.Name); err != nil {
						seriesFailures = append(seriesFailures, fmt.Sprintf("%s/%s: %v", languageRoot, seriesEntry.Name, err))
						log.Printf("[VIDEO_PREMEDIA][ALIST] series failed root=%s series=%s language=%s err=%v", languageRoot, seriesEntry.Name, language, err)
					}
				}
				continue
			}
			scannedSeries++
			if err := processPreMediaSeriesRun(ctx, root, entry.Name); err != nil {
				seriesFailures = append(seriesFailures, fmt.Sprintf("%s/%s: %v", root, entry.Name, err))
				log.Printf("[VIDEO_PREMEDIA][ALIST] series failed root=%s series=%s err=%v", root, entry.Name, err)
			}
		}
	}
	if len(seriesFailures) > 0 {
		return fmt.Errorf("process 115 preMedia completed with %d series failures after scanning %d series: %s", len(seriesFailures), scannedSeries, summarizeText(strings.Join(seriesFailures, " | "), 1600))
	}
	return nil
}

func aListPreMediaRootContainsVideos(entries []alistListEntry) bool {
	for _, entry := range entries {
		if !entry.IsDir && isVideoFileName(entry.Name) {
			return true
		}
	}
	return false
}

func splitAListPreMediaSeriesRoot(root string) (string, string) {
	root = cleanAListRelativePath(root)
	if root == "" || root == "." || root == "/" {
		return "", ""
	}
	parent := cleanAListRelativePath(filepath.ToSlash(filepath.Dir(root)))
	if parent == "." {
		parent = ""
	}
	return parent, filepath.Base(root)
}

func processAListPreMediaSeries(ctx context.Context, seriesName string) error {
	return processAListPreMediaSeriesFromRoot(ctx, alistPreMediaRootRelative, seriesName)
}

func processAListPreMediaSeriesFromRoot(ctx context.Context, rootRelative string, seriesName string) error {
	seriesName = strings.TrimSpace(seriesName)
	if seriesName == "" {
		return nil
	}
	videos, err := collectAListPreMediaVideosFromRoot(ctx, rootRelative, seriesName)
	if err != nil {
		return err
	}
	if len(videos) == 0 {
		return nil
	}
	seriesKey := firstNonBlank(strings.TrimSpace(seriesName), shortHash(rootRelative))
	runID := newVideoProcessingRunID("premedia-" + shortHash(rootRelative+"/"+seriesKey))
	for _, video := range videos {
		episodeNumber := preMediaEpisodeNumber(video.Name, 0)
		target, err := buildAListPreMediaTarget(seriesName, seriesName, episodeNumber, video)
		if err != nil {
			return err
		}
		shouldProcess, err := shouldProcessAListPreMediaTarget(ctx, seriesName, video, target)
		if err != nil {
			return err
		}
		if !shouldProcess {
			continue
		}
		if err := processAListPreMediaVideoAtomically(ctx, runID, video, target); err != nil {
			return err
		}
		log.Printf("[VIDEO_PREMEDIA][ALIST] processed episode series=%s id=%s source=%s", seriesName, target.EpisodeID, video.SourceRelative)
	}
	return nil
}

func collectAListPreMediaVideos(ctx context.Context, seriesName string) ([]alistPreMediaVideo, error) {
	return collectAListPreMediaVideosFromRoot(ctx, alistPreMediaRootRelative, seriesName)
}

func collectAListPreMediaVideosFromRoot(ctx context.Context, rootRelative string, seriesName string) ([]alistPreMediaVideo, error) {
	root := joinAListRelative(rootRelative, seriesName)
	languageHint := preMediaLanguageHintFromRoot(rootRelative)
	result := []alistPreMediaVideo{}
	var walk func(string) error
	walk = func(relative string) error {
		entries, err := listAListRelative(ctx, relative)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			child := joinAListRelative(relative, entry.Name)
			if entry.IsDir {
				if err := walk(child); err != nil {
					return err
				}
				continue
			}
			if !isVideoFileName(entry.Name) {
				continue
			}
			result = append(result, alistPreMediaVideo{
				SeriesName:     seriesName,
				LanguageHint:   languageHint,
				SourceRelative: child,
				Name:           entry.Name,
				Size:           entry.Size,
			})
		}
		return nil
	}
	if err := walk(root); err != nil {
		return nil, err
	}
	return result, nil
}

func standardizeAListPreMediaVideo(ctx context.Context, seriesName string, seriesSlug string, episodeNumber int, source alistPreMediaVideo) (alistEpisodeTarget, bool, error) {
	target, err := buildAListPreMediaTarget(seriesName, seriesSlug, episodeNumber, source)
	if err != nil {
		return alistEpisodeTarget{}, false, err
	}
	shouldProcess, err := shouldProcessAListPreMediaTarget(ctx, seriesName, source, target)
	if err != nil || !shouldProcess {
		return target, shouldProcess, err
	}
	if cleanAListRelativePath(source.SourceRelative) != cleanAListRelativePath(target.VideoRelative) {
		if _, _, err := alistRawURLForRelative(ctx, target.VideoRelative); err == nil {
			if err := alistDeleteRelative(ctx, target.VideoRelative); err != nil {
				return alistEpisodeTarget{}, false, err
			}
		} else if !isAListNotFoundError(err) {
			return alistEpisodeTarget{}, false, err
		}
		if err := alistMoveRelative(ctx, source.SourceRelative, target.VideoRelative); err != nil {
			return alistEpisodeTarget{}, false, err
		}
	}
	if _, info, err := alistRawURLForRelative(ctx, target.VideoRelative); err != nil {
		return alistEpisodeTarget{}, false, fmt.Errorf("standardized video verification failed path=%s: %w", target.VideoRelative, err)
	} else if source.Size > 0 && info.Size != source.Size {
		return alistEpisodeTarget{}, false, fmt.Errorf("standardized video size mismatch path=%s got=%d want=%d", target.VideoRelative, info.Size, source.Size)
	}
	return target, true, nil
}

func buildAListPreMediaTarget(seriesName string, seriesSlug string, episodeNumber int, source alistPreMediaVideo) (alistEpisodeTarget, error) {
	archiveRelative := aListPreMediaSourceArchiveRelative(source)
	ext := filepath.Ext(archiveRelative)
	if ext == "" {
		return alistEpisodeTarget{}, fmt.Errorf("source video has no extension path=%s", source.SourceRelative)
	}
	videoRelative := joinAListRelative(alistOtherVideoRootRelative, archiveRelative)
	episodeID := "archive115-" + shortHash(videoRelative)
	if strings.TrimSpace(seriesSlug) == "" {
		seriesSlug = seriesName
	}
	return alistEpisodeTarget{
		SeriesName:         seriesName,
		SeriesSlug:         firstNonBlank(strings.TrimSpace(seriesName), strings.TrimSpace(seriesSlug)),
		EpisodeNumber:      episodeNumber,
		EpisodeID:          episodeID,
		VideoRelative:      videoRelative,
		VideoSize:          source.Size,
		SourceLanguageHint: normalizeSubtitleLanguage(source.LanguageHint),
	}, nil
}

func aListPreMediaSourceArchiveRelative(source alistPreMediaVideo) string {
	sourceRelative := cleanAListRelativePath(source.SourceRelative)
	seriesName := strings.Trim(strings.TrimSpace(source.SeriesName), "/")
	if sourceRelative == "" {
		return cleanAListRelativePath(joinAListRelative(seriesName, source.Name))
	}
	if seriesName == "" {
		return sourceRelative
	}
	parts := strings.Split(sourceRelative, "/")
	for index, part := range parts {
		if part == seriesName {
			return cleanAListRelativePath(strings.Join(parts[index:], "/"))
		}
	}
	return cleanAListRelativePath(joinAListRelative(seriesName, filepath.Base(sourceRelative)))
}

func preMediaOriginalEpisodeID(seriesSlug string, sourceName string) string {
	stem := strings.TrimSuffix(filepath.Base(strings.TrimSpace(sourceName)), filepath.Ext(sourceName))
	stem = safeMediaFileStem(stem)
	if stem == "" {
		stem = shortHash(sourceName)
	}
	seriesSlug = strings.Trim(strings.ToLower(strings.TrimSpace(seriesSlug)), "-")
	if seriesSlug == "" {
		return stem
	}
	if strings.HasPrefix(stem, seriesSlug+"-") || stem == seriesSlug {
		return stem
	}
	return strings.Trim(seriesSlug+"-"+stem, "-")
}

func preMediaLanguageHintFromRoot(rootRelative string) string {
	parts := strings.Split(cleanAListRelativePath(rootRelative), "/")
	if len(parts) == 0 {
		return ""
	}
	return preMediaLanguageDirectory(parts[len(parts)-1])
}

func preMediaLanguageDirectory(name string) string {
	if language, ok := explicitSourceLanguageAlias(name); ok {
		return normalizeSubtitleLanguage(language)
	}
	return ""
}

func shouldProcessAListPreMediaTarget(ctx context.Context, seriesName string, source alistPreMediaVideo, target alistEpisodeTarget) (bool, error) {
	if source.SourceRelative == target.VideoRelative {
		return true, nil
	}
	if _, info, err := alistRawURLForRelative(ctx, target.VideoRelative); err == nil {
		reason := "target already exists"
		if source.Size > 0 && info.Size == source.Size {
			reason = "target already exists with same size"
		} else if source.Size > 0 {
			reason = "target already exists with different size"
		}
		log.Printf(
			"[VIDEO_PREMEDIA][ALIST] target replacement planned series=%s episode=%s reason=%s source=%s target=%s targetSize=%d sourceSize=%d skipExisting=%t",
			seriesName,
			target.EpisodeID,
			reason,
			source.SourceRelative,
			target.VideoRelative,
			info.Size,
			source.Size,
			processPreMediaSkipExisting,
		)
		return true, nil
	} else if !isAListNotFoundError(err) {
		return false, fmt.Errorf("target check failed path=%s source=%s: %w", target.VideoRelative, source.SourceRelative, err)
	}
	return true, nil
}

func isAListPreMediaIgnoredRootEntry(name string) bool {
	value := strings.TrimSpace(name)
	return value == "" || strings.HasPrefix(value, ".")
}

func preMediaEpisodeNumber(name string, fallback int) int {
	if episode := explicitPreMediaEpisodeNumber(name); episode > 0 {
		return episode
	}
	if fallback < 1 {
		return 0
	}
	return fallback
}

func explicitPreMediaEpisodeNumber(name string) int {
	for _, pattern := range []*regexp.Regexp{preMediaSxxEyyPattern, preMediaEpisodePattern, preMediaChineseEpPattern} {
		match := pattern.FindStringSubmatch(name)
		if len(match) < 2 {
			continue
		}
		if episode := parseChineseOrArabicNumber(match[1]); episode > 0 {
			return episode
		}
	}
	return 0
}

func isolateAListPreMediaFailedSource(ctx context.Context, seriesName string, source alistPreMediaVideo, target alistEpisodeTarget, reason string) (string, error) {
	seriesPart := safeMediaFileStem(seriesName)
	if seriesPart == "" {
		seriesPart = "series-" + shortHash(seriesName)
	}
	baseName := filepath.Base(strings.TrimSpace(source.Name))
	if baseName == "." || baseName == string(filepath.Separator) || baseName == "" {
		baseName = filepath.Base(source.SourceRelative)
	}
	ext := filepath.Ext(baseName)
	stem := safeMediaFileStem(strings.TrimSuffix(baseName, ext))
	if stem == "" {
		stem = "source"
	}
	fileName := fmt.Sprintf(
		"%s-%s-%s%s",
		time.Now().Format("20060102_150405"),
		shortHash(source.SourceRelative+"\n"+target.VideoRelative+"\n"+reason),
		stem,
		ext,
	)
	failedRelative := joinAListRelative(alistPreMediaRootRelative, ".failed", "premedia", seriesPart, fileName)
	if err := alistMoveRelative(ctx, source.SourceRelative, failedRelative); err != nil {
		return "", err
	}
	return failedRelative, nil
}

type preparedAListEpisodeAssets struct {
	Assets             alistEpisodeAssets
	ThumbnailLocalPath string
	SubtitleLocalPath  string
}

func processAListPreMediaVideoAtomically(ctx context.Context, runID string, source alistPreMediaVideo, target alistEpisodeTarget) error {
	job := newVideoProcessingJob(runID, source, target)
	upsertVideoProcessingJob(job, "prepare", videoJobStatusRunning, nil)
	tempDir, err := os.MkdirTemp("", "focuslock-premedia-job-*")
	if err != nil {
		upsertVideoProcessingJob(job, "prepare", videoJobStatusFailed, err)
		return err
	}
	defer os.RemoveAll(tempDir)

	prepared, err := prepareAListPreMediaEpisodeAssets(ctx, source, target, tempDir)
	if err != nil {
		_ = rollbackVideoProcessingJob(ctx, &job)
		upsertVideoProcessingJob(job, "prepare", videoJobStatusFailed, err)
		return err
	}
	job.ThumbnailRelative = prepared.Assets.ThumbnailRelative
	job.SubtitleRelative = prepared.Assets.SubtitleRelative
	upsertVideoProcessingJob(job, "publish", videoJobStatusRunning, nil)
	if err := publishPreparedAListPreMediaEpisode(ctx, &job, source, target, prepared); err != nil {
		rollbackErr := rollbackVideoProcessingJob(ctx, &job)
		if rollbackErr != nil {
			err = fmt.Errorf("%w; rollback failed: %v", err, rollbackErr)
		}
		upsertVideoProcessingJob(job, "publish", videoJobStatusFailed, err)
		return err
	}
	upsertVideoProcessingJob(job, "ready", videoJobStatusReady, nil)
	return nil
}

func prepareAListPreMediaEpisodeAssets(ctx context.Context, source alistPreMediaVideo, target alistEpisodeTarget, tempDir string) (preparedAListEpisodeAssets, error) {
	started := time.Now()
	_, fileInfo, err := alistRawURLForRelative(ctx, source.SourceRelative)
	if err != nil {
		return preparedAListEpisodeAssets{}, fmt.Errorf("video_direct_url_failed source=%s: %w", source.SourceRelative, err)
	}
	if fileInfo.Size <= 0 {
		return preparedAListEpisodeAssets{}, fmt.Errorf("video_file_empty source=%s", source.SourceRelative)
	}
	if target.VideoSize <= 0 {
		target.VideoSize = fileInfo.Size
	}
	processingURL, err := alistWebDAVURLForRelative(source.SourceRelative)
	if err != nil {
		return preparedAListEpisodeAssets{}, err
	}
	log.Printf("[VIDEO_JOB] run_id=prepare video_id=%s stage=probe source=%s url=%s", target.EpisodeID, source.SourceRelative, summarizeVideoURLForLog(processingURL))
	duration, err := probeVideoDurationSeconds(processingURL)
	if err != nil {
		return preparedAListEpisodeAssets{}, fmt.Errorf("duration_probe_failed source=%s: %w", source.SourceRelative, err)
	}
	durationSeconds := int64(math.Round(duration))
	if durationSeconds <= 0 && duration > 0 {
		durationSeconds = 1
	}
	if durationSeconds <= 0 {
		return preparedAListEpisodeAssets{}, fmt.Errorf("duration_probe_failed source=%s: non-positive duration %.3f", source.SourceRelative, duration)
	}
	mediaInfo, err := probeEmbeddedMediaInfo(processingURL)
	if err != nil {
		return preparedAListEpisodeAssets{}, fmt.Errorf("media_probe_failed source=%s: %w", source.SourceRelative, err)
	}
	sourceLanguage := resolveAListEpisodeSourceLanguage(source, target, mediaInfo)
	if sourceLanguage == "" || sourceLanguage == "und" {
		return preparedAListEpisodeAssets{}, fmt.Errorf("source_language_missing source=%s", source.SourceRelative)
	}
	assetStem := aListEpisodeAssetStem(target)
	thumbnailLocalPath := filepath.Join(tempDir, assetStem+".jpg")
	if err := generateLocalVideoThumbnailWithOptions(processingURL, thumbnailLocalPath, thumbnailGenerationOptions{Force: true, MaxCandidates: 3}); err != nil {
		return preparedAListEpisodeAssets{}, fmt.Errorf("thumbnail_generate_failed id=%s: %w", target.EpisodeID, err)
	}
	subtitleLocalPath, subtitleFormat, subtitleSource, err := prepareAListPreMediaEpisodeSubtitleLocal(ctx, source, target, processingURL, mediaInfo, sourceLanguage, tempDir)
	if err != nil {
		return preparedAListEpisodeAssets{}, err
	}
	baseDir := filepath.ToSlash(filepath.Dir(target.VideoRelative))
	subtitleRelative := ""
	subtitleLanguage := ""
	if subtitleLocalPath != "" && subtitleFormat != "" {
		subtitleRelative = joinAListRelative(baseDir, assetStem+"."+subtitleFormat)
		subtitleLanguage = sourceLanguage
	}
	prepared := preparedAListEpisodeAssets{
		Assets: alistEpisodeAssets{
			Duration:          durationSeconds,
			SourceLanguage:    sourceLanguage,
			ThumbnailRelative: joinAListRelative(baseDir, assetStem+".jpg"),
			SubtitleRelative:  subtitleRelative,
			SubtitleLanguage:  subtitleLanguage,
			SubtitleFormat:    subtitleFormat,
			SubtitleSource:    subtitleSource,
		},
		ThumbnailLocalPath: thumbnailLocalPath,
		SubtitleLocalPath:  subtitleLocalPath,
	}
	log.Printf("[VIDEO_JOB] video_id=%s stage=prepare status=completed durationMs=%d", target.EpisodeID, time.Since(started).Milliseconds())
	return prepared, nil
}

func aListEpisodeAssetStem(target alistEpisodeTarget) string {
	stem := strings.TrimSuffix(filepath.Base(cleanAListRelativePath(target.VideoRelative)), filepath.Ext(target.VideoRelative))
	stem = strings.TrimSpace(stem)
	if stem == "" {
		return target.EpisodeID
	}
	return stem
}

func prepareAListPreMediaEpisodeSubtitleLocal(ctx context.Context, source alistPreMediaVideo, target alistEpisodeTarget, videoURL string, mediaInfo embeddedMediaInfo, sourceLanguage string, tempDir string) (string, string, string, error) {
	sourceDir := filepath.ToSlash(filepath.Dir(source.SourceRelative))
	sidecarCandidates, err := findAListEpisodeSourceSidecarSubtitleCandidates(ctx, source, target, sourceDir)
	if err != nil {
		log.Printf("[VIDEO_PREMEDIA][ALIST] sidecar subtitle prepare failed; fallback to embedded id=%s source=%s err=%v", target.EpisodeID, source.SourceRelative, err)
	}
	subtitleLocalPath, subtitleFormat, _, ok := prepareAListEpisodeDirectSidecarSubtitleLocal(ctx, sidecarCandidates, target, sourceLanguage, tempDir)
	if ok && subtitleLocalPath != "" && subtitleFormat != "" {
		return subtitleLocalPath, subtitleFormat, "sidecar", nil
	}
	subtitleLocalPath, subtitleFormat, subtitleSource, err := extractAListEpisodeEmbeddedSubtitleLocal(target, videoURL, mediaInfo, sourceLanguage, tempDir)
	if err != nil {
		log.Printf("[VIDEO_PREMEDIA][ALIST] embedded subtitle prepare failed; fallback to generated id=%s source=%s lang=%s err=%v", target.EpisodeID, source.SourceRelative, sourceLanguage, err)
	}
	if subtitleLocalPath != "" && subtitleFormat != "" {
		return subtitleLocalPath, subtitleFormat, subtitleSource, nil
	}
	if !generatedSubtitlesEnabled() {
		log.Printf("[VIDEO_PREMEDIA][ALIST] generated subtitle prepare skipped id=%s source=%s reason=disabled", target.EpisodeID, source.SourceRelative)
		return "", "", "", nil
	}
	baseDir := filepath.ToSlash(filepath.Dir(target.VideoRelative))
	if len(sidecarCandidates) > 0 {
		return generateAListSidecarTimelineAgentSubtitleLocal(ctx, target, videoURL, mediaInfo, sourceLanguage, videoInfo{}, sidecarCandidates[0], tempDir, baseDir)
	}
	return generateAListASRSubtitleLocal(target, videoURL, mediaInfo, sourceLanguage, videoInfo{}, tempDir, baseDir)
}

func publishPreparedAListPreMediaEpisode(ctx context.Context, job *videoProcessingJob, source alistPreMediaVideo, target alistEpisodeTarget, prepared preparedAListEpisodeAssets) error {
	if cleanAListRelativePath(source.SourceRelative) != cleanAListRelativePath(target.VideoRelative) {
		if _, _, err := alistRawURLForRelative(ctx, target.VideoRelative); err == nil {
			log.Printf("[VIDEO_PREMEDIA][ALIST] deleting existing target before publish id=%s source=%s target=%s", target.EpisodeID, source.SourceRelative, target.VideoRelative)
			if err := alistDeleteRelative(ctx, target.VideoRelative); err != nil {
				return fmt.Errorf("publish_target_delete_failed path=%s source=%s: %w", target.VideoRelative, source.SourceRelative, err)
			}
			if _, _, verifyErr := alistRawURLForRelative(ctx, target.VideoRelative); verifyErr == nil {
				return fmt.Errorf("publish_target_delete_validation_failed path=%s source=%s", target.VideoRelative, source.SourceRelative)
			} else if !isAListNotFoundError(verifyErr) {
				return fmt.Errorf("publish_target_delete_validation_failed path=%s source=%s: %w", target.VideoRelative, source.SourceRelative, verifyErr)
			}
		} else if !isAListNotFoundError(err) {
			return fmt.Errorf("publish_target_check_failed path=%s source=%s: %w", target.VideoRelative, source.SourceRelative, err)
		}
		if err := alistMoveRelative(ctx, source.SourceRelative, target.VideoRelative); err != nil {
			return fmt.Errorf("publish_video_move_failed source=%s target=%s: %w", source.SourceRelative, target.VideoRelative, err)
		}
		job.MovedToTarget = true
		upsertVideoProcessingJob(*job, "publish", videoJobStatusRunning, nil)
	}
	if _, info, err := alistRawURLForRelative(ctx, target.VideoRelative); err != nil {
		return fmt.Errorf("publish_video_validation_failed path=%s: %w", target.VideoRelative, err)
	} else if source.Size > 0 && info.Size != source.Size {
		return fmt.Errorf("publish_video_size_mismatch path=%s got=%d want=%d", target.VideoRelative, info.Size, source.Size)
	}
	if err := alistUploadFile(ctx, prepared.ThumbnailLocalPath, prepared.Assets.ThumbnailRelative); err != nil {
		return fmt.Errorf("publish_thumbnail_upload_failed id=%s: %w", target.EpisodeID, err)
	}
	job.Published = append(job.Published, prepared.Assets.ThumbnailRelative)
	upsertVideoProcessingJob(*job, "publish", videoJobStatusRunning, nil)
	if strings.TrimSpace(prepared.SubtitleLocalPath) != "" && strings.TrimSpace(prepared.Assets.SubtitleRelative) != "" {
		if err := alistUploadFile(ctx, prepared.SubtitleLocalPath, prepared.Assets.SubtitleRelative); err != nil {
			return fmt.Errorf("publish_subtitle_upload_failed id=%s: %w", target.EpisodeID, err)
		}
		job.Published = append(job.Published, prepared.Assets.SubtitleRelative)
		upsertVideoProcessingJob(*job, "publish", videoJobStatusRunning, nil)
	}
	if _, err := verifyAListNonEmptyRelative(ctx, prepared.Assets.ThumbnailRelative); err != nil {
		return fmt.Errorf("publish_thumbnail_validation_failed id=%s: %w", target.EpisodeID, err)
	}
	if strings.TrimSpace(prepared.Assets.SubtitleRelative) != "" {
		if _, err := verifyAListNonEmptyRelative(ctx, prepared.Assets.SubtitleRelative); err != nil {
			return fmt.Errorf("publish_subtitle_validation_failed id=%s: %w", target.EpisodeID, err)
		}
	}
	info := buildAListEpisodeVideoInfo(target, prepared.Assets, filepath.ToSlash(filepath.Dir(target.VideoRelative)))
	if _, err := registerReadyAListVideo(ctx, info, publishedAListVideoAssets{
		VideoRelative:     target.VideoRelative,
		ThumbnailRelative: prepared.Assets.ThumbnailRelative,
		SubtitleRelative:  prepared.Assets.SubtitleRelative,
		SubtitleLanguage:  prepared.Assets.SubtitleLanguage,
		SubtitleFormat:    prepared.Assets.SubtitleFormat,
		SubtitleSource:    prepared.Assets.SubtitleSource,
	}, []string{info.SourceURL}); err != nil {
		return fmt.Errorf("publish_register_failed id=%s: %w", target.EpisodeID, err)
	}
	return nil
}

func ensureAListEpisodeAssets(ctx context.Context, target alistEpisodeTarget, existing videoInfo) (bool, error) {
	started := time.Now()
	_, fileInfo, err := alistRawURLForRelative(ctx, target.VideoRelative)
	if err != nil {
		return false, fmt.Errorf("video direct url failed path=%s: %w", target.VideoRelative, err)
	}
	if fileInfo.Size <= 0 {
		return false, fmt.Errorf("video file is empty path=%s", target.VideoRelative)
	}
	processingURL, err := alistWebDAVURLForRelative(target.VideoRelative)
	if err != nil {
		return false, err
	}
	log.Printf("[VIDEO_PREMEDIA][ALIST] using webdav media input id=%s path=%s url=%s", target.EpisodeID, target.VideoRelative, summarizeVideoURLForLog(processingURL))
	if target.VideoSize <= 0 {
		target.VideoSize = fileInfo.Size
	}
	probeStarted := time.Now()
	duration, err := probeVideoDurationSeconds(processingURL)
	if err != nil {
		log.Printf("[VIDEO_PREMEDIA][ALIST] duration probe failed id=%s path=%s durationMs=%d err=%v", target.EpisodeID, target.VideoRelative, time.Since(probeStarted).Milliseconds(), err)
		return false, fmt.Errorf("duration_probe_failed path=%s: %w", target.VideoRelative, err)
	}
	durationSeconds := int64(math.Round(duration))
	if durationSeconds <= 0 && duration > 0 {
		durationSeconds = 1
	}
	if durationSeconds <= 0 {
		return false, fmt.Errorf("duration_probe_failed path=%s: non-positive duration %.3f", target.VideoRelative, duration)
	}
	episodeDir := filepath.ToSlash(filepath.Dir(target.VideoRelative))
	thumbnailRelative, err := ensureAListEpisodeThumbnail(ctx, target, processingURL)
	if err != nil {
		log.Printf("[VIDEO_PREMEDIA][ALIST] thumbnail ensure failed id=%s path=%s err=%v", target.EpisodeID, target.VideoRelative, err)
		return false, err
	}
	sourceLanguage := normalizeSubtitleLanguage(existing.SourceLanguage)
	target.SourceLanguageHint = sourceLanguage
	subtitleRelative, subtitleFormat := "", ""
	subtitleSource := normalizeSubtitleSourceKind(existing.SubtitleSourceKind)
	if shouldFindAListEpisodeStandardSubtitle(sourceLanguage) {
		var err error
		subtitleRelative, subtitleFormat, err = findAListEpisodeStandardSubtitle(ctx, target)
		if err != nil {
			log.Printf("[VIDEO_PREMEDIA][ALIST] subtitle lookup failed id=%s path=%s err=%v", target.EpisodeID, target.VideoRelative, err)
			return false, err
		}
	}
	if sourceLanguage == "" || sourceLanguage == "und" || subtitleRelative == "" {
		probeStarted := time.Now()
		mediaInfo, err := probeEmbeddedMediaInfo(processingURL)
		if err != nil {
			log.Printf("[VIDEO_PREMEDIA][ALIST] media probe failed id=%s path=%s durationMs=%d err=%v", target.EpisodeID, target.VideoRelative, time.Since(probeStarted).Milliseconds(), err)
			return false, fmt.Errorf("media_probe_failed path=%s: %w", target.VideoRelative, err)
		}
		resolvedLang := resolveAListEpisodeSourceLanguage(alistPreMediaVideo{}, target, mediaInfo)
		if sourceLanguage == "" || sourceLanguage == "und" {
			sourceLanguage = resolvedLang
			target.SourceLanguageHint = sourceLanguage
		}
		if sourceLanguage == "" || sourceLanguage == "und" {
			return false, fmt.Errorf("source_language_missing path=%s", target.VideoRelative)
		}
		if subtitleRelative == "" {
			subtitleRelative, subtitleFormat, subtitleSource, err = ensureAListEpisodeSubtitle(ctx, target, processingURL, mediaInfo, sourceLanguage, existing)
			if err != nil {
				log.Printf("[VIDEO_PREMEDIA][ALIST] subtitle ensure failed id=%s path=%s err=%v", target.EpisodeID, target.VideoRelative, err)
				return false, err
			}
		}
	}
	if sourceLanguage == "" || sourceLanguage == "und" {
		return false, fmt.Errorf("source_language_missing path=%s", target.VideoRelative)
	}
	assets := alistEpisodeAssets{
		Duration:          durationSeconds,
		SourceLanguage:    sourceLanguage,
		ThumbnailRelative: thumbnailRelative,
		SubtitleRelative:  subtitleRelative,
		SubtitleLanguage:  sourceLanguage,
		SubtitleFormat:    subtitleFormat,
		SubtitleSource:    subtitleSource,
	}
	info := buildAListEpisodeVideoInfo(target, assets, episodeDir)
	if strings.TrimSpace(existing.ID) != "" {
		info.ID = existing.ID
	}
	if _, err := registerReadyAListVideo(ctx, info, publishedAListVideoAssets{
		VideoRelative:     target.VideoRelative,
		ThumbnailRelative: thumbnailRelative,
		SubtitleRelative:  subtitleRelative,
		SubtitleLanguage:  sourceLanguage,
		SubtitleFormat:    subtitleFormat,
		SubtitleSource:    subtitleSource,
	}, []string{info.SourceURL}); err != nil {
		return false, err
	}
	log.Printf("[VIDEO_PREMEDIA][ALIST] assets ready id=%s path=%s durationMs=%d", target.EpisodeID, target.VideoRelative, time.Since(started).Milliseconds())
	return true, nil
}

func resolveAListEpisodeSourceLanguage(source alistPreMediaVideo, target alistEpisodeTarget, mediaInfo embeddedMediaInfo) string {
	if language := normalizeSubtitleLanguage(source.LanguageHint); language != "" && language != "und" {
		return language
	}
	if language := normalizeSubtitleLanguage(target.SourceLanguageHint); language != "" && language != "und" {
		return language
	}
	if language := normalizeSubtitleLanguage(resolvePreferredAudioLanguage(mediaInfo)); language != "" && language != "und" {
		return language
	}
	return inferAListEpisodeSourceLanguage(source, target)
}

func inferAListEpisodeSourceLanguage(source alistPreMediaVideo, target alistEpisodeTarget) string {
	hints := []string{
		source.SeriesName,
		source.Name,
		source.SourceRelative,
		target.SeriesName,
		target.SeriesSlug,
		target.EpisodeID,
		target.VideoRelative,
	}
	for _, hint := range hints {
		if language := inferSourceLanguageFromExplicitHint(hint); language != "" {
			return language
		}
	}
	for _, hint := range hints {
		if language := inferSourceLanguageFromScript(hint); language != "" {
			return language
		}
	}
	for _, hint := range hints {
		if language := inferSourceLanguageFromEnglishTitle(hint); language != "" {
			return language
		}
	}
	return ""
}

func inferSourceLanguageFromExplicitHint(value string) string {
	fields := languageHintFields(value)
	for _, preferred := range audioLanguagePreference {
		for _, field := range fields {
			if language, ok := explicitSourceLanguageAlias(field); ok && language == preferred {
				return preferred
			}
		}
	}
	for _, field := range fields {
		if language, ok := explicitSourceLanguageAlias(field); ok {
			return language
		}
	}
	return ""
}

func explicitSourceLanguageAlias(value string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "ja", "jp", "jpn", "japanese", "ja-orig":
		return "ja", true
	case "en", "eng", "english":
		return "en", true
	case "zh", "zho", "chi", "chinese", "mandarin", "cmn":
		return "zh", true
	case "zh-cn", "zh-hans", "chs", "sc", "simplified":
		return "zh-hans", true
	case "zh-tw", "zh-hant", "cht", "tc", "traditional", "cantonese", "yue":
		return "zh-hant", true
	case "ko", "kor", "korean":
		return "ko", true
	case "ita", "italian":
		return "it", true
	case "es", "spa", "spanish":
		return "es", true
	case "fr", "fra", "fre", "french":
		return "fr", true
	case "de", "deu", "ger", "german":
		return "de", true
	case "pt", "por", "portuguese":
		return "pt", true
	case "ru", "rus", "russian":
		return "ru", true
	case "th", "tha", "thai":
		return "th", true
	case "vi", "vie", "vietnamese":
		return "vi", true
	case "ar", "ara", "arabic":
		return "ar", true
	case "hi", "hin", "hindi":
		return "hi", true
	case "id", "ind", "indonesian":
		return "id", true
	case "ms", "msa", "malay":
		return "ms", true
	case "tl", "tgl", "tagalog", "fil", "filipino":
		return "tl", true
	default:
		return "", false
	}
}

func languageHintFields(value string) []string {
	value = strings.ToLower(value)
	fields := strings.FieldsFunc(value, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9')
	})
	if strings.Contains(value, "zh-hans") {
		fields = append(fields, "zh-hans")
	}
	if strings.Contains(value, "zh-hant") {
		fields = append(fields, "zh-hant")
	}
	if strings.Contains(value, "zh-cn") {
		fields = append(fields, "zh-cn")
	}
	if strings.Contains(value, "zh-tw") {
		fields = append(fields, "zh-tw")
	}
	return fields
}

func inferSourceLanguageFromScript(value string) string {
	for _, r := range value {
		if unicode.In(r, unicode.Hiragana, unicode.Katakana) {
			return "ja"
		}
		if unicode.In(r, unicode.Hangul) {
			return "ko"
		}
	}
	return ""
}

var englishTitleStopwords = map[string]struct{}{
	"after":   {},
	"and":     {},
	"before":  {},
	"by":      {},
	"for":     {},
	"from":    {},
	"in":      {},
	"into":    {},
	"of":      {},
	"on":      {},
	"or":      {},
	"the":     {},
	"to":      {},
	"under":   {},
	"with":    {},
	"without": {},
}

var englishTitleCommonWords = map[string]struct{}{
	"bad":      {},
	"black":    {},
	"breaking": {},
	"call":     {},
	"cards":    {},
	"duty":     {},
	"family":   {},
	"friends":  {},
	"game":     {},
	"house":    {},
	"last":     {},
	"line":     {},
	"mirror":   {},
	"modern":   {},
	"office":   {},
	"park":     {},
	"saul":     {},
	"south":    {},
	"us":       {},
	"wire":     {},
}

func inferSourceLanguageFromEnglishTitle(value string) string {
	if !containsOnlyLatinTitleLetters(value) {
		return ""
	}
	words := englishTitleWords(value)
	if len(words) < 2 {
		return ""
	}
	hasStopword := false
	commonWords := 0
	for _, word := range words {
		if _, ok := englishTitleStopwords[word]; ok {
			hasStopword = true
			continue
		}
		if _, ok := englishTitleCommonWords[word]; ok {
			commonWords++
		}
	}
	if hasStopword || commonWords >= 2 {
		return "en"
	}
	return ""
}

func containsOnlyLatinTitleLetters(value string) bool {
	hasLetter := false
	for _, r := range value {
		if unicode.IsLetter(r) {
			hasLetter = true
			if !unicode.In(r, unicode.Latin) {
				return false
			}
		}
	}
	return hasLetter
}

func englishTitleWords(value string) []string {
	fields := languageHintFields(value)
	words := make([]string, 0, len(fields))
	for _, field := range fields {
		if len(field) < 2 || strings.IndexFunc(field, unicode.IsDigit) >= 0 {
			continue
		}
		switch field {
		case "aac", "avc", "bd", "bdrip", "bluray", "dl", "dvd", "dvdrip", "e", "ep", "episode", "hdtv", "hevc", "mkv", "mp", "nf", "season", "web", "x", "x264", "x265":
			continue
		}
		words = append(words, field)
	}
	return words
}

func findAListEpisodeStandardSubtitle(ctx context.Context, target alistEpisodeTarget) (string, string, error) {
	baseDir := filepath.ToSlash(filepath.Dir(target.VideoRelative))
	candidates, err := findAListEpisodeSidecarSubtitleCandidates(ctx, target.VideoRelative, target, baseDir)
	if err != nil {
		return "", "", err
	}
	if len(candidates) == 0 {
		return "", "", nil
	}
	tempDir, err := os.MkdirTemp("", "focuslock-premedia-standard-sidecar-*")
	if err != nil {
		return "", "", err
	}
	defer os.RemoveAll(tempDir)
	_, _, candidate, ok := prepareAListEpisodeDirectSidecarSubtitleLocal(ctx, candidates, target, target.SourceLanguageHint, tempDir)
	if !ok || aListSidecarSubtitlePublishFormat(candidate.Format) != candidate.Format {
		return "", "", nil
	}
	return candidate.Relative, candidate.Format, nil
}

func shouldFindAListEpisodeStandardSubtitle(sourceLanguage string) bool {
	sourceLanguage = normalizeSubtitleLanguage(sourceLanguage)
	return sourceLanguage != "" && sourceLanguage != "und"
}

func ensureAListEpisodeThumbnail(ctx context.Context, target alistEpisodeTarget, videoURL string) (string, error) {
	thumbnailRelative := joinAListRelative(filepath.Dir(target.VideoRelative), target.EpisodeID+".jpg")
	if file, err := verifyAListNonEmptyRelative(ctx, thumbnailRelative); err == nil && file.Size > 0 {
		return thumbnailRelative, nil
	}
	tempDir, err := os.MkdirTemp("", "focuslock-premedia-thumb-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tempDir)
	localPath := filepath.Join(tempDir, target.EpisodeID+".jpg")
	if err := generateLocalVideoThumbnailWithOptions(videoURL, localPath, thumbnailGenerationOptions{Force: true, MaxCandidates: 3}); err != nil {
		return "", fmt.Errorf("thumbnail_generate_failed id=%s: %w", target.EpisodeID, err)
	}
	if err := alistUploadFile(ctx, localPath, thumbnailRelative); err != nil {
		return "", fmt.Errorf("thumbnail_upload_failed id=%s: %w", target.EpisodeID, err)
	}
	if _, err := verifyAListNonEmptyRelative(ctx, thumbnailRelative); err != nil {
		return "", fmt.Errorf("thumbnail_validation_failed id=%s: %w", target.EpisodeID, err)
	}
	return thumbnailRelative, nil
}

func generateAListEpisodeSubtitleLocal(target alistEpisodeTarget, videoURL string, mediaInfo embeddedMediaInfo, sourceLanguage string, existing videoInfo, tempDir string) (string, string, string, error) {
	if track := selectOriginalEmbeddedTextSubtitle(mediaInfo, sourceLanguage); track != nil {
		extracted, err := extractEmbeddedSubtitleRun(videoURL, tempDir, target.EpisodeID, *track, sourceLanguage)
		if err != nil {
			log.Printf("[VIDEO_PREMEDIA][ALIST] embedded subtitle extract failed; fallback to ASR id=%s stream=%d lang=%s codec=%s err=%v", target.EpisodeID, track.Index, track.Language, track.Codec, err)
		} else {
			return extracted, "srt", "embedded", nil
		}
	}
	if !generatedSubtitlesEnabled() {
		return "", "", "", fmt.Errorf("generated_subtitles_disabled id=%s", target.EpisodeID)
	}
	if !mediaInfo.HasAudio {
		return "", "", "", fmt.Errorf("no_audio_stream id=%s path=%s", target.EpisodeID, target.VideoRelative)
	}
	info := existing
	if strings.TrimSpace(info.ID) == "" {
		info = buildAListEpisodeVideoInfo(target, alistEpisodeAssets{SourceLanguage: sourceLanguage}, filepath.ToSlash(filepath.Dir(target.VideoRelative)))
	}
	info.SourceLanguage = sourceLanguage
	asrPath, subtitleSource, err := generateAListASRSubtitleRun(videoURL, tempDir, target.EpisodeID, sourceLanguage, mediaInfo, info)
	if err != nil {
		return "", "", "", err
	}
	return asrPath, "vtt", subtitleSource, nil
}

func ensureAListEpisodeSubtitle(ctx context.Context, target alistEpisodeTarget, videoURL string, mediaInfo embeddedMediaInfo, sourceLanguage string, existing videoInfo) (string, string, string, error) {
	baseDir := filepath.ToSlash(filepath.Dir(target.VideoRelative))
	target.SourceLanguageHint = normalizeSubtitleLanguage(firstNonBlank(sourceLanguage, target.SourceLanguageHint))
	if candidates, err := findAListEpisodeSidecarSubtitleCandidates(ctx, target.VideoRelative, target, baseDir); err != nil {
		return "", "", "", err
	} else if len(candidates) > 0 {
		tempDir, err := os.MkdirTemp("", "focuslock-premedia-sidecar-*")
		if err != nil {
			return "", "", "", err
		}
		defer os.RemoveAll(tempDir)
		subtitlePath, subtitleFormat, candidate, ok := prepareAListEpisodeDirectSidecarSubtitleLocal(ctx, candidates, target, sourceLanguage, tempDir)
		if !ok {
			log.Printf("[VIDEO_PREMEDIA][ALIST] sidecar subtitle skipped id=%s path=%s reason=language_mismatch", target.EpisodeID, target.VideoRelative)
		} else if aListSidecarSubtitlePublishFormat(candidate.Format) == candidate.Format {
			return candidate.Relative, candidate.Format, "sidecar", nil
		} else {
			relative := joinAListRelative(baseDir, target.EpisodeID+"."+subtitleFormat)
			if err := alistUploadFile(ctx, subtitlePath, relative); err != nil {
				return "", "", "", fmt.Errorf("subtitle_upload_failed id=%s: %w", target.EpisodeID, err)
			}
			if _, err := verifyAListNonEmptyRelative(ctx, relative); err != nil {
				return "", "", "", fmt.Errorf("subtitle_validation_failed id=%s: %w", target.EpisodeID, err)
			}
			return relative, subtitleFormat, "sidecar", nil
		}
	}
	tempDir, err := os.MkdirTemp("", "focuslock-premedia-subtitle-*")
	if err != nil {
		return "", "", "", err
	}
	defer os.RemoveAll(tempDir)
	subtitlePath, subtitleFormat, subtitleSource, err := extractAListEpisodeEmbeddedSubtitleLocal(target, videoURL, mediaInfo, sourceLanguage, tempDir)
	if err != nil {
		log.Printf("[VIDEO_PREMEDIA][ALIST] embedded subtitle ensure failed; fallback id=%s lang=%s err=%v", target.EpisodeID, sourceLanguage, err)
	} else if subtitlePath != "" && subtitleFormat != "" {
		relative, err := uploadAListEpisodeSubtitleLocal(ctx, target, subtitlePath, subtitleFormat, baseDir)
		if err != nil {
			return "", "", "", err
		}
		return relative, subtitleFormat, subtitleSource, nil
	}
	if candidate, ok, err := findAListEpisodeTimelineAgentSidecarSubtitle(ctx, target); err != nil {
		return "", "", "", err
	} else if ok {
		return generateAListSidecarTimelineAgentSubtitle(ctx, target, videoURL, mediaInfo, sourceLanguage, existing, candidate, baseDir)
	}
	if track := selectTimelineEmbeddedTextSubtitle(mediaInfo, sourceLanguage); track != nil {
		return generateAListEmbeddedTimelineAgentSubtitle(ctx, target, videoURL, mediaInfo, sourceLanguage, existing, *track, baseDir)
	}
	subtitlePath, subtitleFormat, subtitleSource, err = generateAListASRSubtitleLocal(target, videoURL, mediaInfo, sourceLanguage, existing, tempDir, baseDir)
	if err != nil {
		return "", "", "", err
	}
	relative, err := uploadAListEpisodeSubtitleLocal(ctx, target, subtitlePath, subtitleFormat, baseDir)
	if err != nil {
		return "", "", "", err
	}
	return relative, subtitleFormat, subtitleSource, nil
}

func findAListEpisodeAnyTimelineSidecarSubtitle(ctx context.Context, videoRelative string, target alistEpisodeTarget, dir string) (alistEpisodeSidecarSubtitleCandidate, bool, error) {
	entries, err := listAListRelative(ctx, dir)
	if err != nil {
		if isAListNotFoundError(err) {
			return alistEpisodeSidecarSubtitleCandidate{}, false, nil
		}
		return alistEpisodeSidecarSubtitleCandidate{}, false, fmt.Errorf("subtitle_list_failed id=%s dir=%s: %w", target.EpisodeID, dir, err)
	}
	filtered := make([]alistListEntry, 0, len(entries))
	for _, entry := range entries {
		if isAListPublishedEpisodeSubtitleName(entry.Name, target) {
			continue
		}
		filtered = append(filtered, entry)
	}
	candidate, ok := chooseAListEpisodeAnyTimelineSidecarSubtitle(videoRelative, target, dir, filtered)
	return candidate, ok, nil
}

func uploadAListEpisodeSubtitleLocal(ctx context.Context, target alistEpisodeTarget, subtitlePath string, subtitleFormat string, baseDir string) (string, error) {
	subtitleFormat = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(subtitleFormat)), ".")
	if subtitlePath == "" || subtitleFormat == "" {
		return "", fmt.Errorf("subtitle_local_missing id=%s", target.EpisodeID)
	}
	relative := joinAListRelative(baseDir, target.EpisodeID+"."+subtitleFormat)
	if err := alistUploadFile(ctx, subtitlePath, relative); err != nil {
		return "", fmt.Errorf("subtitle_upload_failed id=%s: %w", target.EpisodeID, err)
	}
	if _, err := verifyAListNonEmptyRelative(ctx, relative); err != nil {
		return "", fmt.Errorf("subtitle_validation_failed id=%s: %w", target.EpisodeID, err)
	}
	return relative, nil
}

func extractAListEpisodeEmbeddedSubtitleLocal(target alistEpisodeTarget, videoURL string, mediaInfo embeddedMediaInfo, sourceLanguage string, tempDir string) (string, string, string, error) {
	if track := selectOriginalEmbeddedTextSubtitle(mediaInfo, sourceLanguage); track != nil {
		extracted, err := extractEmbeddedSubtitleRun(videoURL, tempDir, target.EpisodeID, *track, sourceLanguage)
		if err != nil {
			return "", "", "", fmt.Errorf("embedded_subtitle_extract_failed id=%s stream=%d lang=%s codec=%s: %w", target.EpisodeID, track.Index, track.Language, track.Codec, err)
		}
		detected, err := detectLocalSubtitleContentLanguage(extracted)
		if err != nil {
			return "", "", "", fmt.Errorf("embedded_subtitle_language_detect_failed id=%s stream=%d: %w", target.EpisodeID, track.Index, err)
		}
		if !aListDetectedSubtitleLanguageCompatible(sourceLanguage, detected) {
			log.Printf("[VIDEO_PREMEDIA][ALIST] embedded subtitle rejected id=%s stream=%d detected=%s target=%s", target.EpisodeID, track.Index, detected, normalizeSubtitleLanguage(sourceLanguage))
			return "", "", "", nil
		}
		return extracted, "srt", "embedded", nil
	}
	return "", "", "", nil
}

func selectTimelineEmbeddedTextSubtitle(info embeddedMediaInfo, sourceLanguage string) *embeddedSubtitleTrack {
	candidates := []embeddedSubtitleTrack{}
	for _, track := range info.Subtitles {
		if !isExtractableTextSubtitleCodec(track.Codec) {
			continue
		}
		candidates = append(candidates, track)
	}
	if len(candidates) == 0 {
		return nil
	}
	sourceLanguage = normalizeSubtitleLanguage(sourceLanguage)
	sort.SliceStable(candidates, func(i, j int) bool {
		left := embeddedSubtitleRank(candidates[i], sourceLanguage)
		right := embeddedSubtitleRank(candidates[j], sourceLanguage)
		if left == right {
			return candidates[i].Index < candidates[j].Index
		}
		return left < right
	})
	return &candidates[0]
}

func generateAListASRSubtitleLocal(target alistEpisodeTarget, videoURL string, mediaInfo embeddedMediaInfo, sourceLanguage string, existing videoInfo, tempDir string, baseDir string) (string, string, string, error) {
	if !generatedSubtitlesEnabled() {
		return "", "", "", fmt.Errorf("generated_subtitles_disabled id=%s", target.EpisodeID)
	}
	if !mediaInfo.HasAudio {
		return "", "", "", fmt.Errorf("no_audio_stream id=%s path=%s", target.EpisodeID, target.VideoRelative)
	}
	info := existing
	if strings.TrimSpace(info.ID) == "" {
		info = buildAListEpisodeVideoInfo(target, alistEpisodeAssets{SourceLanguage: sourceLanguage}, baseDir)
	}
	info.SourceLanguage = sourceLanguage
	asrPath, subtitleSource, err := generateAListASRSubtitleRun(videoURL, tempDir, target.EpisodeID, sourceLanguage, mediaInfo, info)
	if err != nil {
		return "", "", "", err
	}
	return asrPath, "vtt", subtitleSource, nil
}

func prepareAListEpisodeSourceSidecarSubtitleLocal(ctx context.Context, source alistPreMediaVideo, target alistEpisodeTarget, sourceLanguage string, tempDir string) (string, string, error) {
	sourceDir := filepath.ToSlash(filepath.Dir(source.SourceRelative))
	candidates, err := findAListEpisodeSourceSidecarSubtitleCandidates(ctx, source, target, sourceDir)
	if err != nil {
		return "", "", err
	}
	subtitlePath, subtitleFormat, _, ok := prepareAListEpisodeDirectSidecarSubtitleLocal(ctx, candidates, target, sourceLanguage, tempDir)
	if !ok {
		return "", "", nil
	}
	return subtitlePath, subtitleFormat, nil
}

func findAListEpisodeSourceSidecarSubtitleCandidates(ctx context.Context, source alistPreMediaVideo, target alistEpisodeTarget, dir string) ([]alistEpisodeSidecarSubtitleCandidate, error) {
	entries, err := listAListRelative(ctx, dir)
	if err != nil {
		if isAListNotFoundError(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("subtitle_list_failed id=%s dir=%s: %w", target.EpisodeID, dir, err)
	}
	return chooseAListEpisodeStrictSourceSidecarSubtitleCandidates(source.SourceRelative, dir, entries), nil
}

func chooseAListEpisodeStrictSourceSidecarSubtitleCandidates(videoRelative string, dir string, entries []alistListEntry) []alistEpisodeSidecarSubtitleCandidate {
	videoStem := strings.TrimSuffix(filepath.Base(videoRelative), filepath.Ext(videoRelative))
	candidates := []alistEpisodeSidecarSubtitleCandidate{}
	for _, entry := range entries {
		if entry.IsDir || entry.Size <= 0 || !isAListTextSidecarSubtitleExtension(filepath.Ext(entry.Name)) {
			continue
		}
		stem := strings.TrimSuffix(entry.Name, filepath.Ext(entry.Name))
		if !sidecarSubtitleStemMatchesBase(stem, videoStem) {
			continue
		}
		candidates = append(candidates, alistEpisodeSidecarSubtitleCandidate{
			Relative: joinAListRelative(dir, entry.Name),
			Name:     entry.Name,
			Format:   strings.TrimPrefix(strings.ToLower(filepath.Ext(entry.Name)), "."),
			Size:     entry.Size,
			Score:    0,
		})
	}
	if len(candidates) == 0 {
		return nil
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		leftPriority := aListSidecarSubtitleFormatPriority(candidates[i].Format)
		rightPriority := aListSidecarSubtitleFormatPriority(candidates[j].Format)
		if leftPriority != rightPriority {
			return leftPriority < rightPriority
		}
		return candidates[i].Name < candidates[j].Name
	})
	return candidates
}

func findAListEpisodeSidecarSubtitle(ctx context.Context, videoRelative string, target alistEpisodeTarget, dir string) (alistEpisodeSidecarSubtitleCandidate, bool, error) {
	candidates, err := findAListEpisodeSidecarSubtitleCandidates(ctx, videoRelative, target, dir)
	if err != nil {
		return alistEpisodeSidecarSubtitleCandidate{}, false, err
	}
	if len(candidates) == 0 {
		return alistEpisodeSidecarSubtitleCandidate{}, false, nil
	}
	return candidates[0], true, nil
}

func findAListEpisodeSidecarSubtitleCandidates(ctx context.Context, videoRelative string, target alistEpisodeTarget, dir string) ([]alistEpisodeSidecarSubtitleCandidate, error) {
	entries, err := listAListRelative(ctx, dir)
	if err != nil {
		if isAListNotFoundError(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("subtitle_list_failed id=%s dir=%s: %w", target.EpisodeID, dir, err)
	}
	return chooseAListEpisodeSidecarSubtitleCandidates(videoRelative, target, dir, entries), nil
}

func chooseAListEpisodeSidecarSubtitle(videoRelative string, target alistEpisodeTarget, dir string, entries []alistListEntry) (alistEpisodeSidecarSubtitleCandidate, bool) {
	candidates := chooseAListEpisodeSidecarSubtitleCandidates(videoRelative, target, dir, entries)
	if len(candidates) == 0 {
		return alistEpisodeSidecarSubtitleCandidate{}, false
	}
	return candidates[0], true
}

func chooseAListEpisodeSidecarSubtitleCandidates(videoRelative string, target alistEpisodeTarget, dir string, entries []alistListEntry) []alistEpisodeSidecarSubtitleCandidate {
	candidates := make([]alistEpisodeSidecarSubtitleCandidate, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir || entry.Size <= 0 {
			continue
		}
		ext := strings.ToLower(filepath.Ext(entry.Name))
		if !isAListTextSidecarSubtitleExtension(ext) {
			continue
		}
		score := aListSidecarSubtitleMatchScore(entry.Name, videoRelative, target)
		if score < 0 {
			continue
		}
		candidates = append(candidates, alistEpisodeSidecarSubtitleCandidate{
			Relative: joinAListRelative(dir, entry.Name),
			Name:     entry.Name,
			Format:   strings.TrimPrefix(ext, "."),
			Size:     entry.Size,
			Score:    score,
		})
	}
	if len(candidates) == 0 {
		return nil
	}
	sourceLanguage := normalizeSubtitleLanguage(target.SourceLanguageHint)
	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].Score != candidates[j].Score {
			return candidates[i].Score < candidates[j].Score
		}
		leftLanguagePriority := aListSidecarSubtitleFilenameLanguagePriority(candidates[i].Name, sourceLanguage)
		rightLanguagePriority := aListSidecarSubtitleFilenameLanguagePriority(candidates[j].Name, sourceLanguage)
		if leftLanguagePriority != rightLanguagePriority {
			return leftLanguagePriority < rightLanguagePriority
		}
		leftPriority := aListSidecarSubtitleFormatPriority(candidates[i].Format)
		rightPriority := aListSidecarSubtitleFormatPriority(candidates[j].Format)
		if leftPriority != rightPriority {
			return leftPriority < rightPriority
		}
		return candidates[i].Name < candidates[j].Name
	})
	return candidates
}

func aListSidecarSubtitleFilenameLanguagePriority(name string, sourceLanguage string) int {
	sourceLanguage = normalizeSubtitleLanguage(sourceLanguage)
	if sourceLanguage == "" || sourceLanguage == "und" {
		return 1
	}
	subtitleLanguage := aListSidecarSubtitleFilenameLanguage(name)
	if subtitleLanguage == "" || subtitleLanguage == "und" {
		return 1
	}
	if aListLanguagesCompatible(sourceLanguage, subtitleLanguage) {
		return 0
	}
	return 2
}

func prepareAListEpisodeDirectSidecarSubtitleLocal(ctx context.Context, candidates []alistEpisodeSidecarSubtitleCandidate, target alistEpisodeTarget, sourceLanguage string, tempDir string) (string, string, alistEpisodeSidecarSubtitleCandidate, bool) {
	for _, candidate := range candidates {
		subtitlePath, subtitleFormat, err := prepareAListEpisodeSidecarSubtitleLocal(ctx, candidate, target, tempDir)
		if err != nil {
			log.Printf("[VIDEO_PREMEDIA][ALIST] sidecar subtitle prepare skipped id=%s path=%s err=%v", target.EpisodeID, candidate.Relative, err)
			continue
		}
		detected, err := detectLocalSubtitleContentLanguage(subtitlePath)
		if err != nil {
			log.Printf("[VIDEO_PREMEDIA][ALIST] sidecar subtitle language detect skipped id=%s path=%s err=%v", target.EpisodeID, candidate.Relative, err)
			continue
		}
		if aListDetectedSubtitleLanguageCompatible(sourceLanguage, detected) {
			log.Printf("[VIDEO_PREMEDIA][ALIST] sidecar subtitle accepted id=%s path=%s lang=%s", target.EpisodeID, candidate.Relative, detected)
			return subtitlePath, subtitleFormat, candidate, true
		}
		log.Printf("[VIDEO_PREMEDIA][ALIST] sidecar subtitle rejected id=%s path=%s detected=%s target=%s", target.EpisodeID, candidate.Relative, detected, normalizeSubtitleLanguage(sourceLanguage))
	}
	return "", "", alistEpisodeSidecarSubtitleCandidate{}, false
}

func aListSidecarSubtitleMatchesLanguage(name string, sourceLanguage string) bool {
	sourceLanguage = normalizeSubtitleLanguage(sourceLanguage)
	if sourceLanguage == "" || sourceLanguage == "und" {
		return true
	}
	subtitleLanguage := aListSidecarSubtitleFilenameLanguage(name)
	if subtitleLanguage == "" || subtitleLanguage == "und" {
		return true
	}
	return aListLanguagesCompatible(sourceLanguage, subtitleLanguage)
}

func aListSidecarSubtitleFilenameLanguage(name string) string {
	stem := strings.ToLower(strings.TrimSuffix(filepath.Base(name), filepath.Ext(name)))
	fields := strings.FieldsFunc(stem, func(r rune) bool {
		return r == '.' || r == '_' || unicode.IsSpace(r) || r == '[' || r == ']' || r == '(' || r == ')' || r == '【' || r == '】' || r == '（' || r == '）'
	})
	for i := len(fields) - 1; i >= 0; i-- {
		token := strings.Trim(fields[i], " -")
		if token == "" {
			continue
		}
		if language, ok := explicitSourceLanguageAlias(token); ok {
			return normalizeSubtitleLanguage(language)
		}
		normalized := normalizeSubtitleLanguage(token)
		if normalized != "" && normalized != token {
			return normalized
		}
	}
	return "und"
}

func aListLanguagesCompatible(left string, right string) bool {
	left = normalizeSubtitleLanguage(left)
	right = normalizeSubtitleLanguage(right)
	if left == "" || left == "und" || right == "" || right == "und" {
		return true
	}
	if left == right {
		return true
	}
	if left == "zh" && strings.HasPrefix(right, "zh-") {
		return true
	}
	if right == "zh" && strings.HasPrefix(left, "zh-") {
		return true
	}
	return false
}

func aListDetectedSubtitleLanguageCompatible(sourceLanguage string, detectedLanguage string) bool {
	sourceLanguage = normalizeSubtitleLanguage(sourceLanguage)
	detectedLanguage = normalizeSubtitleLanguage(detectedLanguage)
	if sourceLanguage == "" || sourceLanguage == "und" || detectedLanguage == "" || detectedLanguage == "und" {
		return false
	}
	return aListLanguagesCompatible(sourceLanguage, detectedLanguage)
}

func detectLocalSubtitleContentLanguage(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 512*1024))
	if err != nil {
		return "", err
	}
	text := subtitleTextForLanguageDetection(string(bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})))
	return detectSubtitleTextLanguage(text), nil
}

func subtitleTextForLanguageDetection(raw string) string {
	lines := strings.Split(raw, "\n")
	parts := make([]string, 0, len(lines))
	inStyleBlock := false
	for _, line := range lines {
		line = strings.TrimSpace(strings.TrimPrefix(line, "\uFEFF"))
		if line == "" {
			continue
		}
		lower := strings.ToLower(line)
		switch {
		case strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]"):
			inStyleBlock = strings.Contains(lower, "style") || strings.Contains(lower, "script info") || strings.Contains(lower, "fonts") || strings.Contains(lower, "graphics")
			continue
		case inStyleBlock && (strings.HasPrefix(lower, "format:") || strings.HasPrefix(lower, "style:")):
			continue
		case strings.EqualFold(line, "WEBVTT"),
			strings.HasPrefix(lower, "note "),
			strings.HasPrefix(lower, "style"),
			strings.HasPrefix(lower, "region"),
			strings.HasPrefix(lower, "format:"),
			strings.HasPrefix(lower, "comment:"),
			subtitleTimingPattern.MatchString(line),
			regexp.MustCompile(`^\d+$`).MatchString(line):
			continue
		}
		if strings.HasPrefix(lower, "dialogue:") {
			fields := strings.SplitN(line, ",", 10)
			if len(fields) == 10 {
				line = fields[9]
			}
		}
		line = cleanSubtitleLineForLanguageDetection(line)
		if line != "" {
			parts = append(parts, line)
		}
		if len(strings.Join(parts, " ")) > 12000 {
			break
		}
	}
	return strings.Join(parts, " ")
}

func cleanSubtitleLineForLanguageDetection(line string) string {
	line = strings.ReplaceAll(line, `\N`, " ")
	line = strings.ReplaceAll(line, `\n`, " ")
	line = strings.ReplaceAll(line, `\h`, " ")
	line = regexp.MustCompile(`\{[^}]*\}`).ReplaceAllString(line, " ")
	line = regexp.MustCompile(`<[^>]+>`).ReplaceAllString(line, " ")
	line = html.UnescapeString(line)
	var out strings.Builder
	for _, r := range line {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsSpace(r) {
			out.WriteRune(r)
		} else {
			out.WriteByte(' ')
		}
	}
	return strings.Join(strings.Fields(out.String()), " ")
}

func detectSubtitleTextLanguage(text string) string {
	var hiragana, katakana, cjk, latin, hangul int
	traditionalScore, simplifiedScore := 0, 0
	for _, r := range text {
		switch {
		case r >= 0x3040 && r <= 0x309F:
			hiragana++
		case r >= 0x30A0 && r <= 0x30FF:
			katakana++
		case r >= 0x4E00 && r <= 0x9FFF:
			cjk++
			if strings.ContainsRune("個們這裏為麼對說時會來還沒讓與從體點過麼後嗎", r) {
				traditionalScore++
			}
			if strings.ContainsRune("个们这里为么对说时会来还没让与从体点过么后吗", r) {
				simplifiedScore++
			}
		case r >= 0xAC00 && r <= 0xD7AF:
			hangul++
		case (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z'):
			latin++
		}
	}
	kana := hiragana + katakana
	kanaCJK := kana + cjk
	if kana > 0 && kanaCJK > 0 && float64(kana)/float64(kanaCJK) > 0.30 {
		return "ja"
	}
	if hangul >= 8 && hangul > cjk+kana {
		return "ko"
	}
	totalLetters := kana + cjk + latin + hangul
	if latin > 0 && totalLetters > 0 && float64(latin)/float64(totalLetters) > 0.70 {
		return "en"
	}
	if cjk >= 8 {
		if traditionalScore > simplifiedScore {
			return "zh-hant"
		}
		if simplifiedScore > traditionalScore {
			return "zh-hans"
		}
		return "zh"
	}
	return "und"
}

func aListSidecarSubtitleMatchScore(name string, videoRelative string, target alistEpisodeTarget) int {
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	videoStem := strings.TrimSuffix(filepath.Base(videoRelative), filepath.Ext(videoRelative))
	switch {
	case sidecarSubtitleStemMatchesBase(stem, target.EpisodeID):
		return 0
	case sidecarSubtitleStemMatchesBase(stem, videoStem):
		return 1
	}
	subtitleEpisode := explicitPreMediaEpisodeNumber(stem)
	if subtitleEpisode <= 0 || subtitleEpisode != target.EpisodeNumber {
		return -1
	}
	if sidecarSubtitleSharesVideoToken(stem, videoStem) || sidecarSubtitleSharesVideoToken(stem, target.SeriesSlug) {
		return 10
	}
	return -1
}

func sidecarSubtitleStemMatchesBase(stem string, base string) bool {
	stem = strings.ToLower(strings.TrimSpace(stem))
	base = strings.ToLower(strings.TrimSpace(base))
	if stem == "" || base == "" {
		return false
	}
	if stem == base {
		return true
	}
	if strings.HasPrefix(stem, base) && len(stem) > len(base) && isSubtitleNameSeparator(rune(stem[len(base)])) {
		return true
	}
	if strings.HasPrefix(base, stem) && len(base) > len(stem) && isSubtitleNameSeparator(rune(base[len(stem)])) && explicitPreMediaEpisodeNumber(stem) > 0 {
		return true
	}
	return false
}

func sidecarSubtitleSharesVideoToken(stem string, videoStem string) bool {
	left := sidecarSubtitleMatchTokens(stem)
	right := sidecarSubtitleMatchTokens(videoStem)
	for token := range left {
		if len([]rune(token)) < 2 {
			continue
		}
		if _, ok := right[token]; ok {
			return true
		}
	}
	return false
}

func sidecarSubtitleMatchTokens(value string) map[string]struct{} {
	fields := strings.FieldsFunc(strings.ToLower(value), func(r rune) bool {
		return !(unicode.IsLetter(r) || unicode.IsDigit(r))
	})
	result := map[string]struct{}{}
	for _, field := range fields {
		field = strings.TrimSpace(field)
		if field == "" || isSubtitleLanguageToken(field) || isVideoReleaseNoiseToken(field) {
			continue
		}
		result[field] = struct{}{}
	}
	return result
}

func isSubtitleNameSeparator(r rune) bool {
	return r == '.' || r == '-' || r == '_' || unicode.IsSpace(r) || r == '[' || r == '(' || r == '【' || r == '（'
}

func isSubtitleLanguageToken(token string) bool {
	if language, ok := explicitSourceLanguageAlias(token); ok && language != "" {
		return true
	}
	switch token {
	case "chs", "cht", "sc", "tc", "gb", "big5", "bilingual", "subtitle", "sub", "subs":
		return true
	default:
		return false
	}
}

func isVideoReleaseNoiseToken(token string) bool {
	switch token {
	case "aac", "avc", "bd", "bdrip", "bluray", "dl", "dvd", "dvdrip", "hdtv", "hevc", "nf", "web", "webrip", "x264", "x265", "1080p", "720p", "2160p", "480p":
		return true
	default:
		return false
	}
}

func isAListTextSidecarSubtitleExtension(ext string) bool {
	switch strings.ToLower(strings.TrimSpace(ext)) {
	case ".srt", ".vtt", ".ass", ".ssa":
		return true
	default:
		return false
	}
}

func aListSidecarSubtitleFormatPriority(format string) int {
	switch strings.ToLower(strings.TrimPrefix(strings.TrimSpace(format), ".")) {
	case "srt":
		return 0
	case "vtt":
		return 1
	case "ass":
		return 2
	case "ssa":
		return 3
	default:
		return 9
	}
}

func aListSidecarSubtitlePublishFormat(format string) string {
	switch strings.ToLower(strings.TrimPrefix(strings.TrimSpace(format), ".")) {
	case "ass", "ssa":
		return "srt"
	case "vtt":
		return "vtt"
	default:
		return "srt"
	}
}

func prepareAListEpisodeSidecarSubtitleLocal(ctx context.Context, candidate alistEpisodeSidecarSubtitleCandidate, target alistEpisodeTarget, tempDir string) (string, string, error) {
	format := strings.ToLower(strings.TrimPrefix(candidate.Format, "."))
	localPath := filepath.Join(tempDir, target.EpisodeID+".sidecar."+format)
	if err := downloadAListRelativeFile(ctx, candidate.Relative, localPath, 32*1024*1024); err != nil {
		return "", "", fmt.Errorf("subtitle_download_failed id=%s path=%s: %w", target.EpisodeID, candidate.Relative, err)
	}
	publishFormat := aListSidecarSubtitlePublishFormat(format)
	if publishFormat == format {
		return localPath, publishFormat, nil
	}
	convertedPath := filepath.Join(tempDir, target.EpisodeID+".sidecar."+publishFormat)
	if err := convertLocalSubtitleToSRT(ctx, localPath, convertedPath); err != nil {
		return "", "", fmt.Errorf("subtitle_convert_failed id=%s path=%s: %w", target.EpisodeID, candidate.Relative, err)
	}
	return convertedPath, publishFormat, nil
}

func downloadAListRelativeFile(ctx context.Context, relative string, localPath string, maxBytes int64) error {
	url, err := alistWebDAVURLForRelative(relative)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.SetBasicAuth(alistUsername(), alistPassword())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("alist webdav get http status=%d body=%s", resp.StatusCode, summarizeText(string(body), 500))
	}
	if resp.ContentLength > maxBytes {
		return fmt.Errorf("alist file too large size=%d max=%d", resp.ContentLength, maxBytes)
	}
	out, err := os.Create(localPath)
	if err != nil {
		return err
	}
	defer out.Close()
	written, err := io.Copy(out, io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return err
	}
	if written > maxBytes {
		return fmt.Errorf("alist file too large size>%d", maxBytes)
	}
	if written <= 0 {
		return fmt.Errorf("alist file is empty path=%s", relative)
	}
	return nil
}

func convertLocalSubtitleToSRT(ctx context.Context, sourcePath string, targetPath string) error {
	ffmpeg, err := resolveFFmpegBinary()
	if err != nil {
		return err
	}
	convertCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(convertCtx, ffmpeg, "-hide_banner", "-loglevel", "error", "-y", "-i", sourcePath, targetPath)
	prepareChildCommand(cmd)
	output, err := cmd.CombinedOutput()
	if convertCtx.Err() != nil {
		return convertCtx.Err()
	}
	if err != nil {
		return fmt.Errorf("%w: %s", err, summarizeText(string(output), 1000))
	}
	if stat, err := os.Stat(targetPath); err != nil {
		return err
	} else if stat.Size() <= 0 {
		return fmt.Errorf("converted subtitle is empty path=%s", targetPath)
	}
	return nil
}

func generateAListASRSubtitle(videoURL string, dir string, episodeID string, sourceLanguage string, mediaInfo embeddedMediaInfo, info videoInfo) (string, string, error) {
	ffmpeg, err := resolveFFmpegBinary()
	if err != nil {
		return "", "", err
	}
	audioPath := filepath.Join(dir, episodeID+".asr.wav")
	ctx, cancel := context.WithTimeout(context.Background(), generatedSubtitleTimeout())
	defer cancel()
	log.Printf("[VIDEO_PREMEDIA][ALIST] asr audio extract started id=%s lang=%s", episodeID, sourceLanguage)
	args := []string{"-nostdin", "-hide_banner", "-loglevel", "error", "-y"}
	args = append(args, ffmpegInputArgs(videoURL)...)
	if audio := selectOriginalEmbeddedAudio(mediaInfo, sourceLanguage); audio != nil {
		log.Printf("[VIDEO_PREMEDIA][ALIST] asr audio selected id=%s stream=%d lang=%s title=%s", episodeID, audio.Index, audio.Language, audio.Title)
		args = append(args, "-map", fmt.Sprintf("0:%d", audio.Index))
	}
	args = append(args, "-vn", "-ac", "1", "-ar", "16000", audioPath)
	cmd := exec.CommandContext(ctx, ffmpeg, args...)
	prepareChildCommand(cmd)
	output, runErr := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return "", "", fmt.Errorf("asr_audio_extract_failed id=%s: %w", episodeID, ctx.Err())
	}
	if runErr != nil {
		return "", "", fmt.Errorf("asr_audio_extract_failed id=%s: %w: %s", episodeID, runErr, summarizeText(string(output), 700))
	}
	if stat, err := os.Stat(audioPath); err != nil || stat.Size() <= 0 {
		if err != nil {
			return "", "", fmt.Errorf("asr_audio_extract_failed id=%s: %w", episodeID, err)
		}
		return "", "", fmt.Errorf("asr_audio_extract_failed id=%s: empty audio", episodeID)
	} else {
		log.Printf("[VIDEO_PREMEDIA][ALIST] asr audio extract ready id=%s bytes=%d", episodeID, stat.Size())
	}
	model := generatedSubtitleModel()
	rawPath := filepath.Join(dir, fmt.Sprintf("%s.%s.%s.raw.vtt", episodeID, subtitleFileLanguageStem(sourceLanguage), safeFilePart(model)))
	finalPath := filepath.Join(dir, episodeID+".clean.vtt")
	log.Printf("[VIDEO_PREMEDIA][ALIST] asr transcribe started id=%s model=%s", episodeID, model)
	if _, err := runGeneratedSubtitleTranscription(audioPath, rawPath, model, whisperLanguageHint(sourceLanguage)); err != nil {
		return "", "", fmt.Errorf("asr_failed id=%s: %w", episodeID, err)
	}
	log.Printf("[VIDEO_PREMEDIA][ALIST] asr transcribe ready id=%s file=%s", episodeID, filepath.Base(rawPath))
	if !generatedSubtitleCorrectionEnabled() {
		log.Printf("[VIDEO_PREMEDIA][ALIST] asr correction skipped id=%s reason=disabled", episodeID)
		if err := writeGeneratedSubtitleResult(rawPath, finalPath, ""); err != nil {
			return "", "", err
		}
		return finalPath, "asr", nil
	}
	log.Printf("[VIDEO_PREMEDIA][ALIST] asr correction started id=%s", episodeID)
	correctedText, correctionSource, err := correctSubtitlesWithSource(rawPath, info, sourceLanguage)
	if err != nil {
		log.Printf("[VIDEO_PREMEDIA][ALIST] asr correction skipped id=%s err=%v", episodeID, err)
		if err := writeGeneratedSubtitleResult(rawPath, finalPath, ""); err != nil {
			return "", "", err
		}
		return finalPath, "asr", nil
	}
	if strings.TrimSpace(correctedText) == "" {
		log.Printf("[VIDEO_PREMEDIA][ALIST] asr correction skipped id=%s reason=empty_correction", episodeID)
		if err := writeGeneratedSubtitleResult(rawPath, finalPath, ""); err != nil {
			return "", "", err
		}
		return finalPath, "asr", nil
	}
	if err := writeGeneratedSubtitleResult(rawPath, finalPath, correctedText); err != nil {
		return "", "", err
	}
	log.Printf("[VIDEO_PREMEDIA][ALIST] asr correction ready id=%s file=%s", episodeID, filepath.Base(finalPath))
	return finalPath, firstNonBlank(correctionSource, "asr"), nil
}

func writeGeneratedSubtitleResult(rawPath string, finalPath string, correctedText string) error {
	if strings.TrimSpace(correctedText) != "" {
		return os.WriteFile(finalPath, []byte(correctedText), 0o644)
	}
	data, err := os.ReadFile(rawPath)
	if err != nil {
		return err
	}
	return os.WriteFile(finalPath, data, 0o644)
}

func buildAListEpisodeVideoInfo(target alistEpisodeTarget, assets alistEpisodeAssets, episodeDir string) videoInfo {
	now := time.Now().Format(time.RFC3339)
	videoURL := target.VideoRelative
	thumbnailURL := ""
	thumbnailCandidates := []string{}
	if assets.ThumbnailRelative != "" {
		thumbnailURL = assets.ThumbnailRelative
		thumbnailCandidates = []string{thumbnailURL}
	}
	subtitleURL := ""
	subtitleCandidates := []string{}
	subtitles := []subtitleInfo{}
	if assets.SubtitleRelative != "" {
		subtitleURL = assets.SubtitleRelative
		subtitleCandidates = []string{subtitleURL}
		language := firstNonBlank(assets.SubtitleLanguage, assets.SourceLanguage, "und")
		subtitles = []subtitleInfo{{
			Language:      language,
			Label:         subtitleLabel(language),
			URL:           subtitleURL,
			URLCandidates: subtitleCandidates,
			Format:        firstNonBlank(assets.SubtitleFormat, strings.TrimPrefix(strings.ToLower(filepath.Ext(assets.SubtitleRelative)), ".")),
		}}
	}
	seriesName := firstNonBlank(strings.TrimSpace(target.SeriesName), strings.TrimSpace(target.SeriesSlug))
	title := aListEpisodeAssetStem(target)
	info := videoInfo{
		ID:                     target.EpisodeID,
		Title:                  title,
		Uploader:               seriesName,
		Duration:               assets.Duration,
		UploadDate:             time.Now().Format("20060102"),
		SourceLanguage:         assets.SourceLanguage,
		UpdatedAt:              now,
		DownloadedAt:           now,
		SourceURL:              localSeriesSourceURL(seriesName),
		SourceTitle:            seriesName,
		VideoURL:               videoURL,
		VideoURLCandidates:     []string{videoURL},
		ThumbnailURL:           thumbnailURL,
		ThumbnailURLCandidates: thumbnailCandidates,
		SubtitleURL:            subtitleURL,
		SubtitleURLCandidates:  subtitleCandidates,
		Subtitles:              subtitles,
		SubtitleSourceKind:     normalizeSubtitleSourceKind(assets.SubtitleSource),
		Size:                   target.VideoSize,
		RelativePath:           target.VideoRelative,
	}
	return withVideoLibraryMetadata(info)
}

func selectOriginalEmbeddedTextSubtitle(info embeddedMediaInfo, sourceLanguage string) *embeddedSubtitleTrack {
	sourceLanguage = normalizeSubtitleLanguage(sourceLanguage)
	if sourceLanguage == "" || sourceLanguage == "und" {
		return nil
	}
	candidates := []embeddedSubtitleTrack{}
	for _, track := range info.Subtitles {
		if !isExtractableTextSubtitleCodec(track.Codec) {
			continue
		}
		if normalizeSubtitleLanguage(track.Language) != sourceLanguage {
			continue
		}
		candidates = append(candidates, track)
	}
	if len(candidates) == 0 {
		return nil
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		left := embeddedSubtitleRank(candidates[i], sourceLanguage)
		right := embeddedSubtitleRank(candidates[j], sourceLanguage)
		if left == right {
			return candidates[i].Index < candidates[j].Index
		}
		return left < right
	})
	return &candidates[0]
}

func repairOneOneFiveVideoAssets(ctx context.Context) (alistAssetRepairSummary, error) {
	rows, err := listOneOneFiveRowsNeedingAssetRepair(ctx)
	if err != nil {
		return alistAssetRepairSummary{}, err
	}
	summary := alistAssetRepairSummary{Total: len(rows)}
	processed := map[string]bool{}
	for len(processed) < len(rows) {
		config := loadOneOneFiveAssetRepairQueueConfig()
		remaining := make([]alistAssetRepairRow, 0, len(rows)-len(processed))
		for _, row := range rows {
			if processed[oneOneFiveAssetRepairRowKey(row)] {
				continue
			}
			remaining = append(remaining, row)
		}
		remaining = filterAndSortOneOneFiveAssetRepairRows(remaining, config)
		if len(remaining) == 0 {
			if len(config.Entries) > 0 && !config.IncludeRest {
				log.Printf("[VIDEO_PREMEDIA][ALIST] repair queue exhausted by config path=%s processed=%d total=%d", config.Path, len(processed), len(rows))
			}
			break
		}
		row := remaining[0]
		key := oneOneFiveAssetRepairRowKey(row)
		processed[key] = true
		log.Printf("[VIDEO_PREMEDIA][ALIST] repairing assets progress=%d/%d id=%s needsAssets=%t path=%s queue=%s", len(processed), len(rows), row.Info.ID, row.NeedsAssets, row.Info.RelativePath, config.Path)
		target, ok := alistEpisodeTargetFromVideoInfo(row.Info)
		if !ok {
			summary.Failed++
			summary.Failures = append(summary.Failures, fmt.Sprintf("%s: invalid relative path %s", row.Info.ID, row.Info.RelativePath))
			continue
		}
		var (
			changed bool
			err     error
		)
		if row.NeedsAssets {
			changed, err = ensureAListEpisodeAssets(ctx, target, row.Info)
		} else {
			changed, err = repairAListEpisodeMetadata(row.Info, target)
		}
		if err != nil {
			summary.Failed++
			summary.Failures = append(summary.Failures, fmt.Sprintf("%s: %v", row.Info.ID, err))
			log.Printf("[VIDEO_PREMEDIA][ALIST] repair failed id=%s err=%v", row.Info.ID, err)
			continue
		}
		if changed {
			summary.Updated++
		}
	}
	if summary.Failed > 0 {
		return summary, fmt.Errorf("115 asset repair failed for %d of %d videos", summary.Failed, summary.Total)
	}
	return summary, nil
}

func registerExistingOneOneFiveSidecarSubtitles(ctx context.Context) (oneOneFiveExistingSubtitleRegistrationSummary, error) {
	db, err := openVideoSourceDB()
	if err != nil {
		return oneOneFiveExistingSubtitleRegistrationSummary{}, err
	}
	defer db.Close()
	ids, err := listOneOneFiveRowsMissingRegisteredSubtitles(db)
	if err != nil {
		return oneOneFiveExistingSubtitleRegistrationSummary{}, err
	}
	summary := oneOneFiveExistingSubtitleRegistrationSummary{Total: len(ids)}
	for index, id := range ids {
		info, sourceRefs, ok := readVideoInfoFromDBByQuery(db, "video_id", id)
		if !ok {
			summary.Failed++
			summary.Failures = append(summary.Failures, fmt.Sprintf("%s: video not found", id))
			continue
		}
		log.Printf("[VIDEO_PREMEDIA][ALIST] register existing subtitle progress=%d/%d id=%s path=%s", index+1, len(ids), info.ID, info.RelativePath)
		changed, err := registerExistingOneOneFiveSidecarSubtitle(ctx, info, sourceRefs)
		if err != nil {
			summary.Failed++
			summary.Failures = append(summary.Failures, fmt.Sprintf("%s: %v", info.ID, err))
			log.Printf("[VIDEO_PREMEDIA][ALIST] register existing subtitle failed id=%s err=%v", info.ID, err)
			continue
		}
		if changed {
			summary.Updated++
		} else {
			summary.Skipped++
		}
	}
	if summary.Failed > 0 {
		return summary, fmt.Errorf("existing 115 subtitle registration failed for %d of %d videos", summary.Failed, summary.Total)
	}
	return summary, nil
}

func listOneOneFiveRowsMissingRegisteredSubtitles(db *sql.DB) ([]string, error) {
	rows, err := db.Query(`
		SELECT video_id
		FROM videos
		WHERE deleted_at = ''
			AND source_kind = 'archive115'
			AND relative_path LIKE 'video/library/archive115/%'
			AND ready_state = 'ready'
			AND has_video = 1
			AND has_thumbnail = 1
			AND (
				has_subtitle = 0
				OR TRIM(subtitle_url) = ''
				OR subtitles_json = ''
				OR subtitles_json = '[]'
			)
		ORDER BY relative_path ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func registerExistingOneOneFiveSidecarSubtitle(ctx context.Context, info videoInfo, sourceRefs []string) (bool, error) {
	target, ok := alistEpisodeTargetFromVideoInfo(info)
	if !ok {
		return false, fmt.Errorf("invalid archive relative path id=%s path=%s", info.ID, info.RelativePath)
	}
	target.SourceLanguageHint = normalizeSubtitleLanguage(info.SourceLanguage)
	dir := filepath.ToSlash(filepath.Dir(target.VideoRelative))
	candidates, err := findAListEpisodeSidecarSubtitleCandidates(ctx, target.VideoRelative, target, dir)
	if err != nil {
		return false, err
	}
	tempDir, err := os.MkdirTemp("", "focuslock-register-existing-sidecar-*")
	if err != nil {
		return false, err
	}
	defer os.RemoveAll(tempDir)
	subtitlePath, subtitleFormat, candidate, ok := prepareAListEpisodeDirectSidecarSubtitleLocal(ctx, candidates, target, info.SourceLanguage, tempDir)
	if !ok {
		return false, nil
	}
	subtitleRelative := candidate.Relative
	if aListSidecarSubtitlePublishFormat(candidate.Format) != candidate.Format {
		subtitleRelative = joinAListRelative(dir, target.EpisodeID+"."+subtitleFormat)
		if err := alistUploadFile(ctx, subtitlePath, subtitleRelative); err != nil {
			return false, fmt.Errorf("subtitle_upload_failed id=%s: %w", target.EpisodeID, err)
		}
		if _, err := verifyAListNonEmptyRelative(ctx, subtitleRelative); err != nil {
			return false, fmt.Errorf("subtitle_validation_failed id=%s: %w", target.EpisodeID, err)
		}
	}
	updated := info
	updated.ID = firstNonBlank(updated.ID, target.EpisodeID)
	updated.Title = firstNonBlank(updated.Title, target.EpisodeID)
	updated.SourceLanguage = firstNonBlank(normalizeSubtitleLanguage(updated.SourceLanguage), "und")
	updated.VideoURL = target.VideoRelative
	updated.VideoURLCandidates = []string{target.VideoRelative}
	if strings.TrimSpace(updated.ThumbnailURL) == "" {
		updated.ThumbnailURL = joinAListRelative(dir, target.EpisodeID+".jpg")
	}
	if len(updated.ThumbnailURLCandidates) == 0 {
		updated.ThumbnailURLCandidates = []string{updated.ThumbnailURL}
	}
	updated.SubtitleURL = subtitleRelative
	updated.SubtitleURLCandidates = []string{subtitleRelative}
	updated.SubtitleSourceKind = "sidecar"
	updated.Subtitles = []subtitleInfo{{
		Language:      firstNonBlank(updated.SourceLanguage, "und"),
		Label:         subtitleLabel(updated.SourceLanguage),
		URL:           subtitleRelative,
		URLCandidates: []string{subtitleRelative},
		Format:        subtitleFormat,
	}}
	updated.RelativePath = target.VideoRelative
	updated = withVideoLibraryMetadata(updated)
	if err := upsertVideoInfoRecord(updated, target.VideoRelative, sourceRefs, "ready"); err != nil {
		return false, err
	}
	return true, nil
}

func reconcileOneOneFiveArtifacts(ctx context.Context) (oneOneFiveArtifactReconcileSummary, error) {
	db, err := openVideoSourceDB()
	if err != nil {
		return oneOneFiveArtifactReconcileSummary{}, err
	}
	defer db.Close()
	ids, err := listOneOneFiveArtifactReconcileIDs(db)
	if err != nil {
		return oneOneFiveArtifactReconcileSummary{}, err
	}
	log.Printf("[VIDEO_PREMEDIA][ALIST] artifact reconcile scanning remote tree root=%s", videoArchive115RootRelative)
	existingRelatives, err := collectArtifactPathsRun(ctx)
	if err != nil {
		return oneOneFiveArtifactReconcileSummary{}, fmt.Errorf("scan 115 artifact tree: %w", err)
	}
	log.Printf("[VIDEO_PREMEDIA][ALIST] artifact reconcile remote tree scanned files=%d", len(existingRelatives))
	summary := oneOneFiveArtifactReconcileSummary{Total: len(ids)}
	for index, id := range ids {
		info, _, ok := readVideoInfoFromDBByQuery(db, "video_id", id)
		if !ok {
			continue
		}
		log.Printf("[VIDEO_PREMEDIA][ALIST] artifact reconcile progress=%d/%d id=%s path=%s", index+1, len(ids), info.ID, info.RelativePath)
		changed, deleted, err := reconcileOneOneFiveArtifactRow(db, info, existingRelatives)
		if err != nil {
			summary.Failed++
			summary.Failures = append(summary.Failures, fmt.Sprintf("%s: %v", info.ID, err))
			log.Printf("[VIDEO_PREMEDIA][ALIST] artifact reconcile failed id=%s err=%v", info.ID, err)
			continue
		}
		if changed {
			summary.Updated++
		}
		if deleted {
			summary.Deleted++
			continue
		}
		if changed {
			refreshed, _, ok := readVideoInfoFromDBByQuery(db, "video_id", info.ID)
			if ok {
				if strings.TrimSpace(info.ThumbnailURL) != "" && strings.TrimSpace(refreshed.ThumbnailURL) == "" {
					summary.MissingThumbnails++
				}
				if strings.TrimSpace(info.SubtitleURL) != "" && strings.TrimSpace(refreshed.SubtitleURL) == "" {
					summary.MissingSubtitles++
				}
			}
		}
	}
	if summary.Failed > 0 {
		return summary, fmt.Errorf("115 artifact reconcile failed count=%d", summary.Failed)
	}
	return summary, nil
}

func collectOneOneFiveArtifactRelativeSet(ctx context.Context) (map[string]bool, error) {
	scanCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	result := map[string]bool{}
	const maxConcurrentLists = 8
	sem := make(chan struct{}, maxConcurrentLists)
	var wg sync.WaitGroup
	var mu sync.Mutex
	visitedDirs := 0
	var firstErr error
	walk := func(relative string) {}
	walk = func(relative string) {
		defer wg.Done()
		select {
		case sem <- struct{}{}:
		case <-scanCtx.Done():
			return
		}
		defer func() { <-sem }()

		mu.Lock()
		if firstErr != nil {
			mu.Unlock()
			return
		}
		visitedDirs++
		currentDirs := visitedDirs
		currentFiles := len(result)
		mu.Unlock()
		if currentDirs == 1 || currentDirs%25 == 0 {
			log.Printf("[VIDEO_PREMEDIA][ALIST] artifact tree scan progress dirs=%d files=%d path=%s", currentDirs, currentFiles, relative)
		}
		listCtx, cancelList := context.WithTimeout(scanCtx, 30*time.Second)
		entries, err := listAListRelativeFresh(listCtx, relative)
		cancelList()
		if err != nil {
			mu.Lock()
			if firstErr == nil {
				firstErr = fmt.Errorf("artifact tree list failed path=%s dirs=%d files=%d: %w", relative, currentDirs, currentFiles, err)
				cancel()
			}
			mu.Unlock()
			return
		}
		for _, entry := range entries {
			child := joinAListRelative(relative, entry.Name)
			if entry.IsDir {
				wg.Add(1)
				go walk(child)
				continue
			}
			if cleaned := cleanAListRelativePath(child); cleaned != "" {
				mu.Lock()
				result[cleaned] = true
				mu.Unlock()
			}
		}
	}
	wg.Add(1)
	go walk(videoArchive115RootRelative)
	wg.Wait()
	mu.Lock()
	defer mu.Unlock()
	if firstErr != nil {
		return nil, firstErr
	}
	log.Printf("[VIDEO_PREMEDIA][ALIST] artifact tree scan completed dirs=%d files=%d", visitedDirs, len(result))
	return result, nil
}

func listOneOneFiveArtifactReconcileIDs(db *sql.DB) ([]string, error) {
	rows, err := db.Query(`
		SELECT video_id
		FROM videos
		WHERE deleted_at = ''
			AND source_kind = 'archive115'
			AND relative_path LIKE 'video/library/archive115/%'
		ORDER BY relative_path ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func reconcileOneOneFiveArtifactRow(db *sql.DB, info videoInfo, existingRelatives map[string]bool) (bool, bool, error) {
	videoRelative := cleanAListRelativePath(firstNonBlank(info.RelativePath, info.VideoURL))
	if videoRelative == "" {
		return false, false, fmt.Errorf("missing video relative path")
	}
	if !existingRelatives[videoRelative] {
		if err := markOneOneFiveArtifactVideoDeleted(db, info.ID); err != nil {
			return false, false, err
		}
		log.Printf("[VIDEO_PREMEDIA][ALIST] artifact reconcile mark missing video id=%s path=%s", info.ID, videoRelative)
		return true, true, nil
	}
	changed := false
	thumbnailRelative := cleanAListRelativePath(info.ThumbnailURL)
	if thumbnailRelative != "" {
		if !existingRelatives[thumbnailRelative] {
			if err := clearOneOneFiveArtifactThumbnail(db, info.ID); err != nil {
				return false, false, err
			}
			log.Printf("[VIDEO_PREMEDIA][ALIST] artifact reconcile clear missing thumbnail id=%s path=%s", info.ID, thumbnailRelative)
			changed = true
		}
	}
	subtitleRelative := cleanAListRelativePath(info.SubtitleURL)
	if subtitleRelative != "" {
		if !existingRelatives[subtitleRelative] {
			if err := clearOneOneFiveArtifactSubtitle(db, info.ID); err != nil {
				return false, false, err
			}
			log.Printf("[VIDEO_PREMEDIA][ALIST] artifact reconcile clear missing subtitle id=%s path=%s", info.ID, subtitleRelative)
			changed = true
		}
	}
	return changed, false, nil
}

func markOneOneFiveArtifactVideoDeleted(db *sql.DB, videoID string) error {
	now := time.Now().Format(time.RFC3339)
	_, err := db.Exec(`
		UPDATE videos
		SET ready_state = 'artifact_missing',
			deleted_at = ?,
			db_updated_at = ?
		WHERE deleted_at = '' AND video_id = ?`, now, now, videoID)
	return err
}

func clearOneOneFiveArtifactThumbnail(db *sql.DB, videoID string) error {
	_, err := db.Exec(`
		UPDATE videos
		SET thumbnail_url = '',
			thumbnail_candidates_json = '[]',
			has_thumbnail = 0,
			db_updated_at = ?
		WHERE deleted_at = '' AND video_id = ?`, time.Now().Format(time.RFC3339), videoID)
	return err
}

func clearOneOneFiveArtifactSubtitle(db *sql.DB, videoID string) error {
	_, err := db.Exec(`
		UPDATE videos
		SET subtitle_url = '',
			subtitle_candidates_json = '[]',
			subtitles_json = '[]',
			subtitle_source_kind = '',
			has_subtitle = 0,
			db_updated_at = ?
		WHERE deleted_at = '' AND video_id = ?`, time.Now().Format(time.RFC3339), videoID)
	return err
}

func oneOneFiveSubtitleRepairInProgress() (bool, error) {
	db, err := openVideoSourceDB()
	if err != nil {
		return false, err
	}
	defer db.Close()
	var count int
	if err := db.QueryRow(`
		SELECT COUNT(*)
		FROM videos
		WHERE deleted_at = ''
			AND source_kind = 'archive115'
			AND relative_path LIKE 'video/library/archive115/%'
			AND ready_state = 'subtitle_repairing'`).Scan(&count); err != nil {
		return false, err
	}
	return count > 0, nil
}

func repairOneOneFiveSubtitlesFromFile(ctx context.Context, options oneOneFiveSubtitleRepairOptions) (oneOneFiveSubtitleRepairSummary, error) {
	options.QueuePath = strings.TrimSpace(options.QueuePath)
	languageLabel := strings.TrimSpace(options.Language)
	allLanguages := isOneOneFiveSubtitleRepairAllLanguages(languageLabel)
	if allLanguages {
		options.Language = "all"
	} else {
		options.Language = normalizeSubtitleLanguage(languageLabel)
	}
	if options.QueuePath == "" {
		return oneOneFiveSubtitleRepairSummary{}, fmt.Errorf("subtitle repair queue file is required")
	}
	if !allLanguages && (options.Language == "" || options.Language == "und") {
		return oneOneFiveSubtitleRepairSummary{}, fmt.Errorf("subtitle repair language is required")
	}
	db, err := openVideoSourceDB()
	if err != nil {
		return oneOneFiveSubtitleRepairSummary{}, err
	}
	defer db.Close()
	rows, err := listOneOneFiveSubtitleRepairRows(db, options.Language, allLanguages)
	if err != nil {
		return oneOneFiveSubtitleRepairSummary{}, err
	}
	if options.ASROnly {
		rows = filterOneOneFiveASRSubtitleRepairRows(ctx, rows)
	}
	summary := oneOneFiveSubtitleRepairSummary{Total: len(rows)}
	config := loadOneOneFiveAssetRepairQueueConfigFromPath(options.QueuePath)
	if len(config.Entries) > 0 && !config.IncludeRest {
		rows = sortOneOneFiveSubtitleRepairRows(rows, config)
		summary.Total = len(rows)
	}
	if options.DryRun {
		rows = sortOneOneFiveSubtitleRepairRows(rows, config)
		for index, row := range rows {
			log.Printf("[VIDEO_PREMEDIA][ALIST] subtitle repair dry-run progress=%d/%d id=%s path=%s", index+1, len(rows), row.Info.ID, row.Info.RelativePath)
		}
		return summary, nil
	}
	state := oneOneFiveSubtitleRepairState{
		StartedAt: time.Now().Format(time.RFC3339),
		QueuePath: options.QueuePath,
		Language:  options.Language,
		Total:     len(rows),
	}
	if err := writeOneOneFiveSubtitleRepairState(state); err != nil {
		log.Printf("[VIDEO_PREMEDIA][ALIST] subtitle repair state write failed err=%v", err)
	}
	processed := map[string]bool{}
	for len(processed) < len(rows) {
		config := loadOneOneFiveAssetRepairQueueConfigFromPath(options.QueuePath)
		remaining := make([]oneOneFiveSubtitleRepairRow, 0, len(rows)-len(processed))
		for _, row := range rows {
			if processed[row.Info.ID] {
				continue
			}
			remaining = append(remaining, row)
		}
		remaining = sortOneOneFiveSubtitleRepairRows(remaining, config)
		if len(remaining) == 0 {
			if len(config.Entries) > 0 && !config.IncludeRest {
				log.Printf("[VIDEO_PREMEDIA][ALIST] subtitle repair queue exhausted by config path=%s processed=%d total=%d", config.Path, len(processed), len(rows))
			}
			break
		}
		row := remaining[0]
		processed[row.Info.ID] = true
		info, _, ok := readVideoInfoFromDBByQuery(db, "video_id", row.Info.ID)
		if !ok {
			summary.Failed++
			failure := fmt.Sprintf("%s: video not found", row.Info.ID)
			summary.Failures = append(summary.Failures, failure)
			state = updateOneOneFiveSubtitleRepairState(state, summary, row.Info.ID, false)
			_ = writeOneOneFiveSubtitleRepairState(state)
			continue
		}
		if options.MarkNotReadyFirst {
			if err := markOneOneFiveSubtitleRepairRowNotReady(db, info.ID); err != nil {
				summary.Failed++
				failure := fmt.Sprintf("%s: %v", info.ID, err)
				summary.Failures = append(summary.Failures, failure)
				state = updateOneOneFiveSubtitleRepairState(state, summary, info.ID, false)
				_ = writeOneOneFiveSubtitleRepairState(state)
				log.Printf("[VIDEO_PREMEDIA][ALIST] subtitle repair not-ready update failed id=%s err=%v", info.ID, err)
				continue
			}
			log.Printf("[VIDEO_PREMEDIA][ALIST] subtitle repair marked current row not ready id=%s language=%s asrOnly=%t", info.ID, options.Language, options.ASROnly)
		}
		log.Printf("[VIDEO_PREMEDIA][ALIST] subtitle repair progress=%d/%d id=%s path=%s queue=%s", len(processed), len(rows), info.ID, info.RelativePath, config.Path)
		sourceKind, err := repairOneOneFiveSubtitleWithOptions(ctx, info, options.Language, options)
		if err != nil {
			summary.Failed++
			failure := fmt.Sprintf("%s: %v", info.ID, err)
			summary.Failures = append(summary.Failures, failure)
			if markErr := markOneOneFiveSubtitleRepairFailed(db, info.ID); markErr != nil {
				log.Printf("[VIDEO_PREMEDIA][ALIST] subtitle repair failed-state update failed id=%s err=%v", info.ID, markErr)
			}
			log.Printf("[VIDEO_PREMEDIA][ALIST] subtitle repair failed id=%s err=%v", info.ID, err)
		} else {
			summary.Updated++
			log.Printf("[VIDEO_PREMEDIA][ALIST] subtitle repair ready id=%s source=%s", info.ID, sourceKind)
		}
		state = updateOneOneFiveSubtitleRepairState(state, summary, info.ID, false)
		if err := writeOneOneFiveSubtitleRepairState(state); err != nil {
			log.Printf("[VIDEO_PREMEDIA][ALIST] subtitle repair state write failed err=%v", err)
		}
	}
	state = updateOneOneFiveSubtitleRepairState(state, summary, "", true)
	if err := writeOneOneFiveSubtitleRepairState(state); err != nil {
		log.Printf("[VIDEO_PREMEDIA][ALIST] subtitle repair state write failed err=%v", err)
	}
	if summary.Failed > 0 {
		return summary, fmt.Errorf("subtitle repair failed count=%d", summary.Failed)
	}
	return summary, nil
}

func generateMissingOneOneFiveSubtitles(ctx context.Context, language string) (oneOneFiveSubtitleRepairSummary, error) {
	db, err := openVideoSourceDB()
	if err != nil {
		return oneOneFiveSubtitleRepairSummary{}, err
	}
	defer db.Close()
	rows, err := listOneOneFiveMissingSubtitleRows(db, language)
	if err != nil {
		return oneOneFiveSubtitleRepairSummary{}, err
	}
	summary := oneOneFiveSubtitleRepairSummary{Total: len(rows)}
	for index, row := range rows {
		info, _, ok := readVideoInfoFromDBByQuery(db, "video_id", row.Info.ID)
		if !ok {
			summary.Failed++
			summary.Failures = append(summary.Failures, fmt.Sprintf("%s: video not found", row.Info.ID))
			continue
		}
		log.Printf("[VIDEO_PREMEDIA][ALIST] missing subtitle generation progress=%d/%d id=%s path=%s", index+1, len(rows), info.ID, info.RelativePath)
		sourceKind, err := repairOneOneFiveSubtitle(ctx, info, language)
		if err != nil {
			summary.Failed++
			summary.Failures = append(summary.Failures, fmt.Sprintf("%s: %v", info.ID, err))
			log.Printf("[VIDEO_PREMEDIA][ALIST] missing subtitle generation failed id=%s err=%v", info.ID, err)
			continue
		}
		summary.Updated++
		log.Printf("[VIDEO_PREMEDIA][ALIST] missing subtitle generation ready id=%s source=%s", info.ID, sourceKind)
	}
	if summary.Failed > 0 {
		return summary, fmt.Errorf("missing subtitle generation failed count=%d", summary.Failed)
	}
	return summary, nil
}

func listOneOneFiveMissingSubtitleRows(db *sql.DB, language string) ([]oneOneFiveSubtitleRepairRow, error) {
	allLanguages := isOneOneFiveSubtitleRepairAllLanguages(language)
	language = normalizeSubtitleLanguage(language)
	rows, err := db.Query(`
		SELECT video_id, ready_state, has_subtitle
		FROM videos
		WHERE deleted_at = ''
			AND source_kind = 'archive115'
			AND relative_path LIKE 'video/library/archive115/%'
			AND ready_state = 'ready'
			AND has_video = 1
			AND (
				has_subtitle = 0
				OR TRIM(subtitle_url) = ''
				OR subtitles_json = ''
				OR subtitles_json = '[]'
			)
		ORDER BY relative_path ASC`)
	if err != nil {
		return nil, err
	}
	type repairIDState struct {
		ID          string
		ReadyState  string
		HasSubtitle bool
	}
	items := []repairIDState{}
	for rows.Next() {
		var id string
		var readyState string
		var hasSubtitleInt int
		if err := rows.Scan(&id, &readyState, &hasSubtitleInt); err != nil {
			rows.Close()
			return nil, err
		}
		items = append(items, repairIDState{
			ID:          id,
			ReadyState:  strings.TrimSpace(readyState),
			HasSubtitle: hasSubtitleInt != 0,
		})
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	result := []oneOneFiveSubtitleRepairRow{}
	for _, item := range items {
		info, _, ok := readVideoInfoFromDBByQuery(db, "video_id", item.ID)
		if !ok || !isConcreteVideoRelativePath(info.RelativePath) {
			continue
		}
		if !allLanguages && language != "" && language != "und" && normalizeSubtitleLanguage(info.SourceLanguage) != language {
			continue
		}
		if _, ok := alistEpisodeTargetFromVideoInfo(info); !ok {
			continue
		}
		result = append(result, oneOneFiveSubtitleRepairRow{
			Info:        info,
			ReadyState:  item.ReadyState,
			HasSubtitle: item.HasSubtitle,
		})
	}
	return result, nil
}

func listOneOneFiveSubtitleRepairRows(db *sql.DB, language string, allLanguages bool) ([]oneOneFiveSubtitleRepairRow, error) {
	language = normalizeSubtitleLanguage(language)
	rows, err := db.Query(`
		SELECT video_id, ready_state, has_subtitle
		FROM videos
		WHERE deleted_at = ''
			AND source_kind = 'archive115'
			AND relative_path LIKE 'video/library/archive115/%'
		ORDER BY relative_path ASC`)
	if err != nil {
		return nil, err
	}
	type repairIDState struct {
		ID          string
		ReadyState  string
		HasSubtitle bool
	}
	items := []repairIDState{}
	for rows.Next() {
		var id string
		var readyState string
		var hasSubtitleInt int
		if err := rows.Scan(&id, &readyState, &hasSubtitleInt); err != nil {
			rows.Close()
			return nil, err
		}
		items = append(items, repairIDState{
			ID:          id,
			ReadyState:  strings.TrimSpace(readyState),
			HasSubtitle: hasSubtitleInt != 0,
		})
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	result := []oneOneFiveSubtitleRepairRow{}
	for _, item := range items {
		info, _, ok := readVideoInfoFromDBByQuery(db, "video_id", item.ID)
		if !ok || !isConcreteVideoRelativePath(info.RelativePath) {
			continue
		}
		if !allLanguages && normalizeSubtitleLanguage(info.SourceLanguage) != language {
			continue
		}
		if _, ok := alistEpisodeTargetFromVideoInfo(info); !ok {
			continue
		}
		result = append(result, oneOneFiveSubtitleRepairRow{
			Info:        info,
			ReadyState:  item.ReadyState,
			HasSubtitle: item.HasSubtitle,
		})
	}
	return result, nil
}

func isOneOneFiveSubtitleRepairAllLanguages(language string) bool {
	switch strings.ToLower(strings.TrimSpace(language)) {
	case "*", "all", "any", "全部", "所有":
		return true
	default:
		return false
	}
}

func filterOneOneFiveASRSubtitleRepairRows(ctx context.Context, rows []oneOneFiveSubtitleRepairRow) []oneOneFiveSubtitleRepairRow {
	filtered := make([]oneOneFiveSubtitleRepairRow, 0, len(rows))
	for index, row := range rows {
		if isOneOneFivePendingSubtitleRepair(row) {
			filtered = append(filtered, row)
			continue
		}
		if ok, err := isOneOneFiveASRGeneratedSubtitle(ctx, row.Info); err != nil {
			log.Printf("[VIDEO_PREMEDIA][ALIST] subtitle repair asr marker check failed id=%s subtitle=%s err=%v", row.Info.ID, row.Info.SubtitleURL, err)
		} else if ok {
			filtered = append(filtered, row)
		}
		if (index+1)%25 == 0 || index+1 == len(rows) {
			log.Printf("[VIDEO_PREMEDIA][ALIST] subtitle repair asr-only scan progress=%d/%d selected=%d", index+1, len(rows), len(filtered))
		}
	}
	log.Printf("[VIDEO_PREMEDIA][ALIST] subtitle repair asr-only selected total=%d from=%d", len(filtered), len(rows))
	return filtered
}

func isOneOneFivePendingSubtitleRepair(row oneOneFiveSubtitleRepairRow) bool {
	return strings.TrimSpace(row.ReadyState) == "subtitle_repairing" &&
		!row.HasSubtitle &&
		strings.TrimSpace(row.Info.SubtitleURL) == ""
}

func isOneOneFiveASRGeneratedSubtitle(ctx context.Context, info videoInfo) (bool, error) {
	subtitleRelative := cleanAListRelativePath(info.SubtitleURL)
	if subtitleRelative == "" {
		return false, nil
	}
	data, err := readAListRelativePrefix(ctx, subtitleRelative, 64*1024, 15*time.Second)
	if err != nil {
		return false, err
	}
	return containsGeneratedSubtitleTimingMarker(data), nil
}

func readAListRelativePrefix(ctx context.Context, relative string, maxBytes int64, timeout time.Duration) ([]byte, error) {
	url, err := alistWebDAVURLForRelative(relative)
	if err != nil {
		return nil, err
	}
	requestCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(requestCtx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(alistUsername(), alistPassword())
	if maxBytes > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=0-%d", maxBytes-1))
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("alist webdav prefix get http status=%d body=%s", resp.StatusCode, summarizeText(string(body), 500))
	}
	if maxBytes <= 0 {
		maxBytes = 64 * 1024
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes))
	if err != nil {
		return nil, err
	}
	return data, nil
}

func containsGeneratedSubtitleTimingMarker(data []byte) bool {
	return bytes.Contains(data, []byte("NOTE FocusLock-ASR-Timing:"))
}

func sortOneOneFiveSubtitleRepairRows(rows []oneOneFiveSubtitleRepairRow, config oneOneFiveAssetRepairQueueConfig) []oneOneFiveSubtitleRepairRow {
	assetRows := make([]alistAssetRepairRow, 0, len(rows))
	byID := map[string]oneOneFiveSubtitleRepairRow{}
	for _, row := range rows {
		assetRows = append(assetRows, alistAssetRepairRow{Info: row.Info})
		byID[row.Info.ID] = row
	}
	assetRows = filterAndSortOneOneFiveAssetRepairRows(assetRows, config)
	sorted := make([]oneOneFiveSubtitleRepairRow, 0, len(assetRows))
	for _, row := range assetRows {
		if original, ok := byID[row.Info.ID]; ok {
			sorted = append(sorted, original)
		}
	}
	return sorted
}

func markOneOneFiveSubtitleRepairRowNotReady(db *sql.DB, videoID string) error {
	_, err := db.Exec(`
			UPDATE videos
			SET ready_state = 'subtitle_repairing',
				subtitle_url = '',
				subtitle_candidates_json = '[]',
				subtitles_json = '[]',
				subtitle_source_kind = '',
				has_subtitle = 0,
				db_updated_at = ?
			WHERE deleted_at = '' AND video_id = ?`, time.Now().Format(time.RFC3339), videoID)
	if err != nil {
		return fmt.Errorf("mark subtitle repair not ready failed id=%s: %w", videoID, err)
	}
	return nil
}

func markOneOneFiveSubtitleRepairFailed(db *sql.DB, videoID string) error {
	_, err := db.Exec(`
		UPDATE videos
		SET ready_state = 'subtitle_repair_failed',
			has_subtitle = 0,
			db_updated_at = ?
		WHERE deleted_at = '' AND video_id = ?`, time.Now().Format(time.RFC3339), videoID)
	return err
}

func repairOneOneFiveSubtitle(ctx context.Context, existing videoInfo, language string) (string, error) {
	return repairOneOneFiveSubtitleWithOptions(ctx, existing, language, oneOneFiveSubtitleRepairOptions{})
}

func repairOneOneFiveSubtitleWithOptions(ctx context.Context, existing videoInfo, language string, options oneOneFiveSubtitleRepairOptions) (string, error) {
	target, ok := alistEpisodeTargetFromVideoInfo(existing)
	if !ok {
		return "", fmt.Errorf("invalid archive relative path id=%s path=%s", existing.ID, existing.RelativePath)
	}
	processingURL, err := alistWebDAVURLForRelative(target.VideoRelative)
	if err != nil {
		return "", err
	}
	duration, err := probeVideoDurationSeconds(processingURL)
	if err != nil {
		return "", fmt.Errorf("duration_probe_failed path=%s: %w", target.VideoRelative, err)
	}
	durationSeconds := int64(math.Round(duration))
	if durationSeconds <= 0 && duration > 0 {
		durationSeconds = 1
	}
	if durationSeconds <= 0 {
		return "", fmt.Errorf("duration_probe_failed path=%s: non-positive duration %.3f", target.VideoRelative, duration)
	}
	thumbnailRelative, err := ensureAListEpisodeThumbnail(ctx, target, processingURL)
	if err != nil {
		return "", err
	}
	probeStarted := time.Now()
	mediaInfo, err := probeEmbeddedMediaInfo(processingURL)
	if err != nil {
		log.Printf("[VIDEO_PREMEDIA][ALIST] subtitle repair media probe failed id=%s path=%s durationMs=%d err=%v", target.EpisodeID, target.VideoRelative, time.Since(probeStarted).Milliseconds(), err)
		return "", fmt.Errorf("media_probe_failed path=%s: %w", target.VideoRelative, err)
	}
	sourceLanguage := ""
	if !isOneOneFiveSubtitleRepairAllLanguages(language) {
		sourceLanguage = normalizeSubtitleLanguage(language)
	}
	if sourceLanguage == "" || sourceLanguage == "und" {
		sourceLanguage = normalizeSubtitleLanguage(existing.SourceLanguage)
	}
	if sourceLanguage == "" || sourceLanguage == "und" {
		sourceLanguage = resolveAListEpisodeSourceLanguage(alistPreMediaVideo{}, target, mediaInfo)
	}
	if sourceLanguage == "" || sourceLanguage == "und" {
		return "", fmt.Errorf("source_language_missing path=%s", target.VideoRelative)
	}
	target.SourceLanguageHint = sourceLanguage
	subtitleRelative, subtitleFormat, sourceKind, err := generateForcedAListEpisodeSubtitleWithOptions(ctx, target, processingURL, mediaInfo, sourceLanguage, existing, options)
	if err != nil {
		return "", err
	}
	episodeDir := filepath.ToSlash(filepath.Dir(target.VideoRelative))
	info := buildAListEpisodeVideoInfo(target, alistEpisodeAssets{
		Duration:          durationSeconds,
		SourceLanguage:    sourceLanguage,
		ThumbnailRelative: thumbnailRelative,
		SubtitleRelative:  subtitleRelative,
		SubtitleLanguage:  sourceLanguage,
		SubtitleFormat:    subtitleFormat,
		SubtitleSource:    sourceKind,
	}, episodeDir)
	if strings.TrimSpace(existing.ID) != "" {
		info.ID = existing.ID
	}
	if _, err := registerReadyAListVideo(ctx, info, publishedAListVideoAssets{
		VideoRelative:     target.VideoRelative,
		ThumbnailRelative: thumbnailRelative,
		SubtitleRelative:  subtitleRelative,
		SubtitleLanguage:  sourceLanguage,
		SubtitleFormat:    subtitleFormat,
		SubtitleSource:    sourceKind,
	}, []string{info.SourceURL}); err != nil {
		return "", err
	}
	return sourceKind, nil
}

func generateForcedAListEpisodeSubtitle(ctx context.Context, target alistEpisodeTarget, videoURL string, mediaInfo embeddedMediaInfo, sourceLanguage string, existing videoInfo) (string, string, string, error) {
	return generateForcedAListEpisodeSubtitleWithOptions(ctx, target, videoURL, mediaInfo, sourceLanguage, existing, oneOneFiveSubtitleRepairOptions{})
}

func generateForcedAListEpisodeSubtitleWithOptions(ctx context.Context, target alistEpisodeTarget, videoURL string, mediaInfo embeddedMediaInfo, sourceLanguage string, existing videoInfo, options oneOneFiveSubtitleRepairOptions) (string, string, string, error) {
	baseDir := filepath.ToSlash(filepath.Dir(target.VideoRelative))
	if options.SidecarTimelineAgent {
		if candidate, ok := registeredTimelineSubtitleCandidate(existing, target); ok {
			return generateAListSidecarTimelineAgentSubtitle(ctx, target, videoURL, mediaInfo, sourceLanguage, existing, candidate, baseDir)
		}
		candidate, ok, err := findAListEpisodeTimelineAgentSidecarSubtitle(ctx, target)
		if err != nil {
			return "", "", "", err
		}
		if ok {
			return generateAListSidecarTimelineAgentSubtitle(ctx, target, videoURL, mediaInfo, sourceLanguage, existing, candidate, baseDir)
		}
		return "", "", "", fmt.Errorf("timeline_source_missing id=%s path=%s", target.EpisodeID, target.VideoRelative)
	}
	if candidates, err := findAListEpisodeOriginalSidecarSubtitleCandidates(ctx, target); err != nil {
		return "", "", "", err
	} else if len(candidates) > 0 {
		tempDir, err := os.MkdirTemp("", "focuslock-subtitle-repair-sidecar-*")
		if err != nil {
			return "", "", "", err
		}
		defer os.RemoveAll(tempDir)
		subtitlePath, subtitleFormat, _, ok := prepareAListEpisodeDirectSidecarSubtitleLocal(ctx, candidates, target, sourceLanguage, tempDir)
		if ok {
			relative := joinAListRelative(baseDir, target.EpisodeID+"."+subtitleFormat)
			if err := alistUploadFile(ctx, subtitlePath, relative); err != nil {
				return "", "", "", fmt.Errorf("subtitle_upload_failed id=%s: %w", target.EpisodeID, err)
			}
			if _, err := verifyAListNonEmptyRelative(ctx, relative); err != nil {
				return "", "", "", fmt.Errorf("subtitle_validation_failed id=%s: %w", target.EpisodeID, err)
			}
			return relative, subtitleFormat, "sidecar", nil
		}
	}
	tempDir, err := os.MkdirTemp("", "focuslock-subtitle-repair-*")
	if err != nil {
		return "", "", "", err
	}
	defer os.RemoveAll(tempDir)
	if track := selectOriginalEmbeddedTextSubtitle(mediaInfo, sourceLanguage); track != nil {
		extracted, err := extractEmbeddedSubtitleRun(videoURL, tempDir, target.EpisodeID, *track, sourceLanguage)
		if err != nil {
			log.Printf("[VIDEO_PREMEDIA][ALIST] subtitle repair embedded extract failed; fallback to ASR id=%s stream=%d lang=%s codec=%s err=%v", target.EpisodeID, track.Index, track.Language, track.Codec, err)
		} else {
			detected, detectErr := detectLocalSubtitleContentLanguage(extracted)
			if detectErr != nil {
				log.Printf("[VIDEO_PREMEDIA][ALIST] subtitle repair embedded language detect failed; fallback to ASR id=%s stream=%d err=%v", target.EpisodeID, track.Index, detectErr)
			} else if aListDetectedSubtitleLanguageCompatible(sourceLanguage, detected) {
				relative := joinAListRelative(baseDir, target.EpisodeID+".srt")
				if err := alistUploadFile(ctx, extracted, relative); err != nil {
					return "", "", "", fmt.Errorf("subtitle_upload_failed id=%s: %w", target.EpisodeID, err)
				}
				if _, err := verifyAListNonEmptyRelative(ctx, relative); err != nil {
					return "", "", "", fmt.Errorf("subtitle_validation_failed id=%s: %w", target.EpisodeID, err)
				}
				return relative, "srt", "embedded", nil
			} else {
				log.Printf("[VIDEO_PREMEDIA][ALIST] subtitle repair embedded rejected id=%s stream=%d detected=%s target=%s", target.EpisodeID, track.Index, detected, normalizeSubtitleLanguage(sourceLanguage))
			}
		}
	}
	if !generatedSubtitlesEnabled() {
		return "", "", "", fmt.Errorf("generated_subtitles_disabled id=%s", target.EpisodeID)
	}
	if !mediaInfo.HasAudio {
		return "", "", "", fmt.Errorf("no_audio_stream id=%s path=%s", target.EpisodeID, target.VideoRelative)
	}
	info := existing
	if strings.TrimSpace(info.ID) == "" {
		info = buildAListEpisodeVideoInfo(target, alistEpisodeAssets{SourceLanguage: sourceLanguage}, baseDir)
	}
	info.SourceLanguage = sourceLanguage
	asrPath, subtitleSource, err := generateAListASRSubtitleRun(videoURL, tempDir, target.EpisodeID, sourceLanguage, mediaInfo, info)
	if err != nil {
		return "", "", "", err
	}
	relative := joinAListRelative(baseDir, target.EpisodeID+".vtt")
	if err := alistUploadFile(ctx, asrPath, relative); err != nil {
		return "", "", "", fmt.Errorf("subtitle_upload_failed id=%s: %w", target.EpisodeID, err)
	}
	if _, err := verifyAListNonEmptyRelative(ctx, relative); err != nil {
		return "", "", "", fmt.Errorf("subtitle_validation_failed id=%s: %w", target.EpisodeID, err)
	}
	return relative, "vtt", subtitleSource, nil
}

func registeredTimelineSubtitleCandidate(info videoInfo, target alistEpisodeTarget) (alistEpisodeSidecarSubtitleCandidate, bool) {
	relative := cleanAListRelativePath(info.SubtitleURL)
	if relative == "" {
		return alistEpisodeSidecarSubtitleCandidate{}, false
	}
	ext := strings.ToLower(filepath.Ext(relative))
	if !isAListTextSidecarSubtitleExtension(ext) {
		return alistEpisodeSidecarSubtitleCandidate{}, false
	}
	return alistEpisodeSidecarSubtitleCandidate{
		Relative: relative,
		Name:     filepath.Base(relative),
		Format:   strings.TrimPrefix(ext, "."),
		Score:    aListSidecarSubtitleMatchScore(filepath.Base(relative), target.VideoRelative, target),
	}, true
}

func findAListEpisodeTimelineAgentSidecarSubtitle(ctx context.Context, target alistEpisodeTarget) (alistEpisodeSidecarSubtitleCandidate, bool, error) {
	return findAListEpisodeAnyOriginalSidecarSubtitle(ctx, target)
}

func findAListEpisodeAnyOriginalSidecarSubtitle(ctx context.Context, target alistEpisodeTarget) (alistEpisodeSidecarSubtitleCandidate, bool, error) {
	baseDir := filepath.ToSlash(filepath.Dir(target.VideoRelative))
	entries, err := listAListRelative(ctx, baseDir)
	if err != nil {
		if isAListNotFoundError(err) {
			return alistEpisodeSidecarSubtitleCandidate{}, false, nil
		}
		return alistEpisodeSidecarSubtitleCandidate{}, false, fmt.Errorf("subtitle_list_failed id=%s dir=%s: %w", target.EpisodeID, baseDir, err)
	}
	filtered := make([]alistListEntry, 0, len(entries))
	for _, entry := range entries {
		if isAListPublishedEpisodeSubtitleName(entry.Name, target) {
			continue
		}
		filtered = append(filtered, entry)
	}
	candidate, ok := chooseAListEpisodeAnyTimelineSidecarSubtitle(target.VideoRelative, target, baseDir, filtered)
	return candidate, ok, nil
}

func findAListEpisodeRootSourceSidecarSubtitle(ctx context.Context, target alistEpisodeTarget) (alistEpisodeSidecarSubtitleCandidate, bool, error) {
	if target.VideoSize <= 0 {
		return alistEpisodeSidecarSubtitleCandidate{}, false, nil
	}
	rootEntries, err := alistListRemoteDirWithRefresh(ctx, alistRootPath(), true)
	if err != nil {
		return alistEpisodeSidecarSubtitleCandidate{}, false, fmt.Errorf("root_sidecar_list_failed id=%s: %w", target.EpisodeID, err)
	}
	for _, rootEntry := range rootEntries {
		if !rootEntry.IsDir || !isAListEpisodeRootSourceDirCandidate(rootEntry.Name) {
			continue
		}
		sourceDir := cleanAListRelativePath(rootEntry.Name)
		entries, err := listAListRelative(ctx, sourceDir)
		if err != nil {
			log.Printf("[VIDEO_PREMEDIA][ALIST] root sidecar source list skipped id=%s dir=%s err=%v", target.EpisodeID, sourceDir, err)
			continue
		}
		if candidate, ok := chooseAListEpisodeTimelineSidecarBySourceVideoSize(sourceDir, target.VideoSize, entries); ok {
			return candidate, true, nil
		}
	}
	return alistEpisodeSidecarSubtitleCandidate{}, false, nil
}

func isAListEpisodeRootSourceDirCandidate(name string) bool {
	name = strings.TrimSpace(name)
	if name == "" {
		return false
	}
	switch name {
	case "video", "preMedias":
		return false
	default:
		return !strings.HasPrefix(name, ".")
	}
}

func chooseAListEpisodeTimelineSidecarBySourceVideoSize(dir string, videoSize int64, entries []alistListEntry) (alistEpisodeSidecarSubtitleCandidate, bool) {
	if videoSize <= 0 {
		return alistEpisodeSidecarSubtitleCandidate{}, false
	}
	videoStems := map[string]bool{}
	for _, entry := range entries {
		if entry.IsDir || entry.Size != videoSize || !isVideoFileName(entry.Name) {
			continue
		}
		stem := strings.TrimSuffix(entry.Name, filepath.Ext(entry.Name))
		if stem != "" {
			videoStems[stem] = true
		}
	}
	if len(videoStems) == 0 {
		return alistEpisodeSidecarSubtitleCandidate{}, false
	}
	candidates := []alistEpisodeSidecarSubtitleCandidate{}
	for _, entry := range entries {
		if entry.IsDir || !isAListTextSidecarSubtitleExtension(filepath.Ext(entry.Name)) {
			continue
		}
		stem := strings.TrimSuffix(entry.Name, filepath.Ext(entry.Name))
		for videoStem := range videoStems {
			if stem == videoStem || strings.HasPrefix(stem, videoStem+".") || strings.HasPrefix(stem, videoStem+"_") || strings.HasPrefix(stem, videoStem+"-") {
				candidates = append(candidates, alistEpisodeSidecarSubtitleCandidate{
					Relative: joinAListRelative(dir, entry.Name),
					Name:     entry.Name,
					Format:   strings.TrimPrefix(strings.ToLower(filepath.Ext(entry.Name)), "."),
					Size:     entry.Size,
					Score:    aListTimelineSidecarSubtitleScore(entry.Name),
				})
				break
			}
		}
	}
	if len(candidates) == 0 {
		return alistEpisodeSidecarSubtitleCandidate{}, false
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].Score != candidates[j].Score {
			return candidates[i].Score > candidates[j].Score
		}
		return candidates[i].Name < candidates[j].Name
	})
	return candidates[0], true
}

func chooseAListEpisodeAnyTimelineSidecarSubtitle(videoRelative string, target alistEpisodeTarget, dir string, entries []alistListEntry) (alistEpisodeSidecarSubtitleCandidate, bool) {
	candidates := []alistEpisodeSidecarSubtitleCandidate{}
	for _, entry := range entries {
		if entry.IsDir || !isAListTextSidecarSubtitleExtension(filepath.Ext(entry.Name)) {
			continue
		}
		score := aListSidecarSubtitleMatchScore(entry.Name, videoRelative, target)
		if score < 0 {
			continue
		}
		candidates = append(candidates, alistEpisodeSidecarSubtitleCandidate{
			Relative: joinAListRelative(dir, entry.Name),
			Name:     entry.Name,
			Format:   strings.TrimPrefix(strings.ToLower(filepath.Ext(entry.Name)), "."),
			Size:     entry.Size,
			Score:    score,
		})
	}
	if len(candidates) == 0 {
		return alistEpisodeSidecarSubtitleCandidate{}, false
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].Score != candidates[j].Score {
			return candidates[i].Score < candidates[j].Score
		}
		leftPriority := aListSidecarSubtitleFormatPriority(candidates[i].Format)
		rightPriority := aListSidecarSubtitleFormatPriority(candidates[j].Format)
		if leftPriority != rightPriority {
			return leftPriority < rightPriority
		}
		return candidates[i].Name < candidates[j].Name
	})
	return candidates[0], true
}

func aListTimelineSidecarSubtitleScore(name string) int {
	lower := strings.ToLower(name)
	score := 1
	if strings.Contains(lower, ".chs.") || strings.Contains(lower, ".zh-cn.") || strings.Contains(lower, ".zh-hans.") || strings.Contains(lower, ".sc.") {
		score += 10
	}
	switch aListSidecarSubtitleFormatPriority(filepath.Ext(name)) {
	case 0:
		score += 3
	case 1:
		score += 2
	case 2, 3:
		score += 1
	}
	return score
}

func generateAListSidecarTimelineAgentSubtitle(ctx context.Context, target alistEpisodeTarget, videoURL string, mediaInfo embeddedMediaInfo, sourceLanguage string, existing videoInfo, candidate alistEpisodeSidecarSubtitleCandidate, baseDir string) (string, string, string, error) {
	tempDir, err := os.MkdirTemp("", "focuslock-subtitle-repair-timeline-agent-*")
	if err != nil {
		return "", "", "", err
	}
	defer os.RemoveAll(tempDir)
	finalPath, subtitleFormat, sourceKind, err := generateAListSidecarTimelineAgentSubtitleLocal(ctx, target, videoURL, mediaInfo, sourceLanguage, existing, candidate, tempDir, baseDir)
	if err != nil {
		return "", "", "", err
	}
	relative := joinAListRelative(baseDir, target.EpisodeID+"."+subtitleFormat)
	if err := alistUploadFile(ctx, finalPath, relative); err != nil {
		return "", "", "", fmt.Errorf("subtitle_upload_failed id=%s: %w", target.EpisodeID, err)
	}
	if _, err := verifyAListNonEmptyRelative(ctx, relative); err != nil {
		return "", "", "", fmt.Errorf("subtitle_validation_failed id=%s: %w", target.EpisodeID, err)
	}
	return relative, subtitleFormat, sourceKind, nil
}

func generateAListSidecarTimelineAgentSubtitleLocal(ctx context.Context, target alistEpisodeTarget, videoURL string, mediaInfo embeddedMediaInfo, sourceLanguage string, existing videoInfo, candidate alistEpisodeSidecarSubtitleCandidate, tempDir string, baseDir string) (string, string, string, error) {
	if !generatedSubtitlesEnabled() {
		return "", "", "", fmt.Errorf("generated_subtitles_disabled id=%s", target.EpisodeID)
	}
	if !mediaInfo.HasAudio {
		return "", "", "", fmt.Errorf("no_audio_stream id=%s path=%s", target.EpisodeID, target.VideoRelative)
	}
	sidecarPath, _, err := prepareAListEpisodeSidecarSubtitleLocal(ctx, candidate, target, tempDir)
	if err != nil {
		return "", "", "", fmt.Errorf("sidecar_timeline_prepare_failed id=%s path=%s: %w", target.EpisodeID, candidate.Relative, err)
	}
	info := existing
	if strings.TrimSpace(info.ID) == "" {
		info = buildAListEpisodeVideoInfo(target, alistEpisodeAssets{SourceLanguage: sourceLanguage}, baseDir)
	}
	info.SourceLanguage = sourceLanguage
	asrPath, _, err := generateAListASRSubtitleRun(videoURL, tempDir, target.EpisodeID, sourceLanguage, mediaInfo, info)
	if err != nil {
		return "", "", "", err
	}
	rebuiltText, sourceKind, err := rebuildSidecarTimelineSubtitleWithASRRun(sidecarPath, asrPath, info, sourceLanguage)
	if err != nil {
		return "", "", "", fmt.Errorf("sidecar_timeline_agent_failed id=%s: %w", target.EpisodeID, err)
	}
	finalPath := filepath.Join(tempDir, target.EpisodeID+".sidecar-timeline-agent.vtt")
	if err := os.WriteFile(finalPath, []byte(rebuiltText), 0o644); err != nil {
		return "", "", "", err
	}
	log.Printf("[VIDEO_PREMEDIA][ALIST] sidecar timeline subtitle generated id=%s source=%s", target.EpisodeID, candidate.Relative)
	return finalPath, "vtt", sourceKind, nil
}

func generateAListEmbeddedTimelineAgentSubtitle(ctx context.Context, target alistEpisodeTarget, videoURL string, mediaInfo embeddedMediaInfo, sourceLanguage string, existing videoInfo, track embeddedSubtitleTrack, baseDir string) (string, string, string, error) {
	tempDir, err := os.MkdirTemp("", "focuslock-subtitle-repair-timeline-agent-*")
	if err != nil {
		return "", "", "", err
	}
	defer os.RemoveAll(tempDir)
	finalPath, subtitleFormat, sourceKind, err := generateAListEmbeddedTimelineAgentSubtitleLocal(target, videoURL, mediaInfo, sourceLanguage, existing, track, tempDir, baseDir)
	if err != nil {
		return "", "", "", err
	}
	relative := joinAListRelative(baseDir, target.EpisodeID+"."+subtitleFormat)
	if err := alistUploadFile(ctx, finalPath, relative); err != nil {
		return "", "", "", fmt.Errorf("subtitle_upload_failed id=%s: %w", target.EpisodeID, err)
	}
	if _, err := verifyAListNonEmptyRelative(ctx, relative); err != nil {
		return "", "", "", fmt.Errorf("subtitle_validation_failed id=%s: %w", target.EpisodeID, err)
	}
	return relative, subtitleFormat, sourceKind, nil
}

func generateAListEmbeddedTimelineAgentSubtitleLocal(target alistEpisodeTarget, videoURL string, mediaInfo embeddedMediaInfo, sourceLanguage string, existing videoInfo, track embeddedSubtitleTrack, tempDir string, baseDir string) (string, string, string, error) {
	if !generatedSubtitlesEnabled() {
		return "", "", "", fmt.Errorf("generated_subtitles_disabled id=%s", target.EpisodeID)
	}
	if !mediaInfo.HasAudio {
		return "", "", "", fmt.Errorf("no_audio_stream id=%s path=%s", target.EpisodeID, target.VideoRelative)
	}
	timelinePath, err := extractEmbeddedSubtitleRun(videoURL, tempDir, target.EpisodeID+".timeline", track, track.Language)
	if err != nil {
		return "", "", "", fmt.Errorf("embedded_timeline_extract_failed id=%s stream=%d lang=%s codec=%s: %w", target.EpisodeID, track.Index, track.Language, track.Codec, err)
	}
	info := existing
	if strings.TrimSpace(info.ID) == "" {
		info = buildAListEpisodeVideoInfo(target, alistEpisodeAssets{SourceLanguage: sourceLanguage}, baseDir)
	}
	info.SourceLanguage = sourceLanguage
	asrPath, _, err := generateAListASRSubtitleRun(videoURL, tempDir, target.EpisodeID, sourceLanguage, mediaInfo, info)
	if err != nil {
		return "", "", "", err
	}
	rebuiltText, sourceKind, err := rebuildSidecarTimelineSubtitleWithASRRun(timelinePath, asrPath, info, sourceLanguage)
	if err != nil {
		return "", "", "", fmt.Errorf("embedded_timeline_agent_failed id=%s: %w", target.EpisodeID, err)
	}
	finalPath := filepath.Join(tempDir, target.EpisodeID+".embedded-timeline-agent.vtt")
	if err := os.WriteFile(finalPath, []byte(rebuiltText), 0o644); err != nil {
		return "", "", "", err
	}
	log.Printf("[VIDEO_PREMEDIA][ALIST] embedded timeline subtitle generated id=%s stream=%d lang=%s codec=%s", target.EpisodeID, track.Index, track.Language, track.Codec)
	return finalPath, "vtt", sourceKind, nil
}

func findAListEpisodeOriginalSidecarSubtitle(ctx context.Context, target alistEpisodeTarget) (alistEpisodeSidecarSubtitleCandidate, bool, error) {
	candidates, err := findAListEpisodeOriginalSidecarSubtitleCandidates(ctx, target)
	if err != nil {
		return alistEpisodeSidecarSubtitleCandidate{}, false, err
	}
	if len(candidates) == 0 {
		return alistEpisodeSidecarSubtitleCandidate{}, false, nil
	}
	return candidates[0], true, nil
}

func findAListEpisodeOriginalSidecarSubtitleCandidates(ctx context.Context, target alistEpisodeTarget) ([]alistEpisodeSidecarSubtitleCandidate, error) {
	baseDir := filepath.ToSlash(filepath.Dir(target.VideoRelative))
	entries, err := listAListRelative(ctx, baseDir)
	if err != nil {
		if isAListNotFoundError(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("subtitle_list_failed id=%s dir=%s: %w", target.EpisodeID, baseDir, err)
	}
	filtered := make([]alistListEntry, 0, len(entries))
	for _, entry := range entries {
		if isAListPublishedEpisodeSubtitleName(entry.Name, target) {
			continue
		}
		filtered = append(filtered, entry)
	}
	return chooseAListEpisodeSidecarSubtitleCandidates(target.VideoRelative, target, baseDir, filtered), nil
}

func isAListPublishedEpisodeSubtitleName(name string, target alistEpisodeTarget) bool {
	ext := strings.ToLower(filepath.Ext(name))
	if ext != ".srt" && ext != ".vtt" {
		return false
	}
	stem := strings.TrimSuffix(name, ext)
	videoStem := strings.TrimSuffix(filepath.Base(target.VideoRelative), filepath.Ext(target.VideoRelative))
	for _, base := range []string{target.EpisodeID, videoStem} {
		base = strings.TrimSpace(base)
		if base == "" {
			continue
		}
		if stem == base || strings.HasPrefix(stem, base+".") || strings.HasPrefix(stem, base+"-") || strings.HasPrefix(stem, base+"_") {
			return true
		}
	}
	return false
}

func updateOneOneFiveSubtitleRepairState(state oneOneFiveSubtitleRepairState, summary oneOneFiveSubtitleRepairSummary, currentID string, done bool) oneOneFiveSubtitleRepairState {
	state.UpdatedAt = time.Now().Format(time.RFC3339)
	state.Updated = summary.Updated
	state.Failed = summary.Failed
	state.CurrentID = currentID
	state.Failures = append([]string{}, summary.Failures...)
	state.Done = done
	return state
}

func writeOneOneFiveSubtitleRepairState(state oneOneFiveSubtitleRepairState) error {
	state.UpdatedAt = firstNonBlank(state.UpdatedAt, time.Now().Format(time.RFC3339))
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	path := oneOneFiveSubtitleRepairStatePath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

func oneOneFiveSubtitleRepairStatePath() string {
	if isVideoHubRepoRoot(repoRoot) {
		return filepath.Join(repoRoot, "server", "runtime", oneOneFiveSubtitleRepairStateFile)
	}
	return filepath.Join(runtimeDir, oneOneFiveSubtitleRepairStateFile)
}

func oneOneFiveAssetRepairRowKey(row alistAssetRepairRow) string {
	return firstNonBlank(row.Info.ID, cleanAListRelativePath(row.Info.RelativePath), cleanAListRelativePath(row.Info.VideoURL))
}

func repairOneOneFiveVideoAssetByID(ctx context.Context, videoID string) error {
	videoID = strings.TrimSpace(videoID)
	if videoID == "" {
		return fmt.Errorf("empty video id")
	}
	if info, ok := readOneOneFiveVideoInfoByID(videoID); ok {
		target, targetOK := alistEpisodeTargetFromVideoInfo(info)
		if !targetOK {
			return fmt.Errorf("invalid archive relative path id=%s path=%s", videoID, info.RelativePath)
		}
		if _, err := ensureAListEpisodeAssets(ctx, target, info); err != nil {
			return err
		}
		return nil
	}
	targets, err := collectAListArchiveVideoTargets(ctx)
	if err != nil {
		return err
	}
	for _, target := range targets {
		if target.EpisodeID != videoID {
			continue
		}
		if _, err := ensureAListEpisodeAssets(ctx, target, videoInfo{}); err != nil {
			return err
		}
		return nil
	}
	return fmt.Errorf("115 archive video not found id=%s", videoID)
}

func readOneOneFiveVideoInfoByID(videoID string) (videoInfo, bool) {
	db, err := openVideoSourceDB()
	if err != nil {
		return videoInfo{}, false
	}
	defer db.Close()
	info, _, ok := readVideoInfoFromDBByQuery(db, "video_id", videoID)
	if !ok || !strings.HasPrefix(cleanAListRelativePath(info.RelativePath), "video/library/archive115/") {
		return videoInfo{}, false
	}
	return info, true
}

func repairAListEpisodeMetadata(info videoInfo, target alistEpisodeTarget) (bool, error) {
	if !needsAListEpisodeMetadataRepair(info, target) {
		return false, nil
	}
	standardized := info
	applyAListEpisodeStandardMetadata(&standardized, target)
	if err := upsertVideoInfoRecord(standardized, target.VideoRelative, []string{standardized.SourceURL}, "ready"); err != nil {
		return false, err
	}
	return true, nil
}

func applyAListEpisodeStandardMetadata(info *videoInfo, target alistEpisodeTarget) {
	seriesName := firstNonBlank(strings.TrimSpace(target.SeriesName), strings.TrimSpace(target.SeriesSlug))
	info.Title = aListEpisodeAssetStem(target)
	info.Uploader = seriesName
	info.SourceTitle = seriesName
	info.SourceURL = localSeriesSourceURL(seriesName)
	info.VideoURL = target.VideoRelative
	info.VideoURLCandidates = []string{info.VideoURL}
	info.RelativePath = target.VideoRelative
	if info.UploadDate == "" {
		info.UploadDate = time.Now().Format("20060102")
	}
	if info.UpdatedAt == "" {
		info.UpdatedAt = time.Now().Format(time.RFC3339)
	}
	if info.DownloadedAt == "" {
		info.DownloadedAt = time.Now().Format(time.RFC3339)
	}
	*info = withVideoLibraryMetadata(*info)
}

func needsAListEpisodeMetadataRepair(info videoInfo, target alistEpisodeTarget) bool {
	expectedVideoURL := target.VideoRelative
	seriesName := firstNonBlank(strings.TrimSpace(target.SeriesName), strings.TrimSpace(target.SeriesSlug))
	return strings.TrimSpace(info.Title) != aListEpisodeAssetStem(target) ||
		strings.TrimSpace(info.Uploader) != seriesName ||
		strings.TrimSpace(info.SourceTitle) != seriesName ||
		strings.TrimSpace(info.SourceURL) != localSeriesSourceURL(seriesName) ||
		strings.TrimSpace(info.VideoURL) != expectedVideoURL
}

// renameOneOneFiveSeriesSlug republishes a 115 archive series that was registered
// under a degraded slug (produced by the legacy whitelist safeMediaFileStem) by
// recomputing the correct slug from originalName with the current blocklist logic.
// It renames the series directory and every episode subtree on AList, then
// rewrites every slug-bearing DB column (video_id, title, uploader, source_title,
// source_url, relative_path, and all video/thumbnail/subtitle path fields).
//
// oldSlug is the currently registered series slug (the degraded value).
// originalName is the original incoming series directory name, e.g.
// "響け！ユーフォニアム-s01".
func renameOneOneFiveSeriesSlug(ctx context.Context, oldSlug, originalName string) error {
	oldSlug = strings.TrimSpace(oldSlug)
	originalName = strings.TrimSpace(originalName)
	if oldSlug == "" || originalName == "" {
		return fmt.Errorf("rename 115 series slug requires non-empty oldSlug and originalName")
	}
	newSlug := standardPreMediaSeriesSlug(originalName)
	if newSlug == "" {
		return fmt.Errorf("cannot derive new series slug from originalName=%q", originalName)
	}
	if newSlug == oldSlug {
		log.Printf("[VIDEO_PREMEDIA][ALIST] rename skipped oldSlug=%s already correct", oldSlug)
		return nil
	}

	db, err := openVideoSourceDB()
	if err != nil {
		return err
	}
	defer db.Close()

	rows, err := db.Query(`
		SELECT video_id
		FROM videos
		WHERE deleted_at = ''
			AND uploader = ?
			AND relative_path LIKE 'video/library/archive115/%'
		ORDER BY relative_path ASC`, oldSlug)
	if err != nil {
		return fmt.Errorf("list series videos failed oldSlug=%s: %w", oldSlug, err)
	}
	var videoIDs []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		videoIDs = append(videoIDs, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if len(videoIDs) == 0 {
		return fmt.Errorf("no archive115 videos found for oldSlug=%s", oldSlug)
	}

	log.Printf("[VIDEO_PREMEDIA][ALIST] rename series slug oldSlug=%s newSlug=%s episodes=%d", oldSlug, newSlug, len(videoIDs))
	for _, videoID := range videoIDs {
		info, sourceRefs, ok := readVideoInfoFromDBByQuery(db, "video_id", videoID)
		if !ok {
			return fmt.Errorf("video not found during rename id=%s", videoID)
		}
		if err := renameOneOneFiveEpisodeSlug(ctx, info, sourceRefs, oldSlug, newSlug, db); err != nil {
			return fmt.Errorf("rename episode failed id=%s: %w", videoID, err)
		}
	}
	log.Printf("[VIDEO_PREMEDIA][ALIST] rename series slug completed oldSlug=%s newSlug=%s", oldSlug, newSlug)
	return nil
}

// regenerateOneOneFiveSeriesSubtitles regenerates subtitles for every episode
// of an archive115 series (matched by the uploader slug). It clears the stale
// subtitle on AList and in the DB, then re-runs ensureAListEpisodeAssets so the
// audio track is re-selected via resolvePreferredAudioLanguage (ja > en > zh)
// and a fresh subtitle is generated.
func regenerateOneOneFiveSeriesSubtitles(ctx context.Context, seriesSlug string) error {
	seriesSlug = strings.TrimSpace(seriesSlug)
	if seriesSlug == "" {
		return fmt.Errorf("regenerate 115 subtitles requires a non-empty series slug")
	}
	db, err := openVideoSourceDB()
	if err != nil {
		return err
	}
	defer db.Close()
	rows, err := db.Query(`
		SELECT video_id
		FROM videos
		WHERE deleted_at = ''
			AND uploader = ?
			AND relative_path LIKE 'video/library/archive115/%'
		ORDER BY relative_path ASC`, seriesSlug)
	if err != nil {
		return fmt.Errorf("list series videos failed slug=%s: %w", seriesSlug, err)
	}
	var videoIDs []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		videoIDs = append(videoIDs, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if len(videoIDs) == 0 {
		return fmt.Errorf("no archive115 videos found for slug=%s", seriesSlug)
	}
	log.Printf("[VIDEO_PREMEDIA][ALIST] regenerate subtitles slug=%s episodes=%d", seriesSlug, len(videoIDs))
	for index, videoID := range videoIDs {
		info, _, ok := readVideoInfoFromDBByQuery(db, "video_id", videoID)
		if !ok {
			return fmt.Errorf("video not found during subtitle regeneration id=%s", videoID)
		}
		target, targetOK := alistEpisodeTargetFromVideoInfo(info)
		if !targetOK {
			return fmt.Errorf("invalid archive relative path id=%s path=%s", videoID, info.RelativePath)
		}
		log.Printf("[VIDEO_PREMEDIA][ALIST] regenerate subtitle progress=%d/%d id=%s path=%s", index+1, len(videoIDs), videoID, info.RelativePath)
		if err := clearOneOneFiveEpisodeSubtitle(ctx, db, info, target); err != nil {
			return fmt.Errorf("clear subtitle failed id=%s: %w", videoID, err)
		}
		// Re-read the cleared info so ensureAListEpisodeAssets sees no subtitle/language and regenerates.
		info, _, _ = readVideoInfoFromDBByQuery(db, "video_id", videoID)
		if _, err := ensureAListEpisodeAssets(ctx, target, info); err != nil {
			return fmt.Errorf("subtitle regeneration failed id=%s: %w", videoID, err)
		}
	}
	log.Printf("[VIDEO_PREMEDIA][ALIST] regenerate subtitles completed slug=%s episodes=%d", seriesSlug, len(videoIDs))
	return nil
}

// clearOneOneFiveEpisodeSubtitle removes the episode subtitle file from AList and
// blanks the subtitle/source_language columns in the DB so a later repair pass
// regenerates them from scratch using the preferred audio language.
func clearOneOneFiveEpisodeSubtitle(ctx context.Context, db *sql.DB, info videoInfo, target alistEpisodeTarget) error {
	baseDir := filepath.ToSlash(filepath.Dir(target.VideoRelative))
	for _, ext := range []string{".srt", ".vtt"} {
		relative := joinAListRelative(baseDir, target.EpisodeID+ext)
		if err := alistDeleteRelative(ctx, relative); err != nil {
			if !isAListNotFoundError(err) {
				return fmt.Errorf("delete subtitle failed id=%s path=%s: %w", target.EpisodeID, relative, err)
			}
		}
	}
	if _, err := db.Exec(`
		UPDATE videos
		SET source_language = '',
			subtitle_url = '',
			subtitle_candidates_json = '[]',
			subtitles_json = '[]',
			has_subtitle = 0,
			db_updated_at = ?
		WHERE deleted_at = '' AND video_id = ?`, time.Now().Format(time.RFC3339), info.ID); err != nil {
		return fmt.Errorf("clear subtitle db failed id=%s: %w", info.ID, err)
	}
	uncacheAListRawURL(joinAListRelative(baseDir, target.EpisodeID+".srt"))
	uncacheAListRawURL(joinAListRelative(baseDir, target.EpisodeID+".vtt"))
	return nil
}

// renameOneOneFiveEpisodeSlug moves one episode from oldSlug to newSlug on AList
// and rewrites its DB row. The episode video, thumbnail and subtitle files are
// renamed together with their enclosing episode directory and the series root.
func renameOneOneFiveEpisodeSlug(ctx context.Context, info videoInfo, sourceRefs []string, oldSlug, newSlug string, db *sql.DB) error {
	oldVideoID := strings.TrimSpace(info.ID)
	if oldVideoID == "" {
		return fmt.Errorf("empty video id")
	}
	episodeNumber := episodeNumberFromEpisodeID(oldVideoID)
	if episodeNumber <= 0 {
		return fmt.Errorf("cannot parse episode number from video id=%s", oldVideoID)
	}
	newEpisodeID := standardPreMediaEpisodeID(newSlug, episodeNumber)

	oldRelative := cleanAListRelativePath(info.RelativePath)
	if oldRelative == "" {
		oldRelative = cleanAListRelativePath(info.VideoURL)
	}
	if !strings.HasPrefix(oldRelative, videoArchive115RootRelative+"/") {
		return fmt.Errorf("relative path not under archive115 id=%s path=%s", oldVideoID, oldRelative)
	}
	// relative layout: video/library/archive115/<oldSlug>/<oldEpisodeID>/<oldEpisodeID>.<ext>
	stripped := strings.TrimPrefix(oldRelative, videoArchive115RootRelative+"/")
	parts := strings.SplitN(stripped, "/", 3)
	if len(parts) < 3 {
		return fmt.Errorf("unexpected relative path layout id=%s path=%s", oldVideoID, oldRelative)
	}
	ext := strings.ToLower(filepath.Ext(parts[2]))
	if ext == "" {
		return fmt.Errorf("missing video extension id=%s path=%s", oldVideoID, oldRelative)
	}

	newVideoRelative := joinAListRelative(videoArchive115RootRelative, newSlug, newEpisodeID, newEpisodeID+ext)
	newThumbnailRelative := joinAListRelative(videoArchive115RootRelative, newSlug, newEpisodeID, newEpisodeID+".jpg")
	newSubtitleRelative := joinAListRelative(videoArchive115RootRelative, newSlug, newEpisodeID, newEpisodeID+".vtt")

	oldEpisodeDir := joinAListRelative(videoArchive115RootRelative, oldSlug, oldVideoID)
	newEpisodeDir := joinAListRelative(videoArchive115RootRelative, newSlug, newEpisodeID)
	// Original on-disk filenames inside the episode dir use the old episode id as
	// the stem (e.g. 響-s01-ep01.mkv). After the directory MOVE they keep that stem,
	// so we rename each asset file to the new episode id stem afterwards.
	oldVideoFileRelative := joinAListRelative(videoArchive115RootRelative, oldSlug, oldVideoID, oldVideoID+ext)
	// Stray assets stored outside the episode dir in legacy layouts.
	oldThumbnailRelative := cleanAListRelativePath(firstNonBlank(info.ThumbnailURL, strings.Join(info.ThumbnailURLCandidates, "")))
	oldSubtitleRelative := cleanAListRelativePath(firstNonBlank(info.SubtitleURL, strings.Join(info.SubtitleURLCandidates, "")))

	// 1) Move the episode directory; AList MOVE relocates the whole subtree
	//    (video + thumbnail + subtitle files together) when they share one parent.
	if oldEpisodeDir != newEpisodeDir {
		if err := alistMoveRelative(ctx, oldEpisodeDir, newEpisodeDir); err != nil {
			return fmt.Errorf("move episode dir failed %s -> %s: %w", oldEpisodeDir, newEpisodeDir, err)
		}
	}
	// 2) Rename the asset files inside the moved episode dir to the new stem.
	//    After step 1 the files live under newEpisodeDir but keep the old stem.
	movedVideoFile := joinAListRelative(videoArchive115RootRelative, newSlug, newEpisodeID, oldVideoID+ext)
	if movedVideoFile != newVideoRelative {
		if err := alistMoveRelative(ctx, movedVideoFile, newVideoRelative); err != nil {
			return fmt.Errorf("rename video file failed: %w", err)
		}
	}
	movedThumbnailFile := joinAListRelative(videoArchive115RootRelative, newSlug, newEpisodeID, oldVideoID+".jpg")
	if movedThumbnailFile != newThumbnailRelative {
		if err := alistMoveRelative(ctx, movedThumbnailFile, newThumbnailRelative); err != nil {
			log.Printf("[VIDEO_PREMEDIA][ALIST] rename thumbnail file best-effort failed id=%s err=%v", oldVideoID, err)
		}
	}
	movedSubtitleFile := joinAListRelative(videoArchive115RootRelative, newSlug, newEpisodeID, oldVideoID+".vtt")
	if movedSubtitleFile != newSubtitleRelative {
		if err := alistMoveRelative(ctx, movedSubtitleFile, newSubtitleRelative); err != nil {
			log.Printf("[VIDEO_PREMEDIA][ALIST] rename subtitle file best-effort failed id=%s err=%v", oldVideoID, err)
		}
	}
	// Best-effort cleanup of stray assets that were siblings of the old episode dir
	// (legacy layouts sometimes stored thumbnail/subtitle outside the episode dir).
	if oldThumbnailRelative != "" && !strings.HasPrefix(oldThumbnailRelative, oldEpisodeDir+"/") &&
		oldThumbnailRelative != newThumbnailRelative && oldThumbnailRelative != oldVideoFileRelative {
		_ = alistMoveRelative(ctx, oldThumbnailRelative, newThumbnailRelative)
	}
	if oldSubtitleRelative != "" && !strings.HasPrefix(oldSubtitleRelative, oldEpisodeDir+"/") &&
		oldSubtitleRelative != newSubtitleRelative && oldSubtitleRelative != oldVideoFileRelative {
		_ = alistMoveRelative(ctx, oldSubtitleRelative, newSubtitleRelative)
	}

	updated := info
	updated.ID = newEpisodeID
	updated.Title = newEpisodeID
	updated.Uploader = newSlug
	updated.SourceTitle = newSlug
	updated.SourceURL = localSeriesSourceURL(newSlug)
	updated.VideoURL = newVideoRelative
	updated.VideoURLCandidates = []string{newVideoRelative}
	updated.RelativePath = newVideoRelative
	updated.ThumbnailURL = newThumbnailRelative
	updated.ThumbnailURLCandidates = []string{newThumbnailRelative}
	updated.SubtitleURL = newSubtitleRelative
	updated.SubtitleURLCandidates = []string{newSubtitleRelative}
	if len(updated.Subtitles) > 0 {
		rebuilt := make([]subtitleInfo, 0, len(updated.Subtitles))
		for _, sub := range updated.Subtitles {
			sub.URL = newSubtitleRelative
			sub.URLCandidates = []string{newSubtitleRelative}
			rebuilt = append(rebuilt, sub)
		}
		updated.Subtitles = rebuilt
	}

	// Replace the primary key: insert the new row then delete the old one.
	if err := upsertVideoInfoRecord(updated, newVideoRelative, sourceRefs, "ready"); err != nil {
		return fmt.Errorf("upsert renamed row failed: %w", err)
	}
	if _, err := db.Exec(`DELETE FROM videos WHERE video_id = ?`, oldVideoID); err != nil {
		return fmt.Errorf("delete old row failed id=%s: %w", oldVideoID, err)
	}
	log.Printf("[VIDEO_PREMEDIA][ALIST] renamed episode %s -> %s video=%s", oldVideoID, newEpisodeID, newVideoRelative)
	return nil
}

func listOneOneFiveRowsNeedingAssetRepair(ctx context.Context) ([]alistAssetRepairRow, error) {
	config := loadOneOneFiveAssetRepairQueueConfig()
	db, err := openVideoSourceDB()
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.Query(`
		SELECT video_id,
			CASE
				WHEN duration <= 0 OR has_thumbnail = 0 OR ready_state != 'ready' THEN 1
				ELSE 0
			END AS needs_assets
		FROM videos
		WHERE deleted_at = ''
			AND (
				source_kind IN ('archive115', 'other_video')
				OR source_url LIKE 'https://local.focuslock/library/%'
			)
			AND (
				relative_path LIKE 'video/library/archive115/%'
			)
		ORDER BY relative_path ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type rowID struct {
		id          string
		needsAssets bool
	}
	ids := []rowID{}
	for rows.Next() {
		var id string
		var needsAssets int
		if err := rows.Scan(&id, &needsAssets); err != nil {
			return nil, err
		}
		ids = append(ids, rowID{id: id, needsAssets: needsAssets != 0})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	result := []alistAssetRepairRow{}
	for _, item := range ids {
		info, _, ok := readVideoInfoFromDBByQuery(db, "video_id", item.id)
		if !ok || !isConcreteVideoRelativePath(info.RelativePath) {
			continue
		}
		target, ok := alistEpisodeTargetFromVideoInfo(info)
		if !ok {
			result = append(result, alistAssetRepairRow{Info: info, NeedsAssets: item.needsAssets})
			continue
		}
		if item.needsAssets || needsAListEpisodeMetadataRepair(info, target) {
			result = append(result, alistAssetRepairRow{Info: info, NeedsAssets: item.needsAssets})
		}
	}
	if oneOneFiveAssetRepairQueueSkipsArchiveScan(config) {
		log.Printf("[VIDEO_PREMEDIA][ALIST] configured repair queue skips full archive scan path=%s entries=%d includeRest=%t", config.Path, len(config.Entries), config.IncludeRest)
		result = filterAndSortOneOneFiveAssetRepairRows(result, config)
		return result, nil
	}
	knownRelatives, err := listKnownArchive115RelativePaths(db)
	if err != nil {
		return nil, err
	}
	missingRows, err := listUnregisteredAListArchiveRows(ctx, knownRelatives)
	if err != nil {
		return nil, err
	}
	result = append(result, missingRows...)
	result = filterAndSortOneOneFiveAssetRepairRows(result, config)
	return result, nil
}

func sortOneOneFiveAssetRepairRows(rows []alistAssetRepairRow) {
	sorted := filterAndSortOneOneFiveAssetRepairRows(rows, oneOneFiveAssetRepairQueueConfig{})
	copy(rows, sorted)
}

func filterAndSortOneOneFiveAssetRepairRows(rows []alistAssetRepairRow, config oneOneFiveAssetRepairQueueConfig) []alistAssetRepairRow {
	filtered := make([]alistAssetRepairRow, 0, len(rows))
	for _, row := range rows {
		if len(config.Entries) > 0 && !config.IncludeRest {
			if oneOneFiveAssetRepairQueueRank(row.Info, config) < 0 {
				continue
			}
		}
		filtered = append(filtered, row)
	}
	sort.SliceStable(filtered, func(i, j int) bool {
		leftPriority := oneOneFiveAssetRepairPriority(filtered[i].Info, config)
		rightPriority := oneOneFiveAssetRepairPriority(filtered[j].Info, config)
		if leftPriority != rightPriority {
			return leftPriority < rightPriority
		}
		leftPath := firstNonBlank(cleanAListRelativePath(filtered[i].Info.RelativePath), cleanAListRelativePath(filtered[i].Info.VideoURL), filtered[i].Info.ID)
		rightPath := firstNonBlank(cleanAListRelativePath(filtered[j].Info.RelativePath), cleanAListRelativePath(filtered[j].Info.VideoURL), filtered[j].Info.ID)
		if leftPath == rightPath {
			return filtered[i].Info.ID < filtered[j].Info.ID
		}
		return leftPath < rightPath
	})
	return filtered
}

func oneOneFiveAssetRepairPriority(info videoInfo, config oneOneFiveAssetRepairQueueConfig) int {
	if rank := oneOneFiveAssetRepairQueueRank(info, config); rank >= 0 {
		return rank
	}
	base := 1000000
	if isJapaneseOneOneFiveAssetRepairInfo(info) {
		return base
	}
	return base + 1
}

func oneOneFiveAssetRepairQueueRank(info videoInfo, config oneOneFiveAssetRepairQueueConfig) int {
	for index, entry := range config.Entries {
		if isOneOneFiveAssetRepairQueueWildcard(entry) {
			continue
		}
		if oneOneFiveAssetRepairQueueEntryMatches(info, entry) {
			return index
		}
	}
	return -1
}

func oneOneFiveAssetRepairQueueSkipsArchiveScan(config oneOneFiveAssetRepairQueueConfig) bool {
	for _, entry := range config.Entries {
		if !isOneOneFiveAssetRepairQueueWildcard(entry) {
			return true
		}
	}
	return false
}

func loadOneOneFiveAssetRepairQueueConfig() oneOneFiveAssetRepairQueueConfig {
	return loadOneOneFiveAssetRepairQueueConfigFromPath(oneOneFiveAssetRepairQueuePath())
}

func loadOneOneFiveAssetRepairQueueConfigFromPath(path string) oneOneFiveAssetRepairQueueConfig {
	config := oneOneFiveAssetRepairQueueConfig{Path: path}
	data, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("[VIDEO_PREMEDIA][ALIST] repair queue config read failed path=%s err=%v", path, err)
		}
		return config
	}
	for _, line := range strings.Split(string(data), "\n") {
		value := strings.TrimSpace(line)
		if value == "" || strings.HasPrefix(value, "#") {
			continue
		}
		if hash := strings.Index(value, "#"); hash >= 0 {
			value = strings.TrimSpace(value[:hash])
		}
		if value == "" {
			continue
		}
		if isOneOneFiveAssetRepairQueueWildcard(value) {
			config.IncludeRest = true
		}
		config.Entries = append(config.Entries, value)
	}
	return config
}

func oneOneFiveAssetRepairQueuePath() string {
	if path := strings.TrimSpace(os.Getenv("FOCUSLOCK_115_ASSET_REPAIR_QUEUE_FILE")); path != "" {
		return path
	}
	candidates := []string{}
	if isVideoHubRepoRoot(repoRoot) {
		candidates = append(candidates, filepath.Join(repoRoot, "server", "runtime", oneOneFiveAssetRepairQueueFile))
	}
	for _, root := range videoHubRepoRootFallbacks() {
		if isVideoHubRepoRoot(root) {
			candidates = append(candidates, filepath.Join(root, "server", "runtime", oneOneFiveAssetRepairQueueFile))
		}
	}
	candidates = append(candidates, filepath.Join(runtimeDir, oneOneFiveAssetRepairQueueFile))
	for _, candidate := range uniqueNonBlank(candidates) {
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
	}
	if len(candidates) > 0 {
		return candidates[0]
	}
	return filepath.Join(runtimeDir, oneOneFiveAssetRepairQueueFile)
}

func isOneOneFiveAssetRepairQueueWildcard(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "*", "all", "rest", "其他", "全部":
		return true
	default:
		return false
	}
}

func oneOneFiveAssetRepairQueueEntryMatches(info videoInfo, entry string) bool {
	entry = strings.ToLower(strings.TrimSpace(entry))
	if entry == "" || isOneOneFiveAssetRepairQueueWildcard(entry) {
		return false
	}
	needles := oneOneFiveAssetRepairQueueNeedles(entry)
	haystack := strings.ToLower(strings.Join([]string{
		info.ID,
		info.Title,
		info.Uploader,
		info.SourceTitle,
		info.SourceURL,
		info.RelativePath,
		info.VideoURL,
	}, "\n"))
	for _, needle := range needles {
		if needle != "" && strings.Contains(haystack, needle) {
			return true
		}
	}
	return false
}

func oneOneFiveAssetRepairQueueNeedles(entry string) []string {
	result := []string{entry}
	compact := strings.NewReplacer(" ", "", "-", "", "_", "", ".", "").Replace(entry)
	if compact != entry {
		result = append(result, compact)
	}
	if oneOneFiveAssetRepairQueueEntryLooksEpisodeSpecific(entry) {
		return uniqueNonBlank(result)
	}
	if strings.Contains(entry, "进击") || strings.Contains(entry, "進撃") || strings.Contains(entry, "shingeki") || strings.Contains(entry, "attack") {
		result = append(result, "進撃の巨人", "進撃", "shingeki", "attack-on-titan")
	}
	if strings.Contains(entry, "半泽") || strings.Contains(entry, "半沢") || strings.Contains(entry, "hanzawa") {
		result = append(result, "半泽直树", "半沢直樹", "hanzawa")
	}
	return uniqueNonBlank(result)
}

func oneOneFiveAssetRepairQueueEntryLooksEpisodeSpecific(entry string) bool {
	entry = strings.ToLower(strings.TrimSpace(entry))
	return preMediaSxxEyyPattern.MatchString(entry) || preMediaEpisodePattern.MatchString(entry) || strings.Contains(entry, "-ep")
}

func isJapaneseOneOneFiveAssetRepairInfo(info videoInfo) bool {
	if normalizeSubtitleLanguage(info.SourceLanguage) == "ja" {
		return true
	}
	hints := []string{
		info.ID,
		info.Title,
		info.Uploader,
		info.SourceTitle,
		info.SourceURL,
		info.RelativePath,
		info.VideoURL,
	}
	for _, hint := range hints {
		if inferSourceLanguageFromScript(hint) == "ja" {
			return true
		}
	}
	combined := strings.ToLower(strings.Join(hints, "\n"))
	for _, marker := range []string{
		"進撃", "shingeki", "attack-on-titan",
		"無職", "mushoku",
		"響け", "euphonium",
		"半泽直树", "半沢直樹", "hanzawa",
	} {
		if strings.Contains(combined, strings.ToLower(marker)) {
			return true
		}
	}
	return false
}

func listKnownArchive115RelativePaths(db *sql.DB) (map[string]bool, error) {
	rows, err := db.Query(`
		SELECT relative_path
		FROM videos
		WHERE deleted_at = ''
			AND relative_path LIKE 'video/library/archive115/%'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := map[string]bool{}
	for rows.Next() {
		var relative string
		if err := rows.Scan(&relative); err != nil {
			return nil, err
		}
		relative = cleanAListRelativePath(relative)
		if relative != "" {
			result[relative] = true
		}
	}
	return result, rows.Err()
}

func listUnregisteredAListArchiveRows(ctx context.Context, knownRelatives map[string]bool) ([]alistAssetRepairRow, error) {
	targets, err := collectAListArchiveVideoTargets(ctx)
	if err != nil {
		if isAListNotFoundError(err) {
			return nil, nil
		}
		return nil, err
	}
	rows := []alistAssetRepairRow{}
	for _, target := range targets {
		if knownRelatives[cleanAListRelativePath(target.VideoRelative)] {
			continue
		}
		info := buildAListEpisodeVideoInfo(target, alistEpisodeAssets{}, filepath.ToSlash(filepath.Dir(target.VideoRelative)))
		rows = append(rows, alistAssetRepairRow{Info: info, NeedsAssets: true})
	}
	return rows, nil
}

func collectAListArchiveVideoTargets(ctx context.Context) ([]alistEpisodeTarget, error) {
	result := []alistEpisodeTarget{}
	visitedDirs := 0
	var walk func(string) error
	walk = func(relative string) error {
		visitedDirs++
		if visitedDirs == 1 || visitedDirs%25 == 0 {
			log.Printf("[VIDEO_PREMEDIA][ALIST] archive scan progress dirs=%d videos=%d path=%s", visitedDirs, len(result), relative)
		}
		listCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		entries, err := alistListRelative(listCtx, relative)
		cancel()
		if err != nil {
			return fmt.Errorf("archive scan list failed path=%s dirs=%d videos=%d: %w", relative, visitedDirs, len(result), err)
		}
		for _, entry := range entries {
			child := joinAListRelative(relative, entry.Name)
			if entry.IsDir {
				if strings.EqualFold(strings.TrimSpace(entry.Name), "playable") {
					continue
				}
				if err := walk(child); err != nil {
					return err
				}
				continue
			}
			if !isVideoFileName(entry.Name) {
				continue
			}
			target, ok := alistEpisodeTargetFromRelative(child, entry.Size)
			if !ok {
				continue
			}
			result = append(result, target)
		}
		return nil
	}
	if err := walk(videoArchive115RootRelative); err != nil {
		return nil, err
	}
	sort.SliceStable(result, func(i, j int) bool {
		return naturalLess(result[i].VideoRelative, result[j].VideoRelative)
	})
	log.Printf("[VIDEO_PREMEDIA][ALIST] archive scan completed dirs=%d videos=%d", visitedDirs, len(result))
	return result, nil
}

func alistEpisodeTargetFromVideoInfo(info videoInfo) (alistEpisodeTarget, bool) {
	relative := cleanAListRelativePath(info.RelativePath)
	return alistEpisodeTargetFromRelative(relative, info.Size)
}

func alistEpisodeTargetFromRelative(relative string, size int64) (alistEpisodeTarget, bool) {
	relative = cleanAListRelativePath(relative)
	if !isConcreteVideoRelativePath(relative) {
		return alistEpisodeTarget{}, false
	}
	parts := strings.Split(relative, "/")
	seriesIndex := -1
	if len(parts) >= 5 && strings.Join(parts[:3], "/") == videoArchive115RootRelative {
		seriesIndex = 3
	}
	if seriesIndex < 0 || len(parts) <= seriesIndex+1 {
		return alistEpisodeTarget{}, false
	}
	episodeID := "archive115-" + shortHash(relative)
	seriesSlug := parts[seriesIndex]
	episodeNumber := explicitPreMediaEpisodeNumber(filepath.Base(relative))
	if episodeNumber <= 0 {
		episodeNumber = 1
	}
	return alistEpisodeTarget{
		SeriesName:    seriesSlug,
		SeriesSlug:    seriesSlug,
		EpisodeNumber: episodeNumber,
		EpisodeID:     episodeID,
		VideoRelative: relative,
		VideoSize:     size,
	}, true
}

func episodeNumberFromEpisodeID(episodeID string) int {
	lower := strings.ToLower(strings.TrimSpace(episodeID))
	index := strings.LastIndex(lower, "-ep")
	if index < 0 {
		return 0
	}
	value := lower[index+3:]
	end := 0
	for end < len(value) && value[end] >= '0' && value[end] <= '9' {
		end++
	}
	if end == 0 {
		return 0
	}
	parsed, _ := strconv.Atoi(value[:end])
	return parsed
}

func verifyAListNonEmptyRelative(ctx context.Context, relative string) (alistFileInfo, error) {
	_, file, err := alistRawURLForRelative(ctx, relative)
	if err != nil {
		return alistFileInfo{}, err
	}
	if file.Size <= 0 {
		return alistFileInfo{}, fmt.Errorf("alist file is empty path=%s", relative)
	}
	return file, nil
}

func standardPreMediaSeriesSlug(seriesName string) string {
	base, season, hasSeason := splitSeriesNameAndSeason(seriesName)
	base = parentheticalYearPattern.ReplaceAllString(base, " ")
	base = strings.Join(strings.Fields(base), " ")
	if strings.TrimSpace(base) == "" {
		base = strings.TrimSpace(seriesName)
	}
	slug := safeMediaFileStem(base)
	if slug == "" {
		return ""
	}
	if hasSeason && season > 0 {
		return fmt.Sprintf("%s-s%02d", slug, season)
	}
	return slug
}

func splitSeriesNameAndSeason(seriesName string) (string, int, bool) {
	value := strings.TrimSpace(seriesName)
	if value == "" {
		return "", 0, false
	}
	if match := seasonSuffixPattern.FindStringSubmatchIndex(value); len(match) >= 4 {
		seasonText := value[match[2]:match[3]]
		season, _ := strconv.Atoi(seasonText)
		base := strings.TrimSpace(value[:match[0]])
		return strings.Trim(base, " ._-"), season, season > 0
	}
	if match := chineseSeasonPattern.FindStringSubmatchIndex(value); len(match) >= 4 {
		season := parseChineseOrArabicNumber(value[match[2]:match[3]])
		base := strings.TrimSpace(value[:match[0]])
		return strings.Trim(base, " ._-"), season, season > 0
	}
	runes := []rune(value)
	if len(runes) >= 2 {
		last := runes[len(runes)-1]
		prev := runes[len(runes)-2]
		if last >= '0' && last <= '9' && prev >= 0x4e00 && prev <= 0x9fff {
			season := int(last - '0')
			base := strings.TrimSpace(string(runes[:len(runes)-1]))
			return base, season, season > 0
		}
	}
	return value, 0, false
}

func parseChineseOrArabicNumber(value string) int {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	if parsed, err := strconv.Atoi(value); err == nil {
		return parsed
	}
	digits := map[rune]int{'一': 1, '二': 2, '三': 3, '四': 4, '五': 5, '六': 6, '七': 7, '八': 8, '九': 9}
	if value == "十" {
		return 10
	}
	runes := []rune(value)
	if len(runes) == 2 && runes[0] == '十' {
		return 10 + digits[runes[1]]
	}
	if len(runes) == 2 && runes[1] == '十' {
		return digits[runes[0]] * 10
	}
	if len(runes) == 3 && runes[1] == '十' {
		return digits[runes[0]]*10 + digits[runes[2]]
	}
	if len(runes) == 1 {
		return digits[runes[0]]
	}
	return 0
}

func standardPreMediaEpisodeID(seriesSlug string, episodeNumber int) string {
	return fmt.Sprintf("%s-ep%02d", strings.Trim(strings.ToLower(seriesSlug), "-"), episodeNumber)
}

func joinAListRelative(parts ...string) string {
	cleaned := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.Trim(strings.TrimSpace(filepath.ToSlash(part)), "/")
		if part != "" {
			cleaned = append(cleaned, part)
		}
	}
	return cleanAListRelativePath(strings.Join(cleaned, "/"))
}

func isAListNotFoundError(err error) bool {
	if err == nil {
		return false
	}
	text := strings.ToLower(err.Error())
	return strings.Contains(text, "not found") ||
		strings.Contains(text, "not exist") ||
		strings.Contains(text, "object not found") ||
		strings.Contains(text, "no such")
}

func naturalLess(left string, right string) bool {
	leftTokens := naturalSortTokens(left)
	rightTokens := naturalSortTokens(right)
	for i := 0; i < len(leftTokens) && i < len(rightTokens); i++ {
		l := leftTokens[i]
		r := rightTokens[i]
		if l.isNumber && r.isNumber {
			if l.number != r.number {
				return l.number < r.number
			}
			if len(l.text) != len(r.text) {
				return len(l.text) < len(r.text)
			}
			continue
		}
		if l.text != r.text {
			return l.text < r.text
		}
	}
	return len(leftTokens) < len(rightTokens)
}

type naturalSortToken struct {
	text     string
	number   int64
	isNumber bool
}

func naturalSortTokens(value string) []naturalSortToken {
	value = strings.ToLower(strings.TrimSpace(value))
	tokens := []naturalSortToken{}
	for i := 0; i < len(value); {
		start := i
		isDigit := value[i] >= '0' && value[i] <= '9'
		for i < len(value) && ((value[i] >= '0' && value[i] <= '9') == isDigit) {
			i++
		}
		part := value[start:i]
		token := naturalSortToken{text: part, isNumber: isDigit}
		if isDigit {
			trimmed := strings.TrimLeft(part, "0")
			if trimmed == "" {
				trimmed = "0"
			}
			if parsed, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
				token.number = parsed
			}
		}
		tokens = append(tokens, token)
	}
	return tokens
}
