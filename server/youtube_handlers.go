package main

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"log"
	"math"
	"mime"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	_ "modernc.org/sqlite"
)

type playlistVideoEntry struct {
	ID             string  `json:"id"`
	Title          string  `json:"title"`
	DisplayTitle   string  `json:"-"`
	Uploader       string  `json:"uploader"`
	Channel        string  `json:"channel"`
	Duration       float64 `json:"duration"`
	WebpageURL     string  `json:"webpage_url"`
	URL            string  `json:"url"`
	UploadDate     string  `json:"upload_date"`
	Timestamp      int64   `json:"timestamp"`
	ReleaseTS      int64   `json:"release_timestamp"`
	SourceLanguage string  `json:"source_language,omitempty"`
	LyricsEditedAt int64   `json:"lyrics_edited_at,omitempty"`
	Lyrics         string  `json:"lyrics,omitempty"`
	LyricsSource   string  `json:"lyrics_source,omitempty"`
	Index          int     `json:"-"`
	SourceTitle    string  `json:"-"`
}

type playlistEntriesResult struct {
	Entries            []playlistVideoEntry
	ReportedCount      int
	EnumerationPartial bool
	ChannelURL         string
	UploaderURL        string
}

type videoInfo struct {
	ID                        string         `json:"id"`
	Title                     string         `json:"title"`
	Uploader                  string         `json:"uploader"`
	Description               string         `json:"description"`
	Duration                  int64          `json:"duration"`
	UploadDate                string         `json:"uploadDate"`
	PublishedAt               string         `json:"publishedAt,omitempty"`
	SourceLanguage            string         `json:"sourceLanguage,omitempty"`
	UpdatedAt                 string         `json:"updatedAt"`
	SourceURL                 string         `json:"sourceUrl"`
	SourceTitle               string         `json:"sourceTitle,omitempty"`
	SourceAvatarURL           string         `json:"sourceAvatarUrl,omitempty"`
	SourceAvatarURLCandidates []string       `json:"sourceAvatarUrlCandidates,omitempty"`
	VideoURL                  string         `json:"videoUrl"`
	VideoURLCandidates        []string       `json:"videoUrlCandidates,omitempty"`
	DirectVideoURLCandidates  []string       `json:"directVideoUrlCandidates,omitempty"`
	DirectVideoURLExpiresAt   string         `json:"directVideoUrlExpiresAt,omitempty"`
	DirectVideoURLExpiresAtMs int64          `json:"directVideoUrlExpiresAtMillis,omitempty"`
	ThumbnailURL              string         `json:"thumbnailUrl,omitempty"`
	ThumbnailURLCandidates    []string       `json:"thumbnailUrlCandidates,omitempty"`
	SubtitleURL               string         `json:"subtitleUrl,omitempty"`
	SubtitleURLCandidates     []string       `json:"subtitleUrlCandidates,omitempty"`
	Subtitles                 []subtitleInfo `json:"subtitles,omitempty"`
	SubtitleSourceKind        string         `json:"subtitleSourceKind,omitempty"`
	InfoURL                   string         `json:"infoUrl,omitempty"`
	InfoURLCandidates         []string       `json:"infoUrlCandidates,omitempty"`
	Size                      int64          `json:"size"`
	DownloadedAt              string         `json:"downloadedAt"`
	HasVideo                  bool           `json:"hasVideo,omitempty"`
	HasThumbnail              bool           `json:"hasThumbnail,omitempty"`
	HasSubtitle               bool           `json:"hasSubtitle,omitempty"`
	RelativePath              string         `json:"-"`
	SourceKind                string         `json:"sourceKind,omitempty"`
	StorageKind               string         `json:"storageKind,omitempty"`
	CollectionID              string         `json:"collectionId,omitempty"`
	CollectionTitle           string         `json:"collectionTitle,omitempty"`
	CanonicalPath             string         `json:"canonicalPath,omitempty"`
	Assets                    []videoAsset   `json:"assets,omitempty"`
	OriginalVideoURL          string         `json:"originalVideoUrl,omitempty"`
	PlayableVideoURL          string         `json:"playableVideoUrl,omitempty"`
	PlaybackStatus            string         `json:"playbackStatus,omitempty"`
	AssetKind                 string         `json:"assetKind,omitempty"`
	TranscodeJobID            string         `json:"transcodeJobId,omitempty"`
	TranscodeTargetProfile    string         `json:"transcodeTargetProfile,omitempty"`
	TranscodeProgress         int            `json:"transcodeProgress,omitempty"`
	EstimatedReadySeconds     int64          `json:"estimatedReadySeconds,omitempty"`
	TranscodeError            string         `json:"transcodeError,omitempty"`
	TranscodeUpdatedAt        string         `json:"transcodeUpdatedAt,omitempty"`
}

type videoAsset struct {
	Kind        string   `json:"kind"`
	StorageKind string   `json:"storageKind,omitempty"`
	Path        string   `json:"path,omitempty"`
	URL         string   `json:"url,omitempty"`
	Candidates  []string `json:"candidates,omitempty"`
}

type videoDownloadRequest struct {
	URL               string            `json:"url"`
	URLs              []string          `json:"urls"`
	RecentDays        int               `json:"recentDays"`
	MetadataLimits    map[string]int    `json:"metadataLimits,omitempty"`
	SubtitleLanguages map[string]string `json:"subtitleLanguages,omitempty"`
}

type videoIndexSyncRequest struct {
	Items      []videoIndexSyncClientItem `json:"items"`
	Sync       bool                       `json:"sync,omitempty"`
	SourceURLs []string                   `json:"sourceUrls,omitempty"`
	VideoIDs   []string                   `json:"videoIds,omitempty"`
	ScopeKind  string                     `json:"scopeKind,omitempty"`
}

type videoIndexSyncClientItem struct {
	VideoID string `json:"videoId"`
	Mtime   string `json:"mtime"`
}

type videoIndexSyncItem struct {
	ID              string                   `json:"id"`
	Title           string                   `json:"title"`
	Uploader        string                   `json:"uploader"`
	Description     string                   `json:"description"`
	Duration        int64                    `json:"duration"`
	UploadDate      string                   `json:"uploadDate"`
	PublishedAt     string                   `json:"publishedAt,omitempty"`
	SourceLanguage  string                   `json:"sourceLanguage,omitempty"`
	UpdatedAt       string                   `json:"updatedAt"`
	SourceKind      string                   `json:"sourceKind,omitempty"`
	StorageKind     string                   `json:"storageKind,omitempty"`
	SourceURL       string                   `json:"sourceUrl"`
	SourceTitle     string                   `json:"sourceTitle,omitempty"`
	CollectionID    string                   `json:"collectionId,omitempty"`
	CollectionTitle string                   `json:"collectionTitle,omitempty"`
	CanonicalPath   string                   `json:"canonicalPath,omitempty"`
	Assets          []videoAsset             `json:"assets,omitempty"`
	PlaybackStatus  string                   `json:"playbackStatus,omitempty"`
	AssetKind       string                   `json:"assetKind,omitempty"`
	TranscodeJobID  string                   `json:"transcodeJobId,omitempty"`
	TranscodeTarget string                   `json:"transcodeTargetProfile,omitempty"`
	TranscodeETA    int64                    `json:"estimatedReadySeconds,omitempty"`
	Subtitles       []videoIndexSyncSubtitle `json:"subtitles,omitempty"`
	Size            int64                    `json:"size"`
	DownloadedAt    string                   `json:"downloadedAt"`
}

type videoIndexSyncSubtitle struct {
	Language string `json:"language"`
	Label    string `json:"label"`
	Format   string `json:"format,omitempty"`
}

type videoSubtitleOffsetRequest struct {
	ID       string `json:"id"`
	Language string `json:"language"`
	OffsetMs int64  `json:"offsetMs"`
}

type videoURLConfig struct {
	URLs                []string          `json:"urls"`
	RecentDays          int               `json:"recentDays"`
	MetadataLimits      map[string]int    `json:"metadataLimits,omitempty"`
	SubtitleLanguages   map[string]string `json:"subtitleLanguages,omitempty"`
	UpdatedAt           string            `json:"updatedAt"`
	LastSyncAt          string            `json:"lastSyncAt"`
	FullSyncCompletedAt map[string]string `json:"fullSyncCompletedAt,omitempty"`
}

type videoSourceIndex struct {
	Sources   map[string][]string `json:"sources"`
	UpdatedAt string              `json:"updatedAt"`
}

type videoSourceProfile struct {
	SourceURL        string   `json:"sourceUrl"`
	Title            string   `json:"title"`
	AvatarURL        string   `json:"avatarUrl"`
	AvatarCandidates []string `json:"avatarCandidates,omitempty"`
	AvatarFile       string   `json:"avatarFile,omitempty"`
	UpdatedAt        string   `json:"updatedAt"`
}

type videoSyncStatus struct {
	State                       string   `json:"state"`
	Trigger                     string   `json:"trigger"`
	SyncMode                    string   `json:"syncMode,omitempty"`
	StartedAt                   string   `json:"startedAt"`
	FinishedAt                  string   `json:"finishedAt"`
	CurrentURL                  string   `json:"currentUrl"`
	CurrentStep                 string   `json:"currentStep"`
	CurrentURLTotalEntries      int      `json:"currentUrlTotalEntries"`
	CurrentURLReportedEntries   int      `json:"currentUrlReportedEntries,omitempty"`
	CurrentURLEnumeratedEntries int      `json:"currentUrlEnumeratedEntries,omitempty"`
	CurrentURLScanWindowStart   int      `json:"currentUrlScanWindowStart,omitempty"`
	CurrentURLScanWindowEnd     int      `json:"currentUrlScanWindowEnd,omitempty"`
	CurrentURLEligibleEntries   int      `json:"currentUrlEligibleEntries"`
	CurrentURLCompletedEntries  int      `json:"currentUrlCompletedEntries"`
	CurrentVideoID              string   `json:"currentVideoId"`
	CurrentVideoTitle           string   `json:"currentVideoTitle"`
	RecentDays                  int      `json:"recentDays"`
	TotalURLs                   int      `json:"totalUrls"`
	CompletedURLs               int      `json:"completedUrls"`
	SuccessfulURLs              int      `json:"successfulUrls"`
	FailedURLs                  int      `json:"failedUrls"`
	URLs                        []string `json:"urls,omitempty"`
	LastError                   string   `json:"lastError,omitempty"`
	LastOutputExcerpt           string   `json:"lastOutputExcerpt,omitempty"`
	LastUpdatedAt               string   `json:"lastUpdatedAt"`
}

type subtitleInfo struct {
	Language      string   `json:"language"`
	Label         string   `json:"label"`
	URL           string   `json:"url"`
	URLCandidates []string `json:"urlCandidates,omitempty"`
	Format        string   `json:"format"`
}

type subtitleTrack struct {
	Ext         string `json:"ext"`
	URL         string `json:"url"`
	Name        string `json:"name"`
	Impersonate bool   `json:"impersonate"`
}

type embeddedMediaInfo struct {
	AudioLanguage string
	HasAudio      bool
	AudioTracks   []embeddedAudioTrack
	Subtitles     []embeddedSubtitleTrack
}

type embeddedAudioTrack struct {
	Index    int
	Language string
	Title    string
}

type embeddedSubtitleTrack struct {
	Index           int
	Language        string
	Codec           string
	Title           string
	HearingImpaired bool
}

type storedVideoDir struct {
	ID           string
	Name         string
	RelativePath string
	Dir          string
}

var videoSyncMu sync.Mutex
var videoSyncRunning bool
var videoSyncStatusMu sync.Mutex
var videoStreamHub = newVideoMetadataEventHub()
var preMediaProcessingMu sync.Mutex
var videoServerSummaryMu sync.Mutex
var cachedVideoServerSummary map[string]any
var cachedVideoServerSummaryAt time.Time
var videoServerSummaryRefreshRunning bool
var videoSubtitlePurgeMu sync.Mutex
var videoSubtitlePurgeRunning bool
var videoArchiveMu sync.Mutex
var videoSourceDBSchemaMu sync.Mutex
var videoSourceDBSchemaReady = map[string]bool{}

var builtInVideoSourceURLs = []string{
	"https://youtube.com/@lexfridman",
}

type videoMetadataEventHub struct {
	mu          sync.Mutex
	subscribers map[chan videoInfo]struct{}
}

func newVideoMetadataEventHub() *videoMetadataEventHub {
	return &videoMetadataEventHub{subscribers: map[chan videoInfo]struct{}{}}
}

func (hub *videoMetadataEventHub) subscribe() (<-chan videoInfo, func()) {
	ch := make(chan videoInfo, 64)
	hub.mu.Lock()
	hub.subscribers[ch] = struct{}{}
	hub.mu.Unlock()
	return ch, func() {
		hub.mu.Lock()
		delete(hub.subscribers, ch)
		close(ch)
		hub.mu.Unlock()
	}
}

func (hub *videoMetadataEventHub) publish(info videoInfo) {
	if strings.TrimSpace(info.ID) == "" {
		return
	}
	hub.mu.Lock()
	defer hub.mu.Unlock()
	for ch := range hub.subscribers {
		select {
		case ch <- info:
		default:
			select {
			case <-ch:
			default:
			}
			select {
			case ch <- info:
			default:
			}
		}
	}
}

func handleVideoList(w http.ResponseWriter, r *http.Request) {
	since := parseVideoSince(r.URL.Query().Get("since"))
	log.Printf("[YOUTUBE] list request stream=%s since=%s", r.URL.Query().Get("stream"), r.URL.Query().Get("since"))
	if shouldStreamVideoList(r) {
		streamVideoListSnapshots(w, r, since, false)
		return
	}
	videos, err := listDownloadedVideos(r)
	if err != nil {
		sendJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	beforeSince := len(videos)
	videos = filterVideosUpdatedSince(videos, since)
	videos = normalizeVideoInfosAccessURLs(r, videos)
	log.Printf("[YOUTUBE] list json response count=%d beforeSince=%d", len(videos), beforeSince)
	sendJSON(w, http.StatusOK, map[string]any{
		"items":         videos,
		"count":         len(videos),
		"publicBaseUrl": publicBaseURL,
		"lanBaseUrl":    lanBaseURL,
		"refreshing":    isVideoSyncRunning(),
	})
}

func handleVideoIndexSync(w http.ResponseWriter, r *http.Request) {
	defer r.Body.Close()
	body, err := io.ReadAll(io.LimitReader(r.Body, 4*1024*1024))
	if err != nil {
		sendJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	var req videoIndexSyncRequest
	if len(strings.TrimSpace(string(body))) > 0 {
		if err := json.Unmarshal(body, &req); err != nil {
			sendJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid JSON body"})
			return
		}
	}
	clientMtimes := map[string]string{}
	for _, item := range req.Items {
		videoID := strings.TrimSpace(item.VideoID)
		if videoID == "" {
			continue
		}
		clientMtimes[videoID] = strings.TrimSpace(item.Mtime)
	}
	videos, err := listDownloadedVideos(r)
	if err != nil {
		sendJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	videos = filterVideosForIndexSyncScope(videos, req)
	changed := []videoIndexSyncItem{}
	for _, video := range videos {
		serverMtime := normalizeVideoSyncMtime(video)
		if clientMtime, ok := clientMtimes[video.ID]; !ok || !sameVideoSyncMtime(clientMtime, serverMtime) {
			changed = append(changed, videoInfoToIndexSyncItem(video))
		}
	}
	deletedIDs := videoIndexSyncDeletedIDs(req, videos)
	sendJSON(w, http.StatusOK, map[string]any{
		"items":         changed,
		"count":         len(changed),
		"total":         len(videos),
		"deletedIds":    deletedIDs,
		"publicBaseUrl": publicBaseURL,
		"lanBaseUrl":    lanBaseURL,
		"refreshing":    isVideoSyncRunning(),
	})
}

func videoIndexSyncDeletedIDs(req videoIndexSyncRequest, videos []videoInfo) []string {
	serverIDs := make(map[string]bool, len(videos))
	for _, video := range videos {
		if id := strings.TrimSpace(video.ID); id != "" {
			serverIDs[id] = true
		}
	}
	requestedIDs := map[string]bool{}
	for _, id := range req.VideoIDs {
		if id = strings.TrimSpace(id); id != "" {
			requestedIDs[id] = true
		}
	}
	deleted := []string{}
	seen := map[string]bool{}
	for _, item := range req.Items {
		id := strings.TrimSpace(item.VideoID)
		if id == "" || seen[id] || serverIDs[id] {
			continue
		}
		if len(requestedIDs) > 0 && !requestedIDs[id] {
			continue
		}
		seen[id] = true
		deleted = append(deleted, id)
	}
	return deleted
}

func videoInfoToIndexSyncItem(info videoInfo) videoIndexSyncItem {
	info = withVideoLibraryMetadata(info)
	subtitles := make([]videoIndexSyncSubtitle, 0, len(info.Subtitles))
	for _, subtitle := range info.Subtitles {
		language := normalizeSubtitleLanguage(firstNonBlank(subtitle.Language, info.SourceLanguage, "und"))
		label := strings.TrimSpace(subtitle.Label)
		if label == "" {
			label = subtitleLabel(language)
		}
		format := strings.TrimSpace(subtitle.Format)
		subtitles = append(subtitles, videoIndexSyncSubtitle{
			Language: language,
			Label:    label,
			Format:   format,
		})
	}
	if len(subtitles) == 0 && (info.HasSubtitle || strings.TrimSpace(info.SubtitleURL) != "" || len(info.SubtitleURLCandidates) > 0) {
		language := normalizeSubtitleLanguage(firstNonBlank(info.SourceLanguage, "und"))
		subtitles = append(subtitles, videoIndexSyncSubtitle{
			Language: language,
			Label:    subtitleLabel(language),
			Format:   "srt",
		})
	}
	return videoIndexSyncItem{
		ID:              strings.TrimSpace(info.ID),
		Title:           firstNonBlank(strings.TrimSpace(info.Title), strings.TrimSpace(info.ID)),
		Uploader:        strings.TrimSpace(info.Uploader),
		Description:     info.Description,
		Duration:        info.Duration,
		UploadDate:      strings.TrimSpace(info.UploadDate),
		PublishedAt:     strings.TrimSpace(info.PublishedAt),
		SourceLanguage:  strings.TrimSpace(info.SourceLanguage),
		UpdatedAt:       normalizeVideoSyncMtime(info),
		SourceKind:      strings.TrimSpace(info.SourceKind),
		StorageKind:     strings.TrimSpace(info.StorageKind),
		SourceURL:       strings.TrimSpace(info.SourceURL),
		SourceTitle:     strings.TrimSpace(info.SourceTitle),
		CollectionID:    strings.TrimSpace(info.CollectionID),
		CollectionTitle: strings.TrimSpace(info.CollectionTitle),
		CanonicalPath:   strings.TrimSpace(info.CanonicalPath),
		Assets:          info.Assets,
		PlaybackStatus:  strings.TrimSpace(info.PlaybackStatus),
		AssetKind:       strings.TrimSpace(info.AssetKind),
		TranscodeJobID:  strings.TrimSpace(info.TranscodeJobID),
		TranscodeTarget: strings.TrimSpace(info.TranscodeTargetProfile),
		TranscodeETA:    info.EstimatedReadySeconds,
		Subtitles:       subtitles,
		Size:            info.Size,
		DownloadedAt:    strings.TrimSpace(info.DownloadedAt),
	}
}

func isLimitedVideoIndexSyncRequest(req videoIndexSyncRequest) bool {
	if strings.TrimSpace(req.ScopeKind) != "" {
		return true
	}
	for _, id := range req.VideoIDs {
		if strings.TrimSpace(id) != "" {
			return true
		}
	}
	for _, sourceURL := range req.SourceURLs {
		if strings.TrimSpace(sourceURL) != "" {
			return true
		}
	}
	return false
}

func filterVideosForIndexSyncScope(videos []videoInfo, req videoIndexSyncRequest) []videoInfo {
	scopeKind := strings.TrimSpace(req.ScopeKind)
	videoIDs := map[string]bool{}
	for _, id := range req.VideoIDs {
		id = strings.TrimSpace(id)
		if id != "" {
			videoIDs[id] = true
		}
	}
	sourceURLs := []string{}
	for _, sourceURL := range req.SourceURLs {
		sourceURL = strings.TrimSpace(sourceURL)
		if sourceURL != "" {
			sourceURLs = append(sourceURLs, sourceURL)
		}
	}
	if len(videoIDs) == 0 && len(sourceURLs) == 0 {
		if isArchive115ScopeKind(scopeKind) {
			filtered := make([]videoInfo, 0, len(videos))
			for _, video := range videos {
				if isOneOneFiveVideoInfo(video) {
					filtered = append(filtered, video)
				}
			}
			return filtered
		}
		return videos
	}
	filtered := make([]videoInfo, 0, len(videos))
	for _, video := range videos {
		if isArchive115ScopeKind(scopeKind) && !isOneOneFiveVideoInfo(video) {
			continue
		}
		if videoIDs[strings.TrimSpace(video.ID)] {
			filtered = append(filtered, video)
			continue
		}
		for _, sourceURL := range sourceURLs {
			if sameVideoSourceURL(video.SourceURL, sourceURL) {
				filtered = append(filtered, video)
				break
			}
		}
	}
	return filtered
}

func triggerServerSubtitlePurgeAsync() {
	videoSubtitlePurgeMu.Lock()
	if videoSubtitlePurgeRunning {
		videoSubtitlePurgeMu.Unlock()
		return
	}
	videoSubtitlePurgeRunning = true
	videoSubtitlePurgeMu.Unlock()
	go func() {
		defer func() {
			videoSubtitlePurgeMu.Lock()
			videoSubtitlePurgeRunning = false
			videoSubtitlePurgeMu.Unlock()
		}()
		if err := purgeServerSubtitleFiles(); err != nil {
			log.Printf("[YOUTUBE] async purge server subtitle files failed: %v", err)
		}
	}()
}

func streamVideoListSnapshots(w http.ResponseWriter, r *http.Request, since time.Time, keepStreaming bool) {
	w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	flusher, ok := w.(http.Flusher)
	if !ok {
		videos, err := listDownloadedVideos(r)
		if err != nil {
			sendJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		streamVideoList(w, normalizeVideoInfosAccessURLs(r, filterVideosUpdatedSince(videos, since)))
		return
	}
	encoder := json.NewEncoder(w)
	sentVersions := map[string]string{}
	events, unsubscribe := videoStreamHub.subscribe()
	defer unsubscribe()
	deadline := time.Now().Add(3 * time.Minute)
	idleRounds := 0
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		if err := flushVideoStreamSnapshot(r, encoder, flusher, since, sentVersions); err != nil {
			log.Printf("[YOUTUBE] stream video snapshot failed: %v", err)
			return
		}
		if !keepStreaming {
			return
		}
		if !isVideoSyncRunning() {
			idleRounds++
			if idleRounds >= 2 {
				return
			}
		} else {
			idleRounds = 0
		}
		if time.Now().After(deadline) {
			log.Printf("[YOUTUBE] stream video snapshot reached deadline sync=%v", keepStreaming)
			return
		}
		select {
		case <-r.Context().Done():
			return
		case event := <-events:
			if err := streamVideoEventIfNew(r, encoder, flusher, event, since, sentVersions); err != nil {
				log.Printf("[YOUTUBE] stream video event failed: %v", err)
				return
			}
		case <-ticker.C:
		}
	}
}

func flushVideoStreamSnapshot(
	r *http.Request,
	encoder *json.Encoder,
	flusher http.Flusher,
	since time.Time,
	sentVersions map[string]string,
) error {
	videos, err := listDownloadedVideos(r)
	if err != nil {
		return err
	}
	videos = filterVideosUpdatedSince(videos, since)
	for _, video := range videos {
		video = normalizeVideoInfoAccessURLs(r, video)
		version := videoIndexVersion(video)
		if sentVersions[video.ID] == version {
			continue
		}
		if err := encoder.Encode(video); err != nil {
			return err
		}
		sentVersions[video.ID] = version
		flusher.Flush()
	}
	return nil
}

func streamVideoEventIfNew(
	r *http.Request,
	encoder *json.Encoder,
	flusher http.Flusher,
	video videoInfo,
	since time.Time,
	sentVersions map[string]string,
) error {
	if strings.TrimSpace(video.ID) == "" {
		return nil
	}
	if !since.IsZero() && !videoUpdatedTime(video).After(since) {
		return nil
	}
	video = normalizeVideoInfoAccessURLs(r, video)
	version := videoIndexVersion(video)
	if sentVersions[video.ID] == version {
		return nil
	}
	if err := encoder.Encode(video); err != nil {
		return err
	}
	sentVersions[video.ID] = version
	flusher.Flush()
	return nil
}

func handleVideoDirectURLs(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/api/videos/")
	id = strings.TrimSuffix(id, "/direct-urls")
	id = strings.Trim(id, "/")
	decodedID, err := url.PathUnescape(id)
	if err == nil {
		id = decodedID
	}
	if strings.TrimSpace(id) == "" {
		sendJSON(w, http.StatusBadRequest, map[string]string{"error": "missing video id"})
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
	force := directURLForceRefreshRequested(r)
	updated, err := withAListDirectVideoURL(r.Context(), info, force)
	if err != nil {
		log.Printf("[YOUTUBE][ALIST] direct url failed id=%s err=%v", info.ID, err)
		sendJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	log.Printf("[YOUTUBE][ALIST] direct urls response id=%s candidates=%d force=%v", updated.ID, len(updated.VideoURLCandidates), force)
	sendJSON(w, http.StatusOK, updated)
}

func handleVideoResourceURLs(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/api/videos/")
	id = strings.TrimSuffix(id, "/resource-urls")
	id = strings.Trim(id, "/")
	decodedID, err := url.PathUnescape(id)
	if err == nil {
		id = decodedID
	}
	if strings.TrimSpace(id) == "" {
		sendJSON(w, http.StatusBadRequest, map[string]string{"error": "missing video id"})
		return
	}
	types := requestedVideoResourceURLTypes(r.URL.Query().Get("types"))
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
	requestedTypes := keysOfBoolMap(types)
	force := directURLForceRefreshRequested(r)
	relative := videoRecordRelativePath(info, info.RelativePath)
	log.Printf(
		"[YOUTUBE][ALIST] resource urls request id=%s types=%v force=%v relative=%s videoURL=%s thumbnailURL=%s subtitles=%d",
		info.ID,
		requestedTypes,
		force,
		relative,
		summarizeVideoURLForLog(info.VideoURL),
		summarizeVideoURLForLog(info.ThumbnailURL),
		len(info.Subtitles),
	)
	if types["video"] && videoShouldHoldOriginalDirectURL(info) {
		types = cloneBoolMap(types)
		delete(types, "video")
		info.VideoURL = ""
		info.VideoURLCandidates = nil
		info.DirectVideoURLCandidates = nil
		info.DirectVideoURLExpiresAt = ""
		info.DirectVideoURLExpiresAtMs = 0
		if len(types) == 0 {
			log.Printf("[YOUTUBE][TRANSCODE] resource urls held id=%s status=%s job=%s eta=%d", info.ID, info.PlaybackStatus, info.TranscodeJobID, info.EstimatedReadySeconds)
			sendJSON(w, http.StatusOK, withVideoLibraryMetadata(info))
			return
		}
	}
	updated, count, err := withAListDirectResourceURLs(r.Context(), info, types, force)
	if err != nil {
		log.Printf("[YOUTUBE][ALIST] resource urls partial id=%s types=%v force=%v relative=%s count=%d err=%v", info.ID, requestedTypes, force, relative, count, err)
		sendJSON(w, http.StatusBadGateway, map[string]any{
			"error":         err.Error(),
			"resolvedCount": count,
			"types":         requestedTypes,
		})
		return
	}
	log.Printf("[YOUTUBE][ALIST] resource urls response id=%s types=%v force=%v relative=%s count=%d", updated.ID, requestedTypes, force, relative, count)
	sendJSON(w, http.StatusOK, updated)
}

func cloneBoolMap(values map[string]bool) map[string]bool {
	result := make(map[string]bool, len(values))
	for key, value := range values {
		result[key] = value
	}
	return result
}

func directURLForceRefreshRequested(r *http.Request) bool {
	query := r.URL.Query()
	for _, key := range []string{"force", "refresh", "bypassCache"} {
		switch strings.ToLower(strings.TrimSpace(query.Get(key))) {
		case "1", "true", "yes", "y", "on":
			return true
		}
	}
	return false
}

func requestedVideoResourceURLTypes(raw string) map[string]bool {
	result := map[string]bool{}
	for _, part := range strings.Split(raw, ",") {
		key := strings.ToLower(strings.TrimSpace(part))
		if key != "" {
			result[key] = true
		}
	}
	if len(result) == 0 || result["all"] {
		return map[string]bool{
			"video":     true,
			"thumbnail": true,
			"subtitle":  true,
			"info":      true,
			"avatar":    true,
		}
	}
	return result
}

func withAListDirectVideoURL(ctx context.Context, info videoInfo, force bool) (videoInfo, error) {
	relative, err := strictAListVideoRelativePath(info)
	if err != nil {
		return videoInfo{}, err
	}
	rawURL, fileInfo, err := alistRawURLForRelativeWithForce(ctx, relative, force)
	if err != nil {
		return videoInfo{}, fmt.Errorf("alist direct url failed id=%s path=%s: %w", info.ID, relative, err)
	}
	updated := info
	updated.VideoURL = rawURL
	updated.VideoURLCandidates = []string{rawURL}
	updated.DirectVideoURLCandidates = []string{rawURL}
	updated.DirectVideoURLExpiresAt = ""
	updated.DirectVideoURLExpiresAtMs = 0
	if fileInfo.Size > 0 {
		updated.Size = fileInfo.Size
	}
	updated.UpdatedAt = firstNonBlank(updated.UpdatedAt, time.Now().Format(time.RFC3339))
	return withVideoLibraryMetadata(updated), nil
}

func withAListDirectResourceURLs(ctx context.Context, info videoInfo, types map[string]bool, force bool) (videoInfo, int, error) {
	updated := info
	successCount := 0
	failures := []string{}
	tasks := []alistResourceURLTask{}
	if types["video"] {
		tasks = append(tasks, alistResourceURLTask{kind: "video"})
	}
	if types["thumbnail"] {
		if strings.TrimSpace(info.ThumbnailURL) == "" {
			if fallback := fallbackAListResourcePath(info, "thumbnail", ""); fallback != "" {
				tasks = append(tasks, alistResourceURLTask{kind: "thumbnail", values: []string{fallback}, resourceKind: "thumbnail"})
			} else {
				failures = append(failures, "thumbnail: missing primary 115 resource path")
			}
		} else {
			tasks = append(tasks, alistResourceURLTask{kind: "thumbnail", values: []string{info.ThumbnailURL}, resourceKind: "thumbnail"})
		}
	}
	if types["info"] {
		if strings.TrimSpace(info.InfoURL) == "" {
			if fallback := fallbackAListResourcePath(info, "info", ""); fallback != "" {
				tasks = append(tasks, alistResourceURLTask{kind: "info", values: []string{fallback}, resourceKind: "info"})
			} else {
				failures = append(failures, "info: missing primary 115 resource path")
			}
		} else {
			tasks = append(tasks, alistResourceURLTask{kind: "info", values: []string{info.InfoURL}, resourceKind: "info"})
		}
	}
	if types["avatar"] {
		if strings.TrimSpace(info.SourceAvatarURL) == "" {
			failures = append(failures, "avatar: missing primary 115 resource path")
		} else {
			tasks = append(tasks, alistResourceURLTask{kind: "avatar", values: []string{info.SourceAvatarURL}, resourceKind: "avatar"})
		}
	}
	if types["subtitle"] {
		if len(updated.Subtitles) == 0 {
			failures = append(failures, "subtitle: missing primary 115 resource path")
		}
		for index := range updated.Subtitles {
			if strings.TrimSpace(updated.Subtitles[index].URL) == "" {
				if fallback := fallbackAListResourcePath(info, "subtitle", updated.Subtitles[index].Format); fallback != "" {
					tasks = append(tasks, alistResourceURLTask{kind: "subtitle", index: index, values: []string{fallback}, resourceKind: "subtitle"})
				} else {
					failures = append(failures, fmt.Sprintf("subtitle[%d]: missing primary 115 resource path", index))
				}
			} else {
				tasks = append(tasks, alistResourceURLTask{kind: "subtitle", index: index, values: []string{updated.Subtitles[index].URL}, resourceKind: "subtitle"})
			}
		}
	}
	for _, result := range runAListResourceURLTasks(ctx, info, tasks, force) {
		if result.err != nil {
			if result.kind == "subtitle" {
				failures = append(failures, fmt.Sprintf("subtitle[%d]: %s", result.index, result.err.Error()))
			} else {
				failures = append(failures, result.kind+": "+result.err.Error())
			}
			continue
		}
		switch result.kind {
		case "video":
			updated.VideoURL = result.video.VideoURL
			updated.VideoURLCandidates = result.video.VideoURLCandidates
			updated.DirectVideoURLCandidates = result.video.DirectVideoURLCandidates
			updated.DirectVideoURLExpiresAt = result.video.DirectVideoURLExpiresAt
			updated.DirectVideoURLExpiresAtMs = result.video.DirectVideoURLExpiresAtMs
			updated.Size = result.video.Size
		case "thumbnail":
			updated.ThumbnailURL = result.rawURL
			updated.ThumbnailURLCandidates = []string{result.rawURL}
		case "info":
			updated.InfoURL = result.rawURL
			updated.InfoURLCandidates = []string{result.rawURL}
		case "avatar":
			updated.SourceAvatarURL = result.rawURL
			updated.SourceAvatarURLCandidates = []string{result.rawURL}
		case "subtitle":
			if result.index < 0 || result.index >= len(updated.Subtitles) {
				failures = append(failures, fmt.Sprintf("subtitle[%d]: out of range", result.index))
				continue
			}
			rawURL := result.rawURL
			updated.Subtitles[result.index].URL = rawURL
			updated.Subtitles[result.index].URLCandidates = []string{rawURL}
			if result.index == 0 {
				updated.SubtitleURL = rawURL
				updated.SubtitleURLCandidates = []string{rawURL}
			}
		}
		successCount++
	}
	updated.UpdatedAt = firstNonBlank(updated.UpdatedAt, time.Now().Format(time.RFC3339))
	if !types["video"] {
		updated.VideoURL = ""
		updated.VideoURLCandidates = nil
		updated.DirectVideoURLCandidates = nil
		updated.DirectVideoURLExpiresAt = ""
		updated.DirectVideoURLExpiresAtMs = 0
		updated.OriginalVideoURL = ""
		updated.PlayableVideoURL = ""
	}
	if len(failures) > 0 {
		return withVideoLibraryMetadata(updated), successCount, errors.New(strings.Join(failures, "; "))
	}
	return withVideoLibraryMetadata(updated), successCount, nil
}

type alistResourceURLTask struct {
	kind         string
	index        int
	values       []string
	resourceKind string
}

type alistResourceURLResult struct {
	kind   string
	index  int
	rawURL string
	video  videoInfo
	err    error
}

func runAListResourceURLTasks(ctx context.Context, info videoInfo, tasks []alistResourceURLTask, force bool) []alistResourceURLResult {
	if len(tasks) == 0 {
		return nil
	}
	results := make([]alistResourceURLResult, 0, len(tasks))
	resultsCh := make(chan alistResourceURLResult, len(tasks))
	workerSlots := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for _, task := range tasks {
		task := task
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case workerSlots <- struct{}{}:
				defer func() { <-workerSlots }()
			case <-ctx.Done():
				resultsCh <- alistResourceURLResult{kind: task.kind, index: task.index, err: ctx.Err()}
				return
			}
			if task.kind == "video" {
				video, err := withAListDirectVideoURL(ctx, info, force)
				resultsCh <- alistResourceURLResult{kind: task.kind, index: task.index, video: video, err: err}
				return
			}
			rawURL, _, err := alistRawURLForResourceValues(ctx, info, task.values, task.resourceKind, force)
			resultsCh <- alistResourceURLResult{kind: task.kind, index: task.index, rawURL: rawURL, err: err}
		}()
	}
	wg.Wait()
	close(resultsCh)
	for result := range resultsCh {
		results = append(results, result)
	}
	return results
}

func alistRawURLForResourceValues(ctx context.Context, info videoInfo, values []string, resourceKind string, force bool) (string, alistFileInfo, error) {
	candidates, err := strictAListResourceRelativePathCandidates(info, values, resourceKind)
	if err != nil {
		return "", alistFileInfo{}, err
	}
	if len(candidates) == 0 {
		return "", alistFileInfo{}, fmt.Errorf("missing alist resource path")
	}
	relative := candidates[0]
	rawURL, fileInfo, err := alistRawURLForRelativeWithForce(ctx, relative, force)
	if err != nil {
		return "", alistFileInfo{}, fmt.Errorf("alist resource url failed path=%s: %w", relative, err)
	}
	return rawURL, fileInfo, nil
}

func alistResourceExtensions(resourceKind string) []string {
	switch resourceKind {
	case "video":
		return []string{".mp4", ".m4v", ".mkv", ".webm", ".mov", ".avi"}
	case "thumbnail", "avatar":
		return []string{".jpg", ".jpeg", ".png", ".webp", ".bmp", ".gif"}
	case "subtitle":
		return []string{".srt", ".vtt", ".ass", ".ssa", ".lrc", ".sub", ".txt"}
	case "info":
		return []string{".json"}
	default:
		return nil
	}
}

func hasAllowedExtension(ext string, extensions []string) bool {
	ext = strings.ToLower(strings.TrimSpace(ext))
	for _, allow := range extensions {
		if ext == strings.ToLower(allow) {
			return true
		}
	}
	return false
}

func strictAListVideoRelativePath(info videoInfo) (string, error) {
	relative := videoRecordRelativePath(info, info.RelativePath)
	if relative == "" {
		return "", fmt.Errorf("missing video relative path for id=%s", info.ID)
	}
	ext := strings.ToLower(filepath.Ext(relative))
	if ext == "" || !hasAllowedExtension(ext, alistResourceExtensions("video")) {
		return "", fmt.Errorf("video relative path must be a concrete 115 video file id=%s relative=%s", info.ID, relative)
	}
	values := append([]string{info.VideoURL}, info.VideoURLCandidates...)
	for _, value := range values {
		if looksLikeLegacyVideoMediaPath(value) {
			return "", fmt.Errorf("legacy video media path is not allowed id=%s value=%s", info.ID, value)
		}
		candidate := alistVideoRelativePathFromURL(value)
		if candidate == "" {
			continue
		}
		if candidate != relative {
			return "", fmt.Errorf("video path mismatch id=%s dbRelative=%s urlRelative=%s", info.ID, relative, candidate)
		}
	}
	return relative, nil
}

func looksLikeLegacyVideoMediaPath(value string) bool {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "" {
		return false
	}
	return strings.Contains(value, "/media/cache/115/") ||
		strings.Contains(value, "/media/youtube/")
}

func strictAListResourceRelativePathCandidates(info videoInfo, values []string, resourceKind string) ([]string, error) {
	videoRelative, err := strictAListVideoRelativePath(info)
	if err != nil {
		return nil, err
	}
	videoDir := filepath.ToSlash(filepath.Dir(videoRelative))
	if videoDir == "." || videoDir == "" {
		return nil, fmt.Errorf("invalid video relative directory id=%s relative=%s", info.ID, videoRelative)
	}
	extensions := alistResourceExtensions(resourceKind)
	candidates := []string{}
	mismatches := []string{}
	for _, value := range values {
		if looksLikeLegacyVideoMediaPath(value) {
			mismatches = append(mismatches, value)
			continue
		}
		relative := alistVideoRelativePathFromURL(value)
		if relative == "" {
			relative = cleanAListRelativePath(value)
		}
		if relative == "" {
			continue
		}
		ext := strings.ToLower(filepath.Ext(relative))
		if ext == "" || !hasAllowedExtension(ext, extensions) {
			mismatches = append(mismatches, relative)
			continue
		}
		dir := filepath.ToSlash(filepath.Dir(relative))
		if dir != videoDir {
			mismatches = append(mismatches, relative)
			continue
		}
		candidates = append(candidates, relative)
	}
	if len(mismatches) > 0 {
		return nil, fmt.Errorf("resource path mismatch id=%s kind=%s videoDir=%s mismatched=%v", info.ID, resourceKind, videoDir, uniqueNonBlank(mismatches))
	}
	candidates = uniqueNonBlank(candidates)
	if len(candidates) > 1 {
		return nil, fmt.Errorf("multiple resource paths are not allowed id=%s kind=%s paths=%v", info.ID, resourceKind, candidates)
	}
	return candidates, nil
}

func keysOfBoolMap(values map[string]bool) []string {
	keys := make([]string, 0, len(values))
	for key, enabled := range values {
		if enabled {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	return keys
}

func videoInfoLooksLikeYoutubeSubscription(info videoInfo, relative string) bool {
	sourceKind := strings.TrimSpace(info.SourceKind)
	if sourceKind == "youtube_subscription" {
		return true
	}
	for _, value := range []string{info.SourceURL, info.SourceTitle, relative} {
		lower := strings.ToLower(strings.TrimSpace(value))
		if strings.Contains(lower, "youtube") {
			return true
		}
	}
	return false
}

func alistVideoRelativePathFromURL(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	if relative := localAListMediaRelativePath(value); relative != "" {
		return relative
	}
	if cleaned := cleanAListRelativePath(value); isVideoLibraryResourcePath(cleaned) {
		return cleaned
	}
	if parsed, err := url.Parse(value); err == nil {
		if isVideoLibraryMediaPath(parsed.Path) {
			return cleanAListRelativePath(stripVideoLibraryMediaPath(parsed.Path))
		}
	}
	if isVideoLibraryMediaPath(value) {
		return cleanAListRelativePath(stripVideoLibraryMediaPath(value))
	}
	return ""
}

func localAListMediaRelativePath(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	pathValue := value
	if strings.HasPrefix(value, "http://") || strings.HasPrefix(value, "https://") {
		if index := strings.Index(value, videoLibraryMediaPath); index >= 0 {
			pathValue = value[index:]
		}
	}
	if queryIndex := strings.IndexByte(pathValue, '?'); queryIndex >= 0 {
		pathValue = pathValue[:queryIndex]
	}
	if isVideoLibraryMediaPath(pathValue) {
		return cleanAListRelativePath(stripVideoLibraryMediaPath(pathValue))
	}
	return ""
}

func parseVideoSince(value string) time.Time {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}
	}
	if parsed, err := time.Parse(time.RFC3339, value); err == nil {
		return parsed
	}
	if millis, err := strconv.ParseInt(value, 10, 64); err == nil && millis > 0 {
		return time.UnixMilli(millis)
	}
	return time.Time{}
}

func filterVideosUpdatedSince(videos []videoInfo, since time.Time) []videoInfo {
	if since.IsZero() {
		return videos
	}
	result := make([]videoInfo, 0, len(videos))
	for _, video := range videos {
		if videoUpdatedTime(video).After(since) {
			result = append(result, video)
		}
	}
	return result
}

func normalizeVideoSyncMtime(info videoInfo) string {
	if strings.TrimSpace(info.UpdatedAt) != "" {
		return strings.TrimSpace(info.UpdatedAt)
	}
	if strings.TrimSpace(info.DownloadedAt) != "" {
		return strings.TrimSpace(info.DownloadedAt)
	}
	return strings.TrimSpace(info.PublishedAt)
}

func sameVideoSyncMtime(clientMtime string, serverMtime string) bool {
	clientTime := parseVideoSince(clientMtime)
	serverTime := parseVideoSince(serverMtime)
	if !clientTime.IsZero() && !serverTime.IsZero() {
		return clientTime.Equal(serverTime)
	}
	return strings.TrimSpace(clientMtime) == strings.TrimSpace(serverMtime)
}

func videoUpdatedTime(info videoInfo) time.Time {
	for _, value := range []string{info.UpdatedAt, info.DownloadedAt} {
		if parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(value)); err == nil {
			return parsed
		}
	}
	return time.Time{}
}

func shouldStreamVideoList(r *http.Request) bool {
	return strings.EqualFold(r.URL.Query().Get("stream"), "1") ||
		strings.EqualFold(r.URL.Query().Get("stream"), "true")
}

func streamVideoList(w http.ResponseWriter, videos []videoInfo) {
	w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	if flusher, ok := w.(http.Flusher); ok {
		encoder := json.NewEncoder(w)
		for _, video := range videos {
			if err := encoder.Encode(video); err != nil {
				log.Printf("[YOUTUBE] stream video list encode failed: %v", err)
				return
			}
			flusher.Flush()
		}
		return
	}
	sendJSON(w, http.StatusOK, map[string]any{
		"items": videos,
		"count": len(videos),
	})
}

func normalizeVideoInfosAccessURLs(r *http.Request, videos []videoInfo) []videoInfo {
	if len(videos) == 0 {
		return videos
	}
	result := make([]videoInfo, 0, len(videos))
	for _, video := range videos {
		result = append(result, normalizeVideoInfoAccessURLs(r, video))
	}
	return result
}

func normalizeVideoInfoAccessURLs(r *http.Request, info videoInfo) videoInfo {
	info.SourceAvatarURL = normalizeVideoAccessURL(r, info.SourceAvatarURL)
	info.SourceAvatarURLCandidates = normalizeVideoAccessURLCandidates(r, info.SourceAvatarURLCandidates)
	info.VideoURL = normalizeVideoAccessURL(r, info.VideoURL)
	info.VideoURLCandidates = normalizeVideoAccessURLCandidates(r, info.VideoURLCandidates)
	info.DirectVideoURLCandidates = nil
	info.DirectVideoURLExpiresAt = ""
	info.DirectVideoURLExpiresAtMs = 0
	info.ThumbnailURL = normalizeVideoAccessURL(r, info.ThumbnailURL)
	info.ThumbnailURLCandidates = normalizeVideoAccessURLCandidates(r, info.ThumbnailURLCandidates)
	info.SubtitleURL = normalizeVideoAccessURL(r, info.SubtitleURL)
	info.SubtitleURLCandidates = normalizeVideoAccessURLCandidates(r, info.SubtitleURLCandidates)
	info.InfoURL = normalizeVideoAccessURL(r, info.InfoURL)
	info.InfoURLCandidates = normalizeVideoAccessURLCandidates(r, info.InfoURLCandidates)
	for index := range info.Subtitles {
		info.Subtitles[index].URL = normalizeVideoAccessURL(r, info.Subtitles[index].URL)
		info.Subtitles[index].URLCandidates = normalizeVideoAccessURLCandidates(r, info.Subtitles[index].URLCandidates)
	}
	info = withVideoLibraryMetadata(info)
	if isOneOneFiveVideoInfo(info) {
		info.VideoURL = ""
		info.VideoURLCandidates = nil
		info.ThumbnailURL = ""
		info.ThumbnailURLCandidates = nil
		info.SubtitleURL = ""
		info.SubtitleURLCandidates = nil
		info.InfoURL = ""
		info.InfoURLCandidates = nil
		for index := range info.Subtitles {
			info.Subtitles[index].URL = ""
			info.Subtitles[index].URLCandidates = nil
		}
	}
	return info
}

func videoIndexVersion(info videoInfo) string {
	if updated := strings.TrimSpace(info.UpdatedAt); updated != "" {
		return updated
	}
	return strings.TrimSpace(info.DownloadedAt)
}

func normalizeVideoAccessURL(r *http.Request, value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	if path := mediaPathFromAccessURL(r, value); path != "" && (strings.HasPrefix(value, "/") || isLANRequest(r) || isVideoLibraryMediaPath(value)) {
		return preferredURL(r, path)
	}
	if relative := cleanAListRelativePath(value); isVideoLibraryResourcePath(relative) {
		return preferredURL(r, videoLibraryMediaPath+relative)
	}
	if strings.HasPrefix(value, "/") {
		return preferredURL(r, value)
	}
	return value
}

func normalizeVideoAccessURLCandidates(r *http.Request, values []string) []string {
	candidates := []string{}
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if path := mediaPathFromAccessURL(r, value); path != "" {
			candidates = append(candidates, preferredURL(r, path))
			continue
		}
		candidates = append(candidates, value)
	}
	return uniqueStrings(candidates)
}

func mediaPathFromAccessURL(r *http.Request, value string) string {
	value = strings.TrimSpace(value)
	if strings.HasPrefix(value, "/media/") {
		return canonicalVideoMediaPath(value)
	}
	for _, base := range uniqueStrings([]string{lanBaseURL, publicBaseURL, requestBaseURLIfAvailable(r)}) {
		prefix := strings.TrimRight(base, "/") + "/media/"
		if strings.HasPrefix(value, prefix) {
			return canonicalVideoMediaPath("/media/" + strings.TrimPrefix(value, prefix))
		}
	}
	return ""
}

func canonicalVideoMediaPath(value string) string {
	if isVideoLibraryMediaPath(value) {
		relative := cleanAListRelativePath(stripVideoLibraryMediaPath(value))
		if isVideoLibraryResourcePath(relative) {
			return videoLibraryMediaPath + relative
		}
		return ""
	}
	return ""
}

func requestBaseURLIfAvailable(r *http.Request) string {
	if r == nil {
		return ""
	}
	return requestBaseURL(r)
}

func handleVideoSyncStatus(w http.ResponseWriter, r *http.Request) {
	status, err := loadVideoSyncStatus()
	if err != nil {
		sendJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	config, err := loadVideoURLConfig()
	if err != nil {
		sendJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	videoSyncMu.Lock()
	running := videoSyncRunning
	videoSyncMu.Unlock()
	sendJSON(w, http.StatusOK, map[string]any{
		"running": running,
		"config":  config,
		"status":  status,
		"server":  currentVideoServerSummary(),
	})
}

func handleVideoDownloadRequest(w http.ResponseWriter, r *http.Request) {
	defer r.Body.Close()
	body, err := io.ReadAll(io.LimitReader(r.Body, 64*1024))
	if err != nil {
		sendJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	var req videoDownloadRequest
	if err := json.Unmarshal(body, &req); err != nil {
		sendJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid JSON body"})
		return
	}
	urls := sanitizeVideoURLs(append(req.URLs, req.URL))
	log.Printf("[YOUTUBE] video url submit incomingCount=%d incoming=%s recentDays=%d", len(urls), summarizeVideoURLsForLog(urls), req.RecentDays)
	for _, videoURL := range urls {
		if !strings.HasPrefix(videoURL, "http://") && !strings.HasPrefix(videoURL, "https://") {
			sendJSON(w, http.StatusBadRequest, map[string]string{"error": "every url must start with http:// or https://"})
			return
		}
	}
	currentConfig, err := loadVideoURLConfig()
	if err != nil {
		sendJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	recentDays := req.RecentDays
	if recentDays <= 0 {
		recentDays = currentConfig.RecentDays
	}
	if recentDays <= 0 {
		recentDays = 1
	}
	if recentDays > 3650 {
		recentDays = 3650
	}
	nextURLs := mergeBuiltInVideoSourceURLs(urls)
	metadataLimits := normalizeVideoMetadataLimits(req.MetadataLimits, nextURLs)
	subtitleLanguages := normalizeVideoSubtitleLanguages(req.SubtitleLanguages, nextURLs)
	if len(subtitleLanguages) == 0 {
		subtitleLanguages = normalizeVideoSubtitleLanguages(currentConfig.SubtitleLanguages, nextURLs)
	}
	removedURLs := removedVideoURLs(currentConfig.URLs, nextURLs)
	log.Printf("[YOUTUBE] video url submit currentCount=%d nextCount=%d next=%s", len(currentConfig.URLs), len(nextURLs), summarizeVideoURLsForLog(nextURLs))
	if err := saveVideoURLConfig(videoURLConfig{
		URLs:                nextURLs,
		RecentDays:          recentDays,
		MetadataLimits:      metadataLimits,
		SubtitleLanguages:   subtitleLanguages,
		UpdatedAt:           time.Now().Format(time.RFC3339),
		LastSyncAt:          currentConfig.LastSyncAt,
		FullSyncCompletedAt: retainFullSyncCompletion(currentConfig.FullSyncCompletedAt, nextURLs),
	}); err != nil {
		sendJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	updateVideoSyncStatus(func(status *videoSyncStatus) {
		status.State = "queued"
		status.Trigger = "manual_submit"
		status.StartedAt = ""
		status.FinishedAt = ""
		status.CurrentURL = ""
		status.CurrentStep = "waiting_for_hourly_sync"
		status.CurrentURLTotalEntries = 0
		status.CurrentURLReportedEntries = 0
		status.CurrentURLEnumeratedEntries = 0
		status.CurrentURLScanWindowStart = 0
		status.CurrentURLScanWindowEnd = 0
		status.CurrentURLEligibleEntries = 0
		status.CurrentURLCompletedEntries = 0
		status.CurrentVideoID = ""
		status.CurrentVideoTitle = ""
		status.RecentDays = recentDays
		status.TotalURLs = len(nextURLs)
		status.CompletedURLs = 0
		status.SuccessfulURLs = 0
		status.FailedURLs = 0
		status.URLs = append([]string(nil), nextURLs...)
		status.LastError = ""
		status.LastOutputExcerpt = "配置已保存，等待服务端后台定时同步拉取并更新本地元数据"
		status.LastUpdatedAt = time.Now().Format(time.RFC3339)
	})
	if len(removedURLs) > 0 {
		cleanupRemovedVideoURLsAsync(removedURLs, nextURLs)
	}
	sendJSON(w, http.StatusAccepted, map[string]any{
		"ok":      true,
		"message": "video metadata sync accepted",
		"urls":    nextURLs,
		"limits":  metadataLimits,
		"count":   len(nextURLs),
	})
}

func cleanupRemovedVideoURLsAsync(removedURLs []string, remainingURLs []string) {
	removedURLs = sanitizeVideoURLs(removedURLs)
	remainingURLs = sanitizeVideoURLs(remainingURLs)
	if len(removedURLs) == 0 {
		return
	}
	go func() {
		started := time.Now()
		log.Printf("[YOUTUBE] async removed-url cleanup started removed=%s remainingCount=%d", summarizeVideoURLsForLog(removedURLs), len(remainingURLs))
		deleted, err := deleteVideosForRemovedURLs(removedURLs, remainingURLs)
		if err != nil {
			log.Printf("[YOUTUBE] async removed-url cleanup failed removed=%s err=%v duration=%s", summarizeVideoURLsForLog(removedURLs), err, time.Since(started).Round(time.Millisecond))
			return
		}
		log.Printf("[YOUTUBE] async removed-url cleanup completed removed=%s deletedCount=%d duration=%s", summarizeVideoURLsForLog(removedURLs), len(deleted), time.Since(started).Round(time.Millisecond))
	}()
}

func handleVideoSubtitleOffset(w http.ResponseWriter, r *http.Request) {
	sendJSON(w, http.StatusGone, map[string]string{"error": "server-side subtitle offset sync is disabled; subtitles are downloaded on the client"})
}

const (
	youtubeMediaLargeFileThresholdBytes int64 = 16 * 1024 * 1024
	youtubeMediaStreamChunkBytes        int64 = 4 * 1024 * 1024
)

type youtubeMediaByteRange struct {
	start int64
	end   int64
}

func isLargeYouTubeVideoMedia(path string, size int64) bool {
	if size <= youtubeMediaLargeFileThresholdBytes {
		return false
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".mp4", ".mkv", ".webm", ".mov", ".m4v", ".avi":
		return true
	default:
		return false
	}
}

func parseYouTubeMediaRange(rangeHeader string, size int64) (youtubeMediaByteRange, bool) {
	rangeHeader = strings.TrimSpace(rangeHeader)
	if size <= 0 || !strings.HasPrefix(rangeHeader, "bytes=") {
		return youtubeMediaByteRange{}, false
	}
	spec := strings.TrimSpace(strings.TrimPrefix(rangeHeader, "bytes="))
	if spec == "" || strings.Contains(spec, ",") {
		return youtubeMediaByteRange{}, false
	}
	parts := strings.SplitN(spec, "-", 2)
	if len(parts) != 2 {
		return youtubeMediaByteRange{}, false
	}
	left := strings.TrimSpace(parts[0])
	right := strings.TrimSpace(parts[1])
	if left == "" {
		suffixLen, err := strconv.ParseInt(right, 10, 64)
		if err != nil || suffixLen <= 0 {
			return youtubeMediaByteRange{}, false
		}
		if suffixLen > size {
			suffixLen = size
		}
		return youtubeMediaByteRange{start: size - suffixLen, end: size - 1}, true
	}
	start, err := strconv.ParseInt(left, 10, 64)
	if err != nil || start < 0 || start >= size {
		return youtubeMediaByteRange{}, false
	}
	end := size - 1
	if right != "" {
		end, err = strconv.ParseInt(right, 10, 64)
		if err != nil || end < start {
			return youtubeMediaByteRange{}, false
		}
		if end >= size {
			end = size - 1
		}
	}
	return youtubeMediaByteRange{start: start, end: end}, true
}

func clampYouTubeMediaRange(br youtubeMediaByteRange, size int64) youtubeMediaByteRange {
	if br.end >= size {
		br.end = size - 1
	}
	maxEnd := br.start + youtubeMediaStreamChunkBytes - 1
	if br.end > maxEnd {
		br.end = maxEnd
	}
	return br
}

func serveYouTubeMediaRange(w http.ResponseWriter, r *http.Request, f *os.File, fi os.FileInfo, br youtubeMediaByteRange, contentType string) error {
	if br.start < 0 || br.end < br.start || br.end >= fi.Size() {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", fi.Size()))
		http.Error(w, "Requested Range Not Satisfiable", http.StatusRequestedRangeNotSatisfiable)
		return nil
	}
	length := br.end - br.start + 1
	if contentType != "" {
		w.Header().Set("Content-Type", contentType)
	}
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Content-Length", strconv.FormatInt(length, 10))
	w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", br.start, br.end, fi.Size()))
	w.Header().Set("Last-Modified", fi.ModTime().UTC().Format(http.TimeFormat))
	w.WriteHeader(http.StatusPartialContent)
	if r.Method == http.MethodHead {
		return nil
	}
	if _, err := f.Seek(br.start, io.SeekStart); err != nil {
		return err
	}
	_, err := io.CopyN(w, f, length)
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}

func handleYouTubeMedia(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	relative := strings.TrimPrefix(r.URL.Path, videoLibraryMediaPath)
	relative = strings.TrimPrefix(relative, "/")
	if relative == "" || strings.Contains(relative, "..") {
		sendJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid media path"})
		return
	}
	relative = cleanAListRelativePath(relative)
	if !isVideoLibraryResourcePath(relative) {
		sendJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid media path"})
		return
	}

	cleanRelative := filepath.Clean(relative)
	roots := []string{youtubeMediaDir}
	if strings.TrimSpace(youtubeHostedMediaDir) != "" && youtubeHostedMediaDir != youtubeMediaDir {
		roots = append(roots, youtubeHostedMediaDir)
	}
	var cleanPath string
	for _, root := range roots {
		candidate := filepath.Join(root, cleanRelative)
		cleanRoot, _ := filepath.Abs(root)
		candidateAbs, _ := filepath.Abs(candidate)
		if (!strings.HasPrefix(candidateAbs, cleanRoot+string(os.PathSeparator)) && candidateAbs != cleanRoot) || candidateAbs == "" {
			continue
		}
		if _, err := os.Stat(candidateAbs); err == nil {
			cleanPath = candidateAbs
			break
		}
	}
	if cleanPath == "" {
		sendJSON(w, http.StatusNotFound, map[string]string{"error": "Media not found"})
		return
	}

	f, err := os.Open(cleanPath)
	if err != nil {
		sendJSON(w, http.StatusNotFound, map[string]string{"error": "Media not found"})
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || fi.IsDir() {
		sendJSON(w, http.StatusNotFound, map[string]string{"error": "Media not found"})
		return
	}
	contentType := mime.TypeByExtension(filepath.Ext(fi.Name()))
	if contentType != "" {
		w.Header().Set("Content-Type", contentType)
	}
	rangeHeader := strings.TrimSpace(r.Header.Get("Range"))
	log.Printf("[YOUTUBE][media] start method=%s range=%s size=%d path=%s", r.Method, summarizeText(rangeHeader, 80), fi.Size(), summarizeText(cleanRelative, 160))
	if isLargeYouTubeVideoMedia(cleanPath, fi.Size()) {
		if rangeHeader == "" && r.Method == http.MethodGet {
			end := youtubeMediaStreamChunkBytes - 1
			if end >= fi.Size() {
				end = fi.Size() - 1
			}
			err := serveYouTubeMediaRange(w, r, f, fi, youtubeMediaByteRange{start: 0, end: end}, contentType)
			log.Printf("[YOUTUBE][media] done method=%s range=%s effectiveRange=bytes=0-%d size=%d duration=%s path=%s err=%v", r.Method, summarizeText(rangeHeader, 80), end, fi.Size(), time.Since(started).Round(time.Millisecond), summarizeText(cleanRelative, 160), err)
			return
		}
		if rangeHeader != "" {
			if br, ok := parseYouTubeMediaRange(rangeHeader, fi.Size()); ok {
				br = clampYouTubeMediaRange(br, fi.Size())
				err := serveYouTubeMediaRange(w, r, f, fi, br, contentType)
				log.Printf("[YOUTUBE][media] done method=%s range=%s effectiveRange=bytes=%d-%d size=%d duration=%s path=%s err=%v", r.Method, summarizeText(rangeHeader, 80), br.start, br.end, fi.Size(), time.Since(started).Round(time.Millisecond), summarizeText(cleanRelative, 160), err)
				return
			}
			w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", fi.Size()))
			http.Error(w, "Requested Range Not Satisfiable", http.StatusRequestedRangeNotSatisfiable)
			log.Printf("[YOUTUBE][media] done method=%s range=%s effectiveRange=invalid size=%d duration=%s path=%s", r.Method, summarizeText(rangeHeader, 80), fi.Size(), time.Since(started).Round(time.Millisecond), summarizeText(cleanRelative, 160))
			return
		}
	}
	http.ServeContent(w, r, fi.Name(), fi.ModTime(), f)
	log.Printf("[YOUTUBE][media] done method=%s range=%s size=%d duration=%s path=%s", r.Method, summarizeText(rangeHeader, 80), fi.Size(), time.Since(started).Round(time.Millisecond), summarizeText(cleanRelative, 160))
}

func ensureVideoSourceProfile(sourceURL string) videoSourceProfile {
	sourceURL = strings.TrimSpace(sourceURL)
	if sourceURL == "" || !isProbablyVideoListURL(sourceURL) {
		return videoSourceProfile{}
	}
	if profile, ok := loadVideoSourceProfile(sourceURL); ok && strings.TrimSpace(profile.AvatarFile) != "" {
		if avatarFile := normalizeVideoSourceAvatarFile(sourceURL, profile.AvatarFile); avatarFile != "" {
			profile.AvatarFile = avatarFile
		}
		if _, err := os.Stat(filepath.Join(youtubeMediaDir, filepath.FromSlash(profile.AvatarFile))); err == nil {
			return profile
		}
	}
	profile, err := fetchVideoSourceProfile(sourceURL)
	if err != nil {
		log.Printf("[YOUTUBE] fetch source profile failed url=%s err=%v", summarizeVideoURLForLog(sourceURL), err)
		if cached, ok := loadVideoSourceProfile(sourceURL); ok {
			return cached
		}
		return videoSourceProfile{SourceURL: sourceURL}
	}
	if avatarFile := downloadVideoSourceAvatar(sourceURL, profile.AvatarCandidates); avatarFile != "" {
		profile.AvatarFile = avatarFile
	}
	if err := saveVideoSourceProfile(sourceURL, profile); err != nil {
		log.Printf("[YOUTUBE] save source profile failed url=%s err=%v", summarizeVideoURLForLog(sourceURL), err)
	}
	return profile
}

func fetchVideoSourceProfile(sourceURL string) (videoSourceProfile, error) {
	cmd, err := buildYtDlpCommand(
		"--flat-playlist",
		"--playlist-items", "0",
		"--dump-single-json",
		"--extractor-args", ytDlpYouTubeExtractorArgs(),
		sourceURL,
	)
	if err != nil {
		return videoSourceProfile{}, err
	}
	cmd.Dir = repoRoot
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	data, err := runYtDlpJSONCommand(ctx, cmd, "source-profile:"+summarizeVideoURLForLog(sourceURL))
	if err != nil {
		return videoSourceProfile{}, err
	}
	var raw struct {
		ID          string `json:"id"`
		Title       string `json:"title"`
		Uploader    string `json:"uploader"`
		Channel     string `json:"channel"`
		ChannelID   string `json:"channel_id"`
		UploaderURL string `json:"uploader_url"`
		ChannelURL  string `json:"channel_url"`
		Thumbnail   string `json:"thumbnail"`
		Thumbnails  []struct {
			URL    string `json:"url"`
			Width  *int   `json:"width"`
			Height *int   `json:"height"`
		} `json:"thumbnails"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return videoSourceProfile{}, err
	}
	title := cleanVideoSourceTitle(firstNonBlank(raw.Channel, raw.Uploader, raw.Title, raw.ID))
	candidates := videoSourceAvatarCandidates(raw.Thumbnail, raw.Thumbnails)
	return videoSourceProfile{
		SourceURL:        sourceURL,
		Title:            title,
		AvatarURL:        firstNonBlank(candidates...),
		AvatarCandidates: candidates,
		UpdatedAt:        time.Now().Format(time.RFC3339),
	}, nil
}

func cleanVideoSourceTitle(value string) string {
	value = strings.TrimSpace(value)
	value = strings.TrimSuffix(value, " - Videos")
	value = strings.TrimSuffix(value, " - videos")
	return strings.TrimSpace(value)
}

func videoSourceAvatarCandidates(
	thumbnail string,
	thumbnails []struct {
		URL    string `json:"url"`
		Width  *int   `json:"width"`
		Height *int   `json:"height"`
	},
) []string {
	type candidate struct {
		url   string
		score int
	}
	candidates := []candidate{}
	add := func(raw string, width *int, height *int) {
		value := strings.TrimSpace(raw)
		if value == "" {
			return
		}
		score := 0
		if width != nil && height != nil && *width > 0 && *height > 0 {
			diff := *width - *height
			if diff < 0 {
				diff = -diff
			}
			score = 10000 - diff
			if diff <= 4 {
				score += 10000
			}
		}
		lower := strings.ToLower(value)
		if strings.Contains(lower, "-no-rj") || strings.Contains(lower, "s900-c") || strings.Contains(lower, "=s0") {
			score += 5000
		}
		if strings.Contains(lower, "fcrop64") {
			score -= 4000
		}
		candidates = append(candidates, candidate{url: value, score: score})
	}
	for _, item := range thumbnails {
		add(item.URL, item.Width, item.Height)
	}
	add(thumbnail, nil, nil)
	sort.SliceStable(candidates, func(i, j int) bool {
		return candidates[i].score > candidates[j].score
	})
	values := make([]string, 0, len(candidates))
	for _, item := range candidates {
		values = append(values, item.url)
	}
	return uniqueNonBlank(values)
}

func downloadVideoSourceAvatar(sourceURL string, candidates []string) string {
	candidates = uniqueNonBlank(candidates)
	if len(candidates) == 0 {
		return ""
	}
	dir := videoSourceProfileDir(sourceURL)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return ""
	}
	client := http.Client{Timeout: 20 * time.Second}
	for _, raw := range candidates {
		req, err := http.NewRequest(http.MethodGet, raw, nil)
		if err != nil {
			continue
		}
		req.Header.Set("User-Agent", "Mozilla/5.0 FocusLearning/1.0")
		resp, err := client.Do(req)
		if err != nil {
			continue
		}
		func() {
			defer resp.Body.Close()
			if resp.StatusCode < 200 || resp.StatusCode >= 300 {
				return
			}
			ext := avatarExtensionFromURL(raw, resp.Header.Get("Content-Type"))
			target := filepath.Join(dir, "avatar"+ext)
			tmp := target + ".tmp"
			file, err := os.Create(tmp)
			if err != nil {
				return
			}
			defer file.Close()
			written, err := io.Copy(file, io.LimitReader(resp.Body, 4*1024*1024+1))
			if err != nil || written <= 0 || written > 4*1024*1024 {
				_ = os.Remove(tmp)
				return
			}
			_ = file.Close()
			if err := os.Rename(tmp, target); err != nil {
				_ = os.Remove(tmp)
				return
			}
		}()
		if file := findSourceAvatarFile(dir); file != "" {
			if rel, err := filepath.Rel(youtubeMediaDir, file); err == nil {
				log.Printf("[YOUTUBE] source avatar cached url=%s file=%s", summarizeVideoURLForLog(sourceURL), rel)
				return filepath.ToSlash(rel)
			}
		}
	}
	return ""
}

func avatarExtensionFromURL(rawURL string, contentType string) string {
	if exts, err := mime.ExtensionsByType(strings.Split(contentType, ";")[0]); err == nil && len(exts) > 0 {
		return exts[0]
	}
	if parsed, err := url.Parse(rawURL); err == nil {
		if ext := filepath.Ext(parsed.Path); ext != "" && len(ext) <= 6 {
			return ext
		}
	}
	return ".jpg"
}

func findSourceAvatarFile(dir string) string {
	matches, _ := filepath.Glob(filepath.Join(dir, "avatar.*"))
	for _, file := range matches {
		if strings.HasSuffix(file, ".tmp") {
			continue
		}
		if info, err := os.Stat(file); err == nil && !info.IsDir() && info.Size() > 0 {
			return file
		}
	}
	return ""
}

func videoSourceProfileDir(sourceURL string) string {
	relative := videoSourceProfileRelativeDir(sourceURL)
	if relative == "" {
		return filepath.Join(youtubeMediaDir, filepath.FromSlash(videoSourceProfileRootRelative), "unknown")
	}
	return filepath.Join(youtubeMediaDir, filepath.FromSlash(relative))
}

func videoSourceProfileRelativeDir(sourceURL string) string {
	key := normalizeVideoSourceURL(sourceURL)
	if key == "" {
		key = strings.TrimSpace(sourceURL)
	}
	if key == "" {
		return ""
	}
	return joinAListRelative(videoSourceProfileRootRelative, shortHash(key))
}

func videoSourceProfilePath(sourceURL string) string {
	return filepath.Join(videoSourceProfileDir(sourceURL), "profile.json")
}

func loadVideoSourceProfile(sourceURL string) (videoSourceProfile, bool) {
	data, err := os.ReadFile(videoSourceProfilePath(sourceURL))
	if err != nil {
		return videoSourceProfile{}, false
	}
	var profile videoSourceProfile
	if err := json.Unmarshal(data, &profile); err != nil {
		return videoSourceProfile{}, false
	}
	if strings.TrimSpace(profile.SourceURL) == "" {
		profile.SourceURL = sourceURL
	}
	if avatarFile := normalizeVideoSourceAvatarFile(sourceURL, profile.AvatarFile); avatarFile != "" {
		profile.AvatarFile = avatarFile
	}
	return profile, true
}

func saveVideoSourceProfile(sourceURL string, profile videoSourceProfile) error {
	if err := os.MkdirAll(videoSourceProfileDir(sourceURL), 0o755); err != nil {
		return err
	}
	if strings.TrimSpace(profile.SourceURL) == "" {
		profile.SourceURL = sourceURL
	}
	if strings.TrimSpace(profile.UpdatedAt) == "" {
		profile.UpdatedAt = time.Now().Format(time.RFC3339)
	}
	data, err := json.MarshalIndent(profile, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(videoSourceProfilePath(sourceURL), append(data, '\n'), 0o644)
}

func applyVideoSourceProfile(r *http.Request, info videoInfo) videoInfo {
	sourceURL := strings.TrimSpace(info.SourceURL)
	if sourceURL == "" {
		info.SourceTitle = firstNonBlank(info.SourceTitle, info.Uploader)
		return info
	}
	profile, ok := loadVideoSourceProfile(sourceURL)
	if !ok {
		go ensureVideoSourceProfile(sourceURL)
		info.SourceTitle = firstNonBlank(info.SourceTitle, info.Uploader)
		return info
	}
	info.SourceTitle = firstNonBlank(profile.Title, info.SourceTitle, info.Uploader)
	avatarFile := normalizeVideoSourceAvatarFile(sourceURL, profile.AvatarFile)
	if avatarFile == "" {
		go ensureVideoSourceProfile(sourceURL)
		return info
	}
	if _, err := os.Stat(filepath.Join(youtubeMediaDir, filepath.FromSlash(avatarFile))); err != nil {
		go ensureVideoSourceProfile(sourceURL)
		return info
	}
	info.SourceAvatarURL = avatarFile
	info.SourceAvatarURLCandidates = []string{avatarFile}
	return info
}

func normalizeVideoSourceAvatarFile(sourceURL string, avatarFile string) string {
	relative := cleanAListRelativePath(avatarFile)
	if relative == "" {
		return ""
	}
	if isVideoSourceProfileRelativePath(relative) {
		return relative
	}
	const legacyProfilePrefix = "source_profiles/"
	if strings.HasPrefix(relative, legacyProfilePrefix) {
		return joinAListRelative(videoSourceProfileRootRelative, strings.TrimPrefix(relative, legacyProfilePrefix))
	}
	if filepath.Base(relative) == relative {
		if dir := videoSourceProfileRelativeDir(sourceURL); dir != "" {
			return joinAListRelative(dir, relative)
		}
	}
	return ""
}

type playlistDatabaseRefreshFilter struct {
	entries             []playlistVideoEntry
	dbReadySkipped      int
	dbMissingIncomplete int
	dbCheckFailed       int
}

type playlistDatabaseRefreshScan struct {
	sourceURL         string
	entries           []playlistVideoEntry
	entryIDs          []string
	reportedEntries   int
	enumeratedEntries int
	scanWindow        int
	serverLatestID    string
	filtered          playlistDatabaseRefreshFilter
}

type configuredVideoSyncTarget struct {
	index             int
	videoURL          string
	metadataLimit     int
	subtitleLanguages string
	isPlaylist        bool
}

type playlistUpdateTask struct {
	target configuredVideoSyncTarget
	scan   playlistDatabaseRefreshScan
}

type playlistScanJobResult struct {
	target configuredVideoSyncTarget
	scan   playlistDatabaseRefreshScan
	err    error
}

func downloadVideoURLMetadata(videoURL string, recentDays int, metadataLimit int, subtitleLanguages string) error {
	if err := os.MkdirAll(youtubeMediaDir, 0o755); err != nil {
		return err
	}
	videoURL = normalizeVideoListURLForEnumeration(videoURL)
	if isProbablyVideoListURL(videoURL) {
		log.Printf("[YOUTUBE] server-db playlist prepare url=%s", summarizeVideoURLForLog(videoURL))
		updateVideoSyncStatus(func(status *videoSyncStatus) {
			status.CurrentStep = "scanning_list"
			status.CurrentURLTotalEntries = 0
			status.CurrentURLReportedEntries = 0
			status.CurrentURLEnumeratedEntries = 0
			status.CurrentURLEligibleEntries = 0
			status.CurrentURLCompletedEntries = 0
			status.CurrentVideoID = ""
			status.CurrentVideoTitle = ""
		})
		scan, err := scanPlaylistVideoURLForDatabaseRefresh(videoURL, recentDays, metadataLimit)
		if err != nil {
			return err
		}
		if err := recordPlaylistScanSource(scan); err != nil {
			log.Printf("[YOUTUBE] record playlist source ids failed url=%s ids=%v err=%v", videoURL, scan.entryIDs, err)
		}
		eligibleEntries := scan.filtered.entries
		updateVideoSyncStatus(func(status *videoSyncStatus) {
			status.CurrentStep = "hydrating_list_metadata"
			status.CurrentURLTotalEntries = scan.enumeratedEntries
			status.CurrentURLReportedEntries = scan.reportedEntries
			status.CurrentURLEnumeratedEntries = scan.enumeratedEntries
			status.CurrentURLScanWindowStart = 0
			status.CurrentURLScanWindowEnd = 0
			status.CurrentURLEligibleEntries = len(eligibleEntries)
			status.CurrentURLCompletedEntries = 0
			status.SyncMode = "server_db"
			if len(eligibleEntries) > 0 {
				status.LastOutputExcerpt = fmt.Sprintf("服务端最新 ID=%s；扫描最新 %d 个，数据库已存在 %d 个，待补齐 %d 个", firstNonBlank(scan.serverLatestID, "未知"), scan.scanWindow, scan.filtered.dbReadySkipped, len(eligibleEntries))
			} else {
				status.LastOutputExcerpt = fmt.Sprintf("服务端最新 ID=%s；扫描最新 %d 个，数据库已存在 %d 个，本轮无待补齐视频", firstNonBlank(scan.serverLatestID, "未知"), scan.scanWindow, scan.filtered.dbReadySkipped)
			}
		})
		if err := hydratePlaylistVideoMetadata(videoURL, eligibleEntries, subtitleLanguages, scan.filtered.dbReadySkipped); err != nil {
			return err
		}
		return nil
	}
	ensureVideoSourceProfile(videoURL)
	parsedID := videoIDFromYouTubeURL(videoURL)
	if parsedID != "" {
		if downloaded, err := isVideoDownloadedInDB(parsedID); err != nil {
			log.Printf("[YOUTUBE] single video db-ready check failed id=%s url=%s err=%v", parsedID, summarizeVideoURLForLog(videoURL), err)
		} else if downloaded {
			log.Printf("[YOUTUBE] single video skipped; db already ready id=%s url=%s", parsedID, summarizeVideoURLForLog(videoURL))
			return nil
		}
	}
	beforeIDs := listVideoDirectoryIDs()
	updateVideoSyncStatus(func(status *videoSyncStatus) {
		status.CurrentStep = "hydrating_single_metadata"
		status.CurrentURLTotalEntries = 1
		status.CurrentURLReportedEntries = 1
		status.CurrentURLEnumeratedEntries = 1
		status.CurrentURLEligibleEntries = 1
		status.CurrentURLCompletedEntries = 0
		status.CurrentVideoID = ""
		status.CurrentVideoTitle = ""
	})
	if err := downloadVideoMetadataOnly(videoURL, subtitleLanguages); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return fmt.Errorf("yt-dlp timed out after %s: %w", ytDlpTimeout(), err)
		}
		return err
	}
	if parsedID != "" {
		publishVideoMetadataEventFromDir(parsedID, videoStorageDirForSource(videoURL, parsedID), videoURL)
	}
	updateVideoSyncStatus(func(status *videoSyncStatus) {
		status.CurrentURLCompletedEntries = 1
	})
	afterIDs := listVideoDirectoryIDs()
	associatedIDs := newVideoIDs(beforeIDs, afterIDs)
	if parsedID != "" {
		associatedIDs = append(associatedIDs, parsedID)
	}
	for _, associatedID := range uniqueNonBlank(associatedIDs) {
		if err := downloadHostedVideoFile(associatedID, videoURL, videoURL); err != nil {
			return err
		}
		maybeGenerateHostedSubtitleForVideo(videoURL, associatedID, videoStorageDirForSource(videoURL, associatedID), subtitleLanguages)
		publishVideoMetadataEventFromDir(associatedID, videoStorageDirForSource(videoURL, associatedID), videoURL)
	}
	if err := recordVideoSource(videoURL, associatedIDs); err != nil {
		log.Printf("[YOUTUBE] record configured video source failed url=%s ids=%v err=%v", videoURL, associatedIDs, err)
	}
	return nil
}

func supplementPlaylistEntriesFromSourceIndex(videoURL string, entries []playlistVideoEntry) ([]playlistVideoEntry, int, int) {
	index, err := loadVideoSourceIndex()
	if err != nil {
		log.Printf("[YOUTUBE] load source index for supplement failed url=%s err=%v", summarizeVideoURLForLog(videoURL), err)
		return entries, 0, 0
	}
	indexedIDs := videoIDsForIndexedSource(index, videoURL)
	if len(indexedIDs) == 0 {
		return entries, 0, 0
	}
	seen := playlistEntryKeySet(entries)
	supplemented := append([]playlistVideoEntry(nil), entries...)
	added := 0
	for _, videoID := range indexedIDs {
		videoID = strings.TrimSpace(videoID)
		if videoID == "" || seen[videoID] {
			continue
		}
		seen[videoID] = true
		supplemented = append(supplemented, playlistVideoEntry{
			ID:         videoID,
			WebpageURL: "https://www.youtube.com/watch?v=" + videoID,
			URL:        "https://www.youtube.com/watch?v=" + videoID,
			Index:      len(supplemented),
		})
		added++
	}
	if added == 0 {
		return entries, 0, len(indexedIDs)
	}
	sortPlaylistEntries(supplemented)
	return supplemented, added, len(indexedIDs)
}

func playlistEntriesForDatabaseRefresh(entries []playlistVideoEntry, metadataLimit int) []playlistVideoEntry {
	if len(entries) == 0 {
		return nil
	}
	limit := metadataLimit
	if limit <= 0 {
		limit = 1
	}
	return limitPlaylistEntries(entries, limit)
}

func filterPlaylistEntriesNeedingDatabaseRefresh(videoURL string, entries []playlistVideoEntry) playlistDatabaseRefreshFilter {
	result := playlistDatabaseRefreshFilter{
		entries: make([]playlistVideoEntry, 0, len(entries)),
	}
	for _, entry := range entries {
		if canonicalPlaylistEntryVideoURL(entry) == "" {
			continue
		}
		videoID := strings.TrimSpace(entry.ID)
		if videoID == "" {
			result.entries = append(result.entries, entry)
			result.dbMissingIncomplete++
			continue
		}
		downloaded, err := isVideoDownloadedInDB(videoID)
		if err != nil {
			log.Printf("[YOUTUBE] db-ready playlist filter failed source=%s id=%s err=%v", summarizeVideoURLForLog(videoURL), videoID, err)
			result.entries = append(result.entries, entry)
			result.dbMissingIncomplete++
			result.dbCheckFailed++
			continue
		}
		if downloaded {
			result.dbReadySkipped++
			continue
		}
		result.entries = append(result.entries, entry)
		result.dbMissingIncomplete++
	}
	return result
}

func scanPlaylistVideoURLForDatabaseRefresh(videoURL string, recentDays int, metadataLimit int) (playlistDatabaseRefreshScan, error) {
	videoURL = normalizeVideoListURLForEnumeration(videoURL)
	ensureVideoSourceProfileInBackground(videoURL)
	playlistResult, err := fetchPlaylistEntriesForDatabaseRefresh(videoURL, metadataLimit)
	if err != nil {
		return playlistDatabaseRefreshScan{}, err
	}
	entries := playlistResult.Entries
	totalEntries := len(entries)
	reportedEntries := playlistResult.ReportedCount
	if reportedEntries <= 0 {
		reportedEntries = totalEntries
	}
	entryIDs := make([]string, 0, len(entries))
	for _, entry := range entries {
		if strings.TrimSpace(entry.ID) != "" {
			entryIDs = append(entryIDs, entry.ID)
		}
	}
	serverLatestID := ""
	if len(entries) > 0 {
		serverLatestID = strings.TrimSpace(entries[0].ID)
	}
	scanEntries := playlistEntriesForDatabaseRefresh(entries, metadataLimit)
	filtered := filterPlaylistEntriesNeedingDatabaseRefresh(videoURL, scanEntries)
	log.Printf("[YOUTUBE] server-db playlist candidates url=%s reported=%d enumerated=%d scanWindow=%d serverLatest=%s dbReadySkipped=%d dbMissingOrIncomplete=%d dbCheckFailed=%d eligible=%d metadataLimit=%d recentDays=%d", summarizeVideoURLForLog(videoURL), reportedEntries, totalEntries, len(scanEntries), serverLatestID, filtered.dbReadySkipped, filtered.dbMissingIncomplete, filtered.dbCheckFailed, len(filtered.entries), metadataLimit, recentDays)
	return playlistDatabaseRefreshScan{
		sourceURL:         videoURL,
		entries:           entries,
		entryIDs:          entryIDs,
		reportedEntries:   reportedEntries,
		enumeratedEntries: totalEntries,
		scanWindow:        len(scanEntries),
		serverLatestID:    serverLatestID,
		filtered:          filtered,
	}, nil
}

func recordPlaylistScanSource(scan playlistDatabaseRefreshScan) error {
	if strings.TrimSpace(scan.sourceURL) == "" || len(scan.entryIDs) == 0 {
		return nil
	}
	return recordVideoSource(scan.sourceURL, scan.entryIDs)
}

func ensureVideoSourceProfileInBackground(sourceURL string) {
	sourceURL = strings.TrimSpace(sourceURL)
	if sourceURL == "" || !isProbablyVideoListURL(sourceURL) {
		return
	}
	if profile, ok := loadVideoSourceProfile(sourceURL); ok && strings.TrimSpace(profile.AvatarFile) != "" {
		if _, err := os.Stat(filepath.Join(youtubeMediaDir, profile.AvatarFile)); err == nil {
			return
		}
	}
	go ensureVideoSourceProfile(sourceURL)
}

func hydratePlaylistVideoMetadata(videoURL string, entries []playlistVideoEntry, subtitleLanguages string, preFilteredDBReadySkipped int) error {
	type metadataTask struct {
		index        int
		entry        playlistVideoEntry
		url          string
		needMetadata bool
		publish      bool
	}
	tasks := make([]metadataTask, 0, len(entries))
	visibleEntryKey := ""
	if len(entries) > 0 {
		visibleEntryKey = firstNonBlank(entries[0].ID, entries[0].WebpageURL, entries[0].URL)
	}
	completed := 0
	dbReadySkipped := 0
	localReadySkipped := 0
	for index, entry := range entries {
		targetURL := canonicalPlaylistEntryVideoURL(entry)
		if targetURL == "" {
			completed++
			continue
		}
		if downloaded, err := isVideoDownloadedInDB(entry.ID); err != nil {
			log.Printf("[YOUTUBE] db-ready check failed source=%s id=%s err=%v", summarizeVideoURLForLog(videoURL), entry.ID, err)
		} else if downloaded {
			completed++
			dbReadySkipped++
			continue
		}
		hasMetadata := hasHydratedVideoMetadata(entry.ID)
		hasHostedVideo := false
		if _, hostedFile, err := findHostedVideoFile(entry.ID); err == nil && hostedFile != "" {
			hasHostedVideo = true
		}
		needsSubtitle := preferredSubtitleAvailableForSource(videoURL, entry.ID, subtitleLanguages) && !hasHostedPreferredSubtitleForSource(videoURL, entry.ID, subtitleLanguages)
		if hasMetadata && hasHostedVideo && !needsSubtitle {
			completed++
			localReadySkipped++
			continue
		}
		tasks = append(tasks, metadataTask{
			index:        index,
			entry:        entry,
			url:          targetURL,
			needMetadata: !hasMetadata || needsSubtitle,
			publish:      firstNonBlank(entry.ID, entry.WebpageURL, entry.URL) == visibleEntryKey,
		})
	}
	if len(tasks) == 0 {
		updateVideoSyncStatus(func(status *videoSyncStatus) {
			status.CurrentStep = "hydrating_video_metadata"
			status.CurrentURLCompletedEntries = completed
			status.CurrentVideoID = ""
			status.CurrentVideoTitle = ""
			status.LastOutputExcerpt = fmt.Sprintf("待处理 0 个，数据库已存在 %d 个，本地复用 %d 个", preFilteredDBReadySkipped+dbReadySkipped, localReadySkipped)
			status.LastUpdatedAt = time.Now().Format(time.RFC3339)
		})
		log.Printf("[YOUTUBE] metadata hydrate queue url=%s eligible=%d runnable=0 skipped_db_ready=%d skipped_local_ready=%d workers=0", summarizeVideoURLForLog(videoURL), len(entries), preFilteredDBReadySkipped+dbReadySkipped, localReadySkipped)
		return nil
	}

	workerCount := ytDlpMetadataHydrateConcurrency()
	if workerCount > len(tasks) {
		workerCount = len(tasks)
	}
	log.Printf("[YOUTUBE] metadata hydrate queue url=%s eligible=%d runnable=%d skipped_db_ready=%d skipped_local_ready=%d skipped_total=%d workers=%d", summarizeVideoURLForLog(videoURL), len(entries), len(tasks), preFilteredDBReadySkipped+dbReadySkipped, localReadySkipped, completed, workerCount)
	updateVideoSyncStatus(func(status *videoSyncStatus) {
		status.CurrentStep = "hydrating_video_metadata"
		status.CurrentURLCompletedEntries = completed
		status.CurrentVideoID = ""
		status.CurrentVideoTitle = ""
		status.LastOutputExcerpt = fmt.Sprintf("待处理 %d 个，数据库已存在 %d 个，本地复用 %d 个，并发 %d", len(tasks), preFilteredDBReadySkipped+dbReadySkipped, localReadySkipped, workerCount)
		status.LastUpdatedAt = time.Now().Format(time.RFC3339)
	})

	taskCh := make(chan metadataTask)
	errCh := make(chan error, len(tasks))
	var wg sync.WaitGroup
	var progressMu sync.Mutex

	for workerIndex := 0; workerIndex < workerCount; workerIndex++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for task := range taskCh {
				progressMu.Lock()
				currentCompleted := completed
				progressMu.Unlock()
				updateVideoSyncStatus(func(status *videoSyncStatus) {
					status.CurrentStep = "hydrating_video_metadata"
					status.CurrentURLCompletedEntries = currentCompleted
					status.CurrentVideoID = task.entry.ID
					status.CurrentVideoTitle = task.entry.Title
					status.LastUpdatedAt = time.Now().Format(time.RFC3339)
				})
				if task.needMetadata {
					if err := downloadVideoMetadataOnlyToRoot(task.url, videoStorageRootForSource(videoURL), subtitleLanguages); err != nil {
						errCh <- fmt.Errorf("hydrate playlist entry %d id=%s failed: %w", task.index+1, task.entry.ID, err)
						continue
					}
					if task.publish {
						publishVideoMetadataEventFromDir(task.entry.ID, videoStorageDirForSource(videoURL, task.entry.ID), videoURL)
					}
				}
				if err := downloadHostedVideoFile(task.entry.ID, task.url, videoURL); err != nil {
					errCh <- fmt.Errorf("download playlist video %d id=%s failed: %w", task.index+1, task.entry.ID, err)
					continue
				}
				maybeGenerateHostedSubtitleForVideo(videoURL, task.entry.ID, videoStorageDirForSource(videoURL, task.entry.ID), subtitleLanguages)
				publishPlaylistVideoMetadataEventFromDir(task.entry, videoStorageDirForSource(videoURL, task.entry.ID), videoURL)
				progressMu.Lock()
				completed++
				currentCompleted = completed
				progressMu.Unlock()
				updateVideoSyncStatus(func(status *videoSyncStatus) {
					status.CurrentURLCompletedEntries = currentCompleted
					status.CurrentVideoID = task.entry.ID
					status.CurrentVideoTitle = task.entry.Title
					status.LastUpdatedAt = time.Now().Format(time.RFC3339)
				})
			}
		}()
	}
	for _, task := range tasks {
		taskCh <- task
	}
	close(taskCh)
	wg.Wait()
	close(errCh)

	failed := 0
	var firstErr error
	for err := range errCh {
		if err == nil {
			continue
		}
		failed++
		if firstErr == nil {
			firstErr = err
		}
		log.Printf("[YOUTUBE] metadata hydrate entry failed but continuing source=%s err=%v", summarizeVideoURLForLog(videoURL), err)
	}
	if failed > 0 {
		updateVideoSyncStatus(func(status *videoSyncStatus) {
			status.LastError = fmt.Sprintf("%d video metadata hydrate task(s) failed; latest=%v", failed, firstErr)
			status.LastOutputExcerpt = summarizeText(status.LastError, 1000)
			status.LastUpdatedAt = time.Now().Format(time.RFC3339)
		})
	}
	return nil
}

func hasHydratedVideoMetadata(videoID string) bool {
	videoID = strings.TrimSpace(videoID)
	if videoID == "" {
		return false
	}
	dir, err := findVideoDirByID(videoID)
	if err != nil || !dirExists(dir) {
		return false
	}
	return len(readDirectVideoURLCandidates(dir)) > 0
}

func isVideoDownloadedInDB(videoID string) (bool, error) {
	videoID = strings.TrimSpace(videoID)
	if videoID == "" {
		return false, nil
	}
	db, err := openVideoSourceDB()
	if err != nil {
		return false, err
	}
	defer db.Close()
	var readyState string
	var hasVideo int
	var hasThumbnail int
	var hasSubtitle int
	err = db.QueryRow(`
		SELECT ready_state, has_video, has_thumbnail, has_subtitle
		FROM videos
		WHERE deleted_at = '' AND video_id = ?
		ORDER BY db_updated_at DESC LIMIT 1`, videoID).Scan(&readyState, &hasVideo, &hasThumbnail, &hasSubtitle)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return readyState == "ready" && hasVideo != 0 && hasThumbnail != 0 && hasSubtitle != 0, nil
}

func preferredSubtitleAvailableForSource(sourceURL string, videoID string, subtitleLanguages string) bool {
	preferredLanguage := normalizeSubtitleLanguage(subtitleLanguages)
	if preferredLanguage == "" {
		return false
	}
	dir := videoStorageDirForSource(sourceURL, videoID)
	if dir == "" {
		return false
	}
	return len(readSubtitleInfosForLanguage(dir, preferredLanguage)) > 0
}

func hasHostedPreferredSubtitleForSource(sourceURL string, videoID string, subtitleLanguages string) bool {
	preferredLanguage := normalizeSubtitleLanguage(subtitleLanguages)
	if preferredLanguage == "" {
		return false
	}
	dir := videoStorageDirForSource(sourceURL, videoID)
	if dir == "" {
		return false
	}
	for _, file := range findSubtitleFiles(dir) {
		if normalizeSubtitleLanguage(subtitleLanguage(filepath.Base(file))) == preferredLanguage {
			return true
		}
	}
	return false
}

func dirExists(path string) bool {
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	return info.IsDir()
}

func isIncompletePlaylistScan(reportedEntries int, enumeratedEntries int) bool {
	return reportedEntries > 0 && enumeratedEntries > 0 && reportedEntries > enumeratedEntries
}

func shouldAcceptNearCompletePlaylistScan(reportedEntries int, enumeratedEntries int) bool {
	if reportedEntries <= 0 || enumeratedEntries <= 0 || enumeratedEntries > reportedEntries {
		return false
	}
	gap := reportedEntries - enumeratedEntries
	return gap > 0 && gap <= 10
}

func fetchPlaylistEntriesForDatabaseRefresh(videoURL string, metadataLimit int) (playlistEntriesResult, error) {
	videoURL = normalizeVideoListURLForEnumeration(videoURL)
	window := playlistRefreshScanWindow(metadataLimit)
	log.Printf("[YOUTUBE] configured sync using playlist database refresh scan url=%s window=%d", summarizeVideoURLForLog(videoURL), window)
	result, err := fetchPlaylistEntriesPage(videoURL, fmt.Sprintf("1:%d", window), 0, "playlist-refresh")
	if err != nil {
		return playlistEntriesResult{}, err
	}
	result.EnumerationPartial = isIncompletePlaylistScan(result.ReportedCount, len(result.Entries))
	return result, nil
}

func fetchPlaylistEntries(videoURL string, exhaustive bool) (playlistEntriesResult, error) {
	videoURL = normalizeVideoListURLForEnumeration(videoURL)
	log.Printf("[YOUTUBE] configured sync using playlist metadata scan url=%s exhaustive=%t", videoURL, exhaustive)
	initialItems := ""
	if exhaustive {
		initialItems = fmt.Sprintf("1:%d", ytDlpFullPlaylistPageSize())
	} else {
		initialItems = fmt.Sprintf("1:%d", ytDlpPlaylistWindow(1))
	}
	result, err := fetchPlaylistEntriesPage(videoURL, initialItems, 0, "playlist-entries")
	if err != nil {
		return playlistEntriesResult{}, err
	}
	if !exhaustive || !isIncompletePlaylistScan(result.ReportedCount, len(result.Entries)) {
		result.EnumerationPartial = isIncompletePlaylistScan(result.ReportedCount, len(result.Entries))
		return result, nil
	}

	pageSize := ytDlpFullPlaylistPageSize()
	maxWindows := ytDlpFullPlaylistMaxWindows()
	reportedCount := result.ReportedCount
	entries := append([]playlistVideoEntry(nil), result.Entries...)
	seen := playlistEntryKeySet(entries)
	channelURL := result.ChannelURL
	uploaderURL := result.UploaderURL
	emptyWindows := 0
	for windowIndex, start := 0, 1; start <= reportedCount && windowIndex < maxWindows; windowIndex, start = windowIndex+1, start+pageSize {
		end := start + pageSize - 1
		updateVideoSyncStatus(func(status *videoSyncStatus) {
			status.CurrentStep = "scanning_list_window"
			status.CurrentURLReportedEntries = reportedCount
			status.CurrentURLEnumeratedEntries = len(entries)
			status.CurrentURLScanWindowStart = start
			status.CurrentURLScanWindowEnd = end
			status.LastOutputExcerpt = fmt.Sprintf("YouTube 标称 %d 个条目，正在枚举 %d-%d，已发现 %d 个", reportedCount, start, end, len(entries))
		})
		windowResult, err := fetchPlaylistEntriesPage(videoURL, fmt.Sprintf("%d:%d", start, end), start-1, "playlist-window")
		if err != nil {
			log.Printf("[YOUTUBE] playlist window scan failed url=%s range=%d:%d err=%v", summarizeVideoURLForLog(videoURL), start, end, err)
			emptyWindows++
			if emptyWindows >= 3 {
				break
			}
			continue
		}
		if windowResult.ReportedCount > reportedCount {
			reportedCount = windowResult.ReportedCount
		}
		channelURL = firstNonBlank(channelURL, windowResult.ChannelURL)
		uploaderURL = firstNonBlank(uploaderURL, windowResult.UploaderURL)
		added := appendUniquePlaylistEntries(&entries, seen, windowResult.Entries)
		log.Printf("[YOUTUBE] playlist window scanned url=%s range=%d:%d returned=%d added=%d total=%d reported=%d", summarizeVideoURLForLog(videoURL), start, end, len(windowResult.Entries), added, len(entries), reportedCount)
		updateVideoSyncStatus(func(status *videoSyncStatus) {
			status.CurrentURLReportedEntries = reportedCount
			status.CurrentURLEnumeratedEntries = len(entries)
			status.LastOutputExcerpt = fmt.Sprintf("YouTube 标称 %d 个条目，已枚举到 %d 个；最新窗口 %d-%d 新增 %d 个", reportedCount, len(entries), start, end, added)
		})
		if added == 0 {
			emptyWindows++
		} else {
			emptyWindows = 0
		}
		if len(entries) >= reportedCount {
			break
		}
		if emptyWindows >= 3 {
			break
		}
	}
	if exhaustive && isIncompletePlaylistScan(reportedCount, len(entries)) {
		if supplemented, added, indexedTotal := supplementPlaylistEntriesFromSourceIndex(videoURL, entries); added > 0 {
			entries = supplemented
			log.Printf("[YOUTUBE] supplemented playlist entries from source index before fallback url=%s added=%d total=%d indexedTotal=%d reported=%d", summarizeVideoURLForLog(videoURL), added, len(entries), indexedTotal, reportedCount)
			updateVideoSyncStatus(func(status *videoSyncStatus) {
				status.CurrentURLEnumeratedEntries = len(entries)
				status.LastOutputExcerpt = fmt.Sprintf("播放列表窗口枚举后只发现 %d/%d 个条目，已从本地索引补齐 %d 个，当前 %d 个", len(entries)-added, reportedCount, added, len(entries))
			})
		}
	}
	if exhaustive && shouldAcceptNearCompletePlaylistScan(reportedCount, len(entries)) {
		log.Printf("[YOUTUBE] accepting near-complete playlist scan url=%s reported=%d enumerated=%d", summarizeVideoURLForLog(videoURL), reportedCount, len(entries))
		reportedCount = len(entries)
	}
	if isIncompletePlaylistScan(reportedCount, len(entries)) {
		for _, fallbackURL := range playlistFallbackChannelURLs(channelURL, uploaderURL) {
			updateVideoSyncStatus(func(status *videoSyncStatus) {
				status.CurrentStep = "scanning_channel_fallback"
				status.CurrentURLReportedEntries = reportedCount
				status.CurrentURLEnumeratedEntries = len(entries)
				status.CurrentURLScanWindowStart = 0
				status.CurrentURLScanWindowEnd = 0
				status.LastOutputExcerpt = fmt.Sprintf("播放列表只发现 %d/%d 个条目，改用频道补扫：%s", len(entries), reportedCount, summarizeVideoURLForLog(fallbackURL))
			})
			fallbackResult, err := fetchPlaylistEntriesPage(fallbackURL, "", 0, "playlist-channel-fallback")
			if err != nil {
				log.Printf("[YOUTUBE] playlist channel fallback failed source=%s fallback=%s err=%v", summarizeVideoURLForLog(videoURL), summarizeVideoURLForLog(fallbackURL), err)
				continue
			}
			added := appendUniquePlaylistEntries(&entries, seen, fallbackResult.Entries)
			if fallbackResult.ReportedCount > reportedCount {
				reportedCount = fallbackResult.ReportedCount
			}
			log.Printf("[YOUTUBE] playlist channel fallback scanned source=%s fallback=%s returned=%d added=%d total=%d reported=%d", summarizeVideoURLForLog(videoURL), summarizeVideoURLForLog(fallbackURL), len(fallbackResult.Entries), added, len(entries), reportedCount)
			updateVideoSyncStatus(func(status *videoSyncStatus) {
				status.CurrentURLReportedEntries = reportedCount
				status.CurrentURLEnumeratedEntries = len(entries)
				status.LastOutputExcerpt = fmt.Sprintf("频道补扫完成，新增 %d 个，当前发现 %d/%d 个", added, len(entries), reportedCount)
			})
			if added > 0 && !isIncompletePlaylistScan(reportedCount, len(entries)) {
				break
			}
		}
	}
	sortPlaylistEntries(entries)
	return playlistEntriesResult{
		Entries:            entries,
		ReportedCount:      reportedCount,
		EnumerationPartial: isIncompletePlaylistScan(reportedCount, len(entries)),
		ChannelURL:         channelURL,
		UploaderURL:        uploaderURL,
	}, nil
}

func fetchPlaylistEntriesPage(videoURL string, playlistItems string, indexOffset int, label string) (playlistEntriesResult, error) {
	args := []string{
		"--flat-playlist",
		"--dump-single-json",
		"--extractor-args", ytDlpYouTubeExtractorArgs(),
	}
	if strings.TrimSpace(playlistItems) != "" {
		args = append(args, "--playlist-items", playlistItems)
	}
	args = append(args, videoURL)
	cmd, err := buildYtDlpCommand(args...)
	if err != nil {
		return playlistEntriesResult{}, err
	}
	cmd.Dir = repoRoot
	ctx, cancel := context.WithTimeout(context.Background(), ytDlpPlaylistScanTimeout())
	defer cancel()
	output, err := runYtDlpJSONCommand(ctx, cmd, label+":"+videoURL)
	if err != nil {
		return playlistEntriesResult{}, fmt.Errorf("yt-dlp playlist entries failed: %w: %s", err, strings.TrimSpace(string(output)))
	}
	var raw struct {
		Entries       []playlistVideoEntry `json:"entries"`
		PlaylistCount int                  `json:"playlist_count"`
		ChannelURL    string               `json:"channel_url"`
		UploaderURL   string               `json:"uploader_url"`
	}
	if err := json.Unmarshal(output, &raw); err != nil {
		return playlistEntriesResult{}, fmt.Errorf("parse playlist entries failed: %w", err)
	}
	entries := make([]playlistVideoEntry, 0, len(raw.Entries))
	seen := map[string]bool{}
	for index, entry := range raw.Entries {
		if canonicalPlaylistEntryVideoURL(entry) == "" {
			continue
		}
		key := firstNonBlank(entry.ID, entry.WebpageURL, entry.URL)
		if strings.TrimSpace(key) == "" || seen[key] {
			continue
		}
		seen[key] = true
		entry.Index = indexOffset + index
		entries = append(entries, entry)
	}
	sortPlaylistEntries(entries)
	reportedCount := raw.PlaylistCount
	if reportedCount < len(entries) {
		reportedCount = len(entries)
	}
	return playlistEntriesResult{
		Entries:       entries,
		ReportedCount: reportedCount,
		ChannelURL:    raw.ChannelURL,
		UploaderURL:   raw.UploaderURL,
	}, nil
}

func normalizeVideoListURLForEnumeration(videoURL string) string {
	value := strings.TrimSpace(videoURL)
	if value == "" || !isProbablyVideoListURL(value) {
		return value
	}
	parsed, err := url.Parse(value)
	if err != nil {
		return value
	}
	lowerHost := strings.ToLower(parsed.Host)
	if !strings.Contains(lowerHost, "youtube.com") {
		return value
	}
	if parsed.Query().Get("list") != "" {
		return value
	}
	path := strings.TrimRight(parsed.Path, "/")
	if path == "" {
		return value
	}
	lowerPath := strings.ToLower(path)
	if strings.HasSuffix(lowerPath, "/videos") || strings.Contains(lowerPath, "/playlist") {
		return value
	}
	if strings.HasPrefix(path, "/@") || strings.HasPrefix(lowerPath, "/channel/") || strings.HasPrefix(lowerPath, "/c/") || strings.HasPrefix(lowerPath, "/user/") {
		parsed.Path = path + "/videos"
		parsed.RawQuery = ""
		parsed.Fragment = ""
		return parsed.String()
	}
	return value
}

func canonicalPlaylistEntryVideoURL(entry playlistVideoEntry) string {
	for _, raw := range []string{entry.WebpageURL, entry.URL} {
		value := strings.TrimSpace(raw)
		if value == "" {
			continue
		}
		if isYouTubeVideoURL(value) {
			return value
		}
	}
	if isLikelyYouTubeVideoID(entry.ID) {
		return "https://www.youtube.com/watch?v=" + strings.TrimSpace(entry.ID)
	}
	return ""
}

func isYouTubeVideoURL(raw string) bool {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	host := strings.ToLower(parsed.Host)
	path := strings.ToLower(parsed.Path)
	if strings.Contains(host, "youtube.com") {
		return parsed.Query().Get("v") != "" || strings.HasPrefix(path, "/shorts/") || strings.HasPrefix(path, "/live/")
	}
	return strings.Contains(host, "youtu.be") && strings.Trim(path, "/") != ""
}

func videoIDFromYouTubeURL(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	host := strings.ToLower(parsed.Host)
	if strings.Contains(host, "youtu.be") {
		id := strings.Trim(strings.TrimSpace(parsed.Path), "/")
		if isLikelyYouTubeVideoID(id) {
			return id
		}
		return ""
	}
	if !strings.Contains(host, "youtube.com") {
		return ""
	}
	if id := strings.TrimSpace(parsed.Query().Get("v")); isLikelyYouTubeVideoID(id) {
		return id
	}
	parts := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	for i, part := range parts {
		if (part == "shorts" || part == "embed" || part == "live") && i+1 < len(parts) {
			if isLikelyYouTubeVideoID(parts[i+1]) {
				return parts[i+1]
			}
		}
	}
	return ""
}

func isLikelyYouTubeVideoID(id string) bool {
	value := strings.TrimSpace(id)
	if len(value) != 11 {
		return false
	}
	for _, ch := range value {
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '-' || ch == '_' {
			continue
		}
		return false
	}
	return true
}

func sortPlaylistEntries(entries []playlistVideoEntry) {
	sort.SliceStable(entries, func(i, j int) bool {
		return playlistEntryRecency(entries[i]) > playlistEntryRecency(entries[j])
	})
}

func playlistEntryKeySet(entries []playlistVideoEntry) map[string]bool {
	seen := map[string]bool{}
	for _, entry := range entries {
		key := firstNonBlank(entry.ID, entry.WebpageURL, entry.URL)
		if strings.TrimSpace(key) != "" {
			seen[key] = true
		}
	}
	return seen
}

func appendUniquePlaylistEntries(target *[]playlistVideoEntry, seen map[string]bool, incoming []playlistVideoEntry) int {
	added := 0
	for _, entry := range incoming {
		key := firstNonBlank(entry.ID, entry.WebpageURL, entry.URL)
		if strings.TrimSpace(key) == "" || seen[key] {
			continue
		}
		seen[key] = true
		*target = append(*target, entry)
		added++
	}
	return added
}

func playlistFallbackChannelURLs(channelURL string, uploaderURL string) []string {
	candidates := []string{}
	for _, raw := range []string{uploaderURL, channelURL} {
		value := strings.TrimSpace(raw)
		if value == "" {
			continue
		}
		parsed, err := url.Parse(value)
		if err != nil {
			continue
		}
		parsed.RawQuery = ""
		parsed.Fragment = ""
		path := strings.TrimRight(parsed.Path, "/")
		if !strings.HasSuffix(path, "/videos") {
			path += "/videos"
		}
		parsed.Path = path
		candidates = append(candidates, parsed.String())
	}
	return sanitizeVideoURLs(candidates)
}

func filterRecentPlaylistEntries(entries []playlistVideoEntry, recentDays int) []playlistVideoEntry {
	if recentDays <= 0 {
		recentDays = 7
	}
	cutoff := time.Now().AddDate(0, 0, -recentDays).Unix()
	recent := make([]playlistVideoEntry, 0, len(entries))
	unresolved := make([]playlistVideoEntry, 0)
	for _, entry := range entries {
		recency := playlistEntryRecency(entry)
		if recency >= cutoff {
			recent = append(recent, entry)
			continue
		}
		if recency <= 0 {
			hydratedRecency := hydratedVideoPublishedUnix(entry.ID)
			if hydratedRecency >= cutoff {
				recent = append(recent, entry)
				continue
			}
			if !hasHydratedVideoMetadata(entry.ID) {
				unresolved = append(unresolved, entry)
			}
		}
	}
	window := ytDlpPlaylistWindow(recentDays)
	if len(recent) > 0 || len(unresolved) > 0 {
		result := append([]playlistVideoEntry(nil), recent...)
		if len(unresolved) > 0 {
			if len(unresolved) < window {
				window = len(unresolved)
			}
			result = append(result, unresolved[:window]...)
		}
		return result
	}
	if len(entries) < window {
		window = len(entries)
	}
	return append([]playlistVideoEntry(nil), entries[:window]...)
}

func filterNewPlaylistEntries(entries []playlistVideoEntry, knownIDs map[string]bool, syncSince time.Time, hasSyncBaseline bool, keepLatest bool) []playlistVideoEntry {
	result := make([]playlistVideoEntry, 0, len(entries))
	seen := map[string]bool{}
	if keepLatest && len(entries) > 0 {
		result = append(result, entries[0])
		if key := firstNonBlank(entries[0].ID, entries[0].WebpageURL, entries[0].URL); strings.TrimSpace(key) != "" {
			seen[key] = true
		}
	}
	if !hasSyncBaseline {
		return result
	}
	cutoff := syncSince.Unix()
	for _, entry := range entries {
		key := firstNonBlank(entry.ID, entry.WebpageURL, entry.URL)
		if strings.TrimSpace(key) != "" && seen[key] {
			continue
		}
		id := strings.TrimSpace(entry.ID)
		if id != "" && knownIDs[id] {
			continue
		}
		recency := playlistEntryRecency(entry)
		if recency > 0 {
			if recency > cutoff {
				result = append(result, entry)
			}
			continue
		}
		if id != "" {
			result = append(result, entry)
		}
	}
	return result
}

func includeLatestEntryIfPreferredSubtitleMissing(videoURL string, eligible []playlistVideoEntry, entries []playlistVideoEntry, subtitleLanguages string) []playlistVideoEntry {
	if len(entries) == 0 || strings.TrimSpace(subtitleLanguages) == "" {
		return eligible
	}
	latest := entries[0]
	if !preferredSubtitleAvailableForSource(videoURL, latest.ID, subtitleLanguages) ||
		hasHostedPreferredSubtitleForSource(videoURL, latest.ID, subtitleLanguages) {
		return eligible
	}
	latestKey := firstNonBlank(latest.ID, latest.WebpageURL, latest.URL)
	for _, entry := range eligible {
		if firstNonBlank(entry.ID, entry.WebpageURL, entry.URL) == latestKey {
			return eligible
		}
	}
	return append([]playlistVideoEntry{latest}, eligible...)
}

func playlistEntryRecency(entry playlistVideoEntry) int64 {
	if entry.ReleaseTS > 0 {
		return entry.ReleaseTS
	}
	if entry.Timestamp > 0 {
		return entry.Timestamp
	}
	if entry.UploadDate != "" {
		if parsed, err := time.Parse("20060102", entry.UploadDate); err == nil {
			return parsed.Unix()
		}
	}
	return int64(-entry.Index - 1)
}

func hydratedVideoPublishedUnix(videoID string) int64 {
	videoID = strings.TrimSpace(videoID)
	if videoID == "" {
		return 0
	}
	dir, err := findVideoDirByID(videoID)
	if err != nil {
		return 0
	}
	info := readVideoInfo(dir, videoID)
	return videoInfoPublishSortUnix(info)
}

func videoInfoPublishSortUnix(info videoInfo) int64 {
	if parsed := parseTimeSortKey(info.PublishedAt); parsed > 0 {
		return parsed
	}
	digits := info.UploadDate
	if digits != "" {
		digits = strings.Map(func(r rune) rune {
			if r >= '0' && r <= '9' {
				return r
			}
			return -1
		}, digits)
		if len(digits) >= 8 {
			if parsed, err := time.Parse("20060102", digits[:8]); err == nil {
				return parsed.Unix()
			}
		}
	}
	return 0
}

func downloadVideoMetadataOnly(videoURL string, subtitleLanguages string) error {
	return downloadVideoMetadataOnlyToRoot(videoURL, videoStorageRootForSource(videoURL), subtitleLanguages)
}

func downloadVideoMetadataOnlyToRoot(videoURL string, targetRoot string, subtitleLanguages string) error {
	targetRoot = strings.TrimSpace(targetRoot)
	if targetRoot == "" {
		targetRoot = youtubeMediaDir
	}
	if err := os.MkdirAll(targetRoot, 0o755); err != nil {
		return err
	}
	args := []string{
		"--skip-download",
		"--ignore-errors",
		"--no-playlist",
		"--paths", targetRoot,
		"--output", "%(id)s/%(id)s.%(ext)s",
		"--extractor-args", ytDlpYouTubeExtractorArgs(),
		"--format", ytDlpYouTubeFormat(),
		"--write-thumbnail",
		"--write-subs",
		"--write-auto-subs",
		"--sub-langs", firstNonBlank(strings.TrimSpace(subtitleLanguages), ytDlpSubtitleLanguages()),
		"--convert-subs", "vtt",
		videoURL,
	}
	cmd, err := buildYtDlpCommand(args...)
	if err != nil {
		return err
	}
	cmd.Dir = repoRoot
	log.Printf("[YOUTUBE] metadata hydrate started url=%s root=%s", videoURL, targetRoot)
	ctx, cancel := context.WithTimeout(context.Background(), ytDlpTimeout())
	defer cancel()
	output, err := runYtDlpCommand(ctx, cmd, "metadata-only:"+videoURL)
	if err != nil {
		return fmt.Errorf("yt-dlp metadata hydrate failed: %w: %s", err, strings.TrimSpace(string(output)))
	}
	log.Printf("[YOUTUBE] metadata hydrate completed url=%s output=%s", videoURL, summarizeText(string(output), 700))
	return nil
}

func runConfiguredVideoSyncBlocking(trigger string, _ map[string]string, sourceURLScope []string) error {
	config, err := loadVideoURLConfig()
	if err != nil {
		if err != nil {
			log.Printf("[YOUTUBE] load video url config failed: %v", err)
		}
		return nil
	}
	if len(config.URLs) == 0 {
		if indexedURLs := configuredVideoURLsFromSourceIndex(); len(indexedURLs) > 0 {
			config.URLs = indexedURLs
			if config.RecentDays <= 0 {
				config.RecentDays = 3650
			}
			if config.FullSyncCompletedAt == nil {
				config.FullSyncCompletedAt = map[string]string{}
			}
			now := time.Now().Format(time.RFC3339)
			for _, indexedURL := range indexedURLs {
				config.FullSyncCompletedAt[indexedURL] = now
			}
			log.Printf("[YOUTUBE] video url config empty; using indexed sources for background sync urls=%s", summarizeVideoURLsForLog(indexedURLs))
		} else {
			return nil
		}
	}
	if len(sourceURLScope) > 0 {
		config.URLs = filterConfiguredVideoURLsByScope(config.URLs, sourceURLScope)
		if len(config.URLs) == 0 {
			log.Printf("[YOUTUBE] scoped video sync skipped trigger=%s scope=%s: no configured source matched", trigger, summarizeVideoURLsForLog(sourceURLScope))
			return nil
		}
	}
	return runVideoSyncBlocking(config, trigger, true)
}

func filterConfiguredVideoURLsByScope(configuredURLs []string, sourceURLScope []string) []string {
	scopes := sanitizeVideoURLs(sourceURLScope)
	if len(scopes) == 0 {
		return sanitizeVideoURLs(configuredURLs)
	}
	filtered := []string{}
	for _, configuredURL := range sanitizeVideoURLs(configuredURLs) {
		for _, scopeURL := range scopes {
			if sameVideoSourceURL(configuredURL, scopeURL) {
				filtered = append(filtered, configuredURL)
				break
			}
		}
	}
	return filtered
}

func configuredVideoURLsFromSourceIndex() []string {
	index, err := loadVideoSourceIndex()
	if err != nil {
		log.Printf("[YOUTUBE] load source index for fallback sync failed: %v", err)
		return nil
	}
	urls := make([]string, 0, len(index.Sources))
	for sourceURL := range index.Sources {
		if strings.TrimSpace(sourceURL) != "" {
			urls = append(urls, sourceURL)
		}
	}
	sort.Strings(urls)
	return sanitizeVideoURLs(urls)
}

func runVideoSyncBlocking(config videoURLConfig, trigger string, persistConfigState bool) error {
	videoSyncMu.Lock()
	if videoSyncRunning {
		videoSyncMu.Unlock()
		return nil
	}
	videoSyncRunning = true
	videoSyncMu.Unlock()
	defer func() {
		videoSyncMu.Lock()
		videoSyncRunning = false
		videoSyncMu.Unlock()
	}()
	syncConfiguredVideoURLs(config, trigger, persistConfigState)
	return nil
}

func isVideoSyncRunning() bool {
	videoSyncMu.Lock()
	defer videoSyncMu.Unlock()
	return videoSyncRunning
}

func syncConfiguredVideoURLs(config videoURLConfig, trigger string, persistConfigState bool) {
	recentDays := config.RecentDays
	if recentDays <= 0 {
		recentDays = 1
	}
	syncStartedAt := time.Now()
	syncURLs := orderVideoURLsForSync(config.URLs)
	targets := configuredVideoSyncTargetsForConfig(config, syncURLs)
	playlistTargets, directTargets := splitConfiguredVideoSyncTargets(targets)
	updateVideoSyncStatus(func(status *videoSyncStatus) {
		status.State = "running"
		status.Trigger = trigger
		status.SyncMode = "server_db"
		status.StartedAt = syncStartedAt.Format(time.RFC3339)
		status.FinishedAt = ""
		status.CurrentURL = ""
		status.CurrentStep = "starting"
		status.CurrentURLTotalEntries = 0
		status.CurrentURLReportedEntries = 0
		status.CurrentURLEnumeratedEntries = 0
		status.CurrentURLEligibleEntries = 0
		status.CurrentURLCompletedEntries = 0
		status.CurrentVideoID = ""
		status.CurrentVideoTitle = ""
		status.RecentDays = recentDays
		status.TotalURLs = len(syncURLs)
		status.CompletedURLs = 0
		status.SuccessfulURLs = 0
		status.FailedURLs = 0
		status.URLs = append([]string(nil), syncURLs...)
		status.LastError = ""
		status.LastOutputExcerpt = fmt.Sprintf("按服务端数据库判断订阅视频是否需要补齐；列表源 %d 个并发扫描，直接视频 %d 个排队更新", len(playlistTargets), len(directTargets))
		status.LastUpdatedAt = time.Now().Format(time.RFC3339)
	})
	var failed []string
	failedSet := map[string]bool{}
	addFailed := func(videoURL string) {
		if strings.TrimSpace(videoURL) == "" || failedSet[videoURL] {
			return
		}
		failedSet[videoURL] = true
		failed = append(failed, videoURL)
	}

	playlistUpdateTasks, scanFailed := runConfiguredYouTubeScanCycle(playlistTargets, recentDays)
	for _, videoURL := range scanFailed {
		addFailed(videoURL)
	}

	totalUpdateTasks := len(playlistUpdateTasks) + len(directTargets)
	completedSyncURLs := len(syncURLs) - totalUpdateTasks
	if completedSyncURLs < 0 {
		completedSyncURLs = 0
	}
	successfulSyncURLs := completedSyncURLs - len(failed)
	if successfulSyncURLs < 0 {
		successfulSyncURLs = 0
	}
	if totalUpdateTasks > 0 {
		updateVideoSyncStatus(func(status *videoSyncStatus) {
			status.CurrentURL = ""
			status.CurrentStep = "queued_updates"
			status.SyncMode = "server_db"
			status.CurrentURLTotalEntries = totalUpdateTasks
			status.CurrentURLReportedEntries = 0
			status.CurrentURLEnumeratedEntries = 0
			status.CurrentURLEligibleEntries = playlistQueuedVideoCount(playlistUpdateTasks) + len(directTargets)
			status.CurrentURLCompletedEntries = 0
			status.CurrentVideoID = ""
			status.CurrentVideoTitle = ""
			status.LastError = ""
			status.LastOutputExcerpt = fmt.Sprintf("扫描完成，进入更新队列：%d 个列表源任务，%d 个直接视频任务", len(playlistUpdateTasks), len(directTargets))
			status.CompletedURLs = completedSyncURLs
			status.SuccessfulURLs = successfulSyncURLs
			status.FailedURLs = len(failed)
			status.LastUpdatedAt = time.Now().Format(time.RFC3339)
		})
	} else {
		updateVideoSyncStatus(func(status *videoSyncStatus) {
			status.CurrentURL = ""
			status.CurrentStep = "queued_updates"
			status.CurrentURLTotalEntries = 0
			status.CurrentURLReportedEntries = 0
			status.CurrentURLEnumeratedEntries = 0
			status.CurrentURLEligibleEntries = 0
			status.CurrentURLCompletedEntries = 0
			status.CurrentVideoID = ""
			status.CurrentVideoTitle = ""
			status.LastOutputExcerpt = "扫描完成，数据库已存在，本轮没有需要补齐的视频"
			status.CompletedURLs = completedSyncURLs
			status.SuccessfulURLs = successfulSyncURLs
			status.FailedURLs = len(failed)
			status.LastUpdatedAt = time.Now().Format(time.RFC3339)
		})
	}

	completedUpdateTasks := 0
	completedUpdateTasks, completedSyncURLs, successfulSyncURLs = runConfiguredYouTubePlaylistUpdateCycle(
		playlistUpdateTasks,
		totalUpdateTasks,
		completedUpdateTasks,
		completedSyncURLs,
		func(videoURL string) {
			addFailed(videoURL)
		},
		func() int {
			return len(failed)
		},
	)
	completedUpdateTasks, completedSyncURLs, successfulSyncURLs = runConfiguredYouTubeDirectUpdateCycle(
		directTargets,
		recentDays,
		totalUpdateTasks,
		completedUpdateTasks,
		completedSyncURLs,
		func(videoURL string) {
			addFailed(videoURL)
		},
		func() int {
			return len(failed)
		},
	)
	if persistConfigState {
		if err := updateVideoURLConfigLastSyncAt(syncStartedAt); err != nil {
			log.Printf("[YOUTUBE] save video sync timestamp failed: %v", err)
		}
	}
	updateVideoSyncStatus(func(status *videoSyncStatus) {
		if len(failed) > 0 {
			status.State = "completed_with_errors"
			status.LastError = fmt.Sprintf("%d url(s) failed; latest=%s", len(failed), failed[len(failed)-1])
			status.LastOutputExcerpt = fmt.Sprintf("同步完成但有失败：失败 %d 个，扫描列表源 %d 个，更新队列 %d 个任务", len(failed), len(playlistTargets), totalUpdateTasks)
		} else {
			status.State = "completed"
			status.LastError = ""
			status.LastOutputExcerpt = fmt.Sprintf("同步完成：扫描列表源 %d 个，更新队列 %d 个任务", len(playlistTargets), totalUpdateTasks)
		}
		status.CurrentURL = ""
		status.CurrentStep = "idle"
		status.CurrentURLTotalEntries = 0
		status.CurrentURLReportedEntries = 0
		status.CurrentURLEnumeratedEntries = 0
		status.CurrentURLEligibleEntries = 0
		status.CurrentURLCompletedEntries = 0
		status.CurrentVideoID = ""
		status.CurrentVideoTitle = ""
		status.CompletedURLs = len(syncURLs)
		status.SuccessfulURLs = len(syncURLs) - len(failed)
		if status.SuccessfulURLs < 0 {
			status.SuccessfulURLs = 0
		}
		status.FailedURLs = len(failed)
		status.FinishedAt = time.Now().Format(time.RFC3339)
		status.LastUpdatedAt = time.Now().Format(time.RFC3339)
	})
}

func configuredVideoSyncTargetsForConfig(config videoURLConfig, syncURLs []string) []configuredVideoSyncTarget {
	targets := make([]configuredVideoSyncTarget, 0, len(syncURLs))
	for index, rawURL := range syncURLs {
		metadataLimit := metadataLimitForVideoURL(config, rawURL)
		subtitleLanguages := subtitleLanguagesForVideoURL(config, rawURL)
		videoURL := normalizeVideoListURLForEnumeration(rawURL)
		targets = append(targets, configuredVideoSyncTarget{
			index:             index,
			videoURL:          videoURL,
			metadataLimit:     metadataLimit,
			subtitleLanguages: subtitleLanguages,
			isPlaylist:        isProbablyVideoListURL(videoURL),
		})
	}
	return targets
}

func splitConfiguredVideoSyncTargets(targets []configuredVideoSyncTarget) ([]configuredVideoSyncTarget, []configuredVideoSyncTarget) {
	playlistTargets := []configuredVideoSyncTarget{}
	directTargets := []configuredVideoSyncTarget{}
	for _, target := range targets {
		if target.isPlaylist {
			playlistTargets = append(playlistTargets, target)
		} else {
			directTargets = append(directTargets, target)
		}
	}
	return playlistTargets, directTargets
}

func runConfiguredYouTubeScanCycle(targets []configuredVideoSyncTarget, recentDays int) ([]playlistUpdateTask, []string) {
	started := time.Now()
	updateTasks, failed := scanConfiguredPlaylistTargets(targets, recentDays)
	log.Printf("[YOUTUBE][SCAN] subscription scan cycle completed sources=%d queuedPlaylists=%d failed=%d duration=%s", len(targets), len(updateTasks), len(failed), time.Since(started).Round(time.Millisecond))
	return updateTasks, failed
}

func runConfiguredYouTubePlaylistUpdateCycle(
	tasks []playlistUpdateTask,
	totalUpdateTasks int,
	completedUpdateTasks int,
	completedSyncURLs int,
	addFailed func(string),
	failedCount func() int,
) (int, int, int) {
	successfulSyncURLs := successfulConfiguredSyncURLCount(completedSyncURLs, failedCount())
	if len(tasks) == 0 {
		return completedUpdateTasks, completedSyncURLs, successfulSyncURLs
	}
	started := time.Now()
	log.Printf("[YOUTUBE][UPDATE] playlist update cycle started tasks=%d", len(tasks))
	for _, task := range tasks {
		completedUpdateTasks++
		updateVideoSyncStatus(func(status *videoSyncStatus) {
			status.CurrentURL = task.target.videoURL
			status.CurrentStep = "updating_video_queue"
			status.SyncMode = "server_db"
			status.CurrentURLTotalEntries = task.scan.enumeratedEntries
			status.CurrentURLReportedEntries = task.scan.reportedEntries
			status.CurrentURLEnumeratedEntries = task.scan.enumeratedEntries
			status.CurrentURLEligibleEntries = len(task.scan.filtered.entries)
			status.CurrentURLCompletedEntries = 0
			status.CurrentVideoID = ""
			status.CurrentVideoTitle = ""
			status.LastError = ""
			status.LastOutputExcerpt = fmt.Sprintf("YouTube 更新周期 %d/%d：%s，待补齐 %d 个视频", completedUpdateTasks, totalUpdateTasks, summarizeVideoURLForLog(task.target.videoURL), len(task.scan.filtered.entries))
			status.LastUpdatedAt = time.Now().Format(time.RFC3339)
		})
		if err := hydratePlaylistVideoMetadata(task.target.videoURL, task.scan.filtered.entries, task.target.subtitleLanguages, task.scan.filtered.dbReadySkipped); err != nil {
			log.Printf("[YOUTUBE][UPDATE] configured queue update failed url=%s err=%v", task.target.videoURL, err)
			addFailed(task.target.videoURL)
			completedSyncURLs++
			successfulSyncURLs = successfulConfiguredSyncURLCount(completedSyncURLs, failedCount())
			updateVideoSyncStatus(func(status *videoSyncStatus) {
				status.CompletedURLs = completedSyncURLs
				status.SuccessfulURLs = successfulSyncURLs
				status.FailedURLs = failedCount()
				status.LastError = err.Error()
				status.LastOutputExcerpt = summarizeText(err.Error(), 1000)
				status.LastUpdatedAt = time.Now().Format(time.RFC3339)
			})
			continue
		}
		completedSyncURLs++
		successfulSyncURLs = successfulConfiguredSyncURLCount(completedSyncURLs, failedCount())
		updateVideoSyncStatus(func(status *videoSyncStatus) {
			status.CurrentURLCompletedEntries = len(task.scan.filtered.entries)
			status.CompletedURLs = completedSyncURLs
			status.SuccessfulURLs = successfulSyncURLs
			status.FailedURLs = failedCount()
			status.LastOutputExcerpt = fmt.Sprintf("YouTube 更新周期 %d/%d 完成：%s", completedUpdateTasks, totalUpdateTasks, summarizeVideoURLForLog(task.target.videoURL))
			status.LastUpdatedAt = time.Now().Format(time.RFC3339)
		})
	}
	log.Printf("[YOUTUBE][UPDATE] playlist update cycle completed tasks=%d duration=%s", len(tasks), time.Since(started).Round(time.Millisecond))
	return completedUpdateTasks, completedSyncURLs, successfulSyncURLs
}

func runConfiguredYouTubeDirectUpdateCycle(
	targets []configuredVideoSyncTarget,
	recentDays int,
	totalUpdateTasks int,
	completedUpdateTasks int,
	completedSyncURLs int,
	addFailed func(string),
	failedCount func() int,
) (int, int, int) {
	successfulSyncURLs := successfulConfiguredSyncURLCount(completedSyncURLs, failedCount())
	if len(targets) == 0 {
		return completedUpdateTasks, completedSyncURLs, successfulSyncURLs
	}
	started := time.Now()
	log.Printf("[YOUTUBE][UPDATE] direct video update cycle started tasks=%d", len(targets))
	for _, target := range targets {
		completedUpdateTasks++
		updateVideoSyncStatus(func(status *videoSyncStatus) {
			status.CurrentURL = target.videoURL
			status.CurrentStep = "updating_direct_video"
			status.SyncMode = "server_db"
			status.CurrentURLTotalEntries = 1
			status.CurrentURLReportedEntries = 1
			status.CurrentURLEnumeratedEntries = 1
			status.CurrentURLEligibleEntries = 1
			status.CurrentURLCompletedEntries = 0
			status.CurrentVideoID = ""
			status.CurrentVideoTitle = ""
			status.LastError = ""
			status.LastOutputExcerpt = fmt.Sprintf("YouTube 更新周期 %d/%d：直接视频 %s", completedUpdateTasks, totalUpdateTasks, summarizeVideoURLForLog(target.videoURL))
			status.LastUpdatedAt = time.Now().Format(time.RFC3339)
		})
		if err := downloadVideoURLMetadata(target.videoURL, recentDays, target.metadataLimit, target.subtitleLanguages); err != nil {
			log.Printf("[YOUTUBE][UPDATE] configured direct video update failed url=%s err=%v", target.videoURL, err)
			addFailed(target.videoURL)
			completedSyncURLs++
			successfulSyncURLs = successfulConfiguredSyncURLCount(completedSyncURLs, failedCount())
			updateVideoSyncStatus(func(status *videoSyncStatus) {
				status.CompletedURLs = completedSyncURLs
				status.SuccessfulURLs = successfulSyncURLs
				status.FailedURLs = failedCount()
				status.LastError = err.Error()
				status.LastOutputExcerpt = summarizeText(err.Error(), 1000)
				status.LastUpdatedAt = time.Now().Format(time.RFC3339)
			})
			continue
		}
		completedSyncURLs++
		successfulSyncURLs = successfulConfiguredSyncURLCount(completedSyncURLs, failedCount())
		updateVideoSyncStatus(func(status *videoSyncStatus) {
			status.CurrentURLCompletedEntries = 1
			status.CompletedURLs = completedSyncURLs
			status.SuccessfulURLs = successfulSyncURLs
			status.FailedURLs = failedCount()
			status.LastOutputExcerpt = fmt.Sprintf("YouTube 更新周期 %d/%d 完成：%s", completedUpdateTasks, totalUpdateTasks, summarizeVideoURLForLog(target.videoURL))
			status.LastUpdatedAt = time.Now().Format(time.RFC3339)
		})
	}
	log.Printf("[YOUTUBE][UPDATE] direct video update cycle completed tasks=%d duration=%s", len(targets), time.Since(started).Round(time.Millisecond))
	return completedUpdateTasks, completedSyncURLs, successfulSyncURLs
}

func successfulConfiguredSyncURLCount(completedSyncURLs int, failedCount int) int {
	successful := completedSyncURLs - failedCount
	if successful < 0 {
		return 0
	}
	return successful
}

func scanConfiguredPlaylistTargets(targets []configuredVideoSyncTarget, recentDays int) ([]playlistUpdateTask, []string) {
	if len(targets) == 0 {
		return nil, nil
	}
	workerCount := ytDlpPlaylistScanConcurrency()
	if workerCount > len(targets) {
		workerCount = len(targets)
	}
	updateVideoSyncStatus(func(status *videoSyncStatus) {
		status.CurrentURL = ""
		status.CurrentStep = "scanning_sources"
		status.SyncMode = "server_db"
		status.CurrentURLTotalEntries = len(targets)
		status.CurrentURLReportedEntries = 0
		status.CurrentURLEnumeratedEntries = 0
		status.CurrentURLEligibleEntries = 0
		status.CurrentURLCompletedEntries = 0
		status.CurrentVideoID = ""
		status.CurrentVideoTitle = ""
		status.LastError = ""
		status.LastOutputExcerpt = fmt.Sprintf("正在并发扫描 %d 个订阅源，并发 %d；只按服务端数据库判断是否需要补齐", len(targets), workerCount)
		status.LastUpdatedAt = time.Now().Format(time.RFC3339)
	})

	jobs := make(chan configuredVideoSyncTarget)
	results := make(chan playlistScanJobResult, len(targets))
	var wg sync.WaitGroup
	for workerIndex := 0; workerIndex < workerCount; workerIndex++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for target := range jobs {
				log.Printf("[YOUTUBE] server-db playlist scan started url=%s metadataLimit=%d", summarizeVideoURLForLog(target.videoURL), target.metadataLimit)
				scan, err := scanPlaylistVideoURLForDatabaseRefresh(target.videoURL, recentDays, target.metadataLimit)
				results <- playlistScanJobResult{
					target: target,
					scan:   scan,
					err:    err,
				}
			}
		}()
	}
	go func() {
		for _, target := range targets {
			jobs <- target
		}
		close(jobs)
		wg.Wait()
		close(results)
	}()

	updateTasks := []playlistUpdateTask{}
	failed := []string{}
	scanned := 0
	scanSuccesses := 0
	queuedVideos := 0
	for result := range results {
		scanned++
		if result.err != nil {
			log.Printf("[YOUTUBE] configured playlist scan failed url=%s err=%v", result.target.videoURL, result.err)
			failed = append(failed, result.target.videoURL)
			updateVideoSyncStatus(func(status *videoSyncStatus) {
				status.CurrentURL = result.target.videoURL
				status.CurrentStep = "scanning_sources"
				status.CompletedURLs = scanned
				status.SuccessfulURLs = scanSuccesses
				status.FailedURLs = len(failed)
				status.LastError = result.err.Error()
				status.LastOutputExcerpt = fmt.Sprintf("并发扫描订阅源 %d/%d，失败 %d 个；最新错误：%s", scanned, len(targets), len(failed), summarizeText(result.err.Error(), 300))
				status.LastUpdatedAt = time.Now().Format(time.RFC3339)
			})
			continue
		}
		scanSuccesses++
		if err := recordPlaylistScanSource(result.scan); err != nil {
			log.Printf("[YOUTUBE] record playlist source ids failed url=%s ids=%v err=%v", result.target.videoURL, result.scan.entryIDs, err)
		}
		if len(result.scan.filtered.entries) > 0 {
			updateTasks = append(updateTasks, playlistUpdateTask{
				target: result.target,
				scan:   result.scan,
			})
			queuedVideos += len(result.scan.filtered.entries)
		}
		updateVideoSyncStatus(func(status *videoSyncStatus) {
			status.CurrentURL = result.target.videoURL
			status.CurrentStep = "scanning_sources"
			status.CurrentURLTotalEntries = result.scan.enumeratedEntries
			status.CurrentURLReportedEntries = result.scan.reportedEntries
			status.CurrentURLEnumeratedEntries = result.scan.enumeratedEntries
			status.CurrentURLEligibleEntries = len(result.scan.filtered.entries)
			status.CurrentURLCompletedEntries = scanned
			status.CompletedURLs = scanned
			status.SuccessfulURLs = scanSuccesses
			status.FailedURLs = len(failed)
			status.LastError = ""
			status.LastOutputExcerpt = fmt.Sprintf("并发扫描订阅源 %d/%d，已入队 %d 个视频；最新源扫描 %d 个，数据库已存在 %d 个，待补齐 %d 个", scanned, len(targets), queuedVideos, result.scan.scanWindow, result.scan.filtered.dbReadySkipped, len(result.scan.filtered.entries))
			status.LastUpdatedAt = time.Now().Format(time.RFC3339)
		})
	}
	sort.SliceStable(updateTasks, func(i, j int) bool {
		return updateTasks[i].target.index < updateTasks[j].target.index
	})
	return updateTasks, failed
}

func playlistQueuedVideoCount(tasks []playlistUpdateTask) int {
	total := 0
	for _, task := range tasks {
		total += len(task.scan.filtered.entries)
	}
	return total
}

func videoSyncSince(config videoURLConfig) (time.Time, bool) {
	value := strings.TrimSpace(config.LastSyncAt)
	if value == "" {
		return time.Time{}, false
	}
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		log.Printf("[YOUTUBE] invalid lastSyncAt=%q; treating sync as baseline only", value)
		return time.Time{}, false
	}
	return parsed, true
}

func sanitizeVideoURLs(urls []string) []string {
	seen := map[string]bool{}
	result := []string{}
	for _, raw := range urls {
		for _, value := range splitVideoURLCandidates(raw) {
			if value == "" || seen[value] {
				continue
			}
			seen[value] = true
			result = append(result, value)
		}
	}
	return result
}

func splitVideoURLCandidates(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == '\n' || r == '\r' || r == '\t' || r == ',' || r == ';'
	})
	result := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		indices := embeddedURLStartIndexes(part)
		if len(indices) <= 1 {
			result = append(result, part)
			continue
		}
		for i, start := range indices {
			end := len(part)
			if i+1 < len(indices) {
				end = indices[i+1]
			}
			candidate := strings.TrimSpace(part[start:end])
			if candidate != "" {
				result = append(result, candidate)
			}
		}
	}
	return result
}

func embeddedURLStartIndexes(value string) []int {
	indexes := []int{}
	for _, marker := range []string{"https://", "http://"} {
		offset := 0
		for {
			index := strings.Index(value[offset:], marker)
			if index < 0 {
				break
			}
			indexes = append(indexes, offset+index)
			offset += index + len(marker)
		}
	}
	sort.Ints(indexes)
	deduped := indexes[:0]
	last := -1
	for _, index := range indexes {
		if index == last {
			continue
		}
		last = index
		deduped = append(deduped, index)
	}
	return deduped
}

func normalizeVideoMetadataLimits(existing map[string]int, urls []string) map[string]int {
	result := map[string]int{}
	if len(existing) == 0 {
		return result
	}
	for _, configured := range sanitizeVideoURLs(urls) {
		for stored, limit := range existing {
			if limit <= 0 {
				continue
			}
			if sameVideoSourceURL(stored, configured) {
				result[configured] = limit
				break
			}
		}
	}
	return result
}

func metadataLimitForVideoURL(config videoURLConfig, videoURL string) int {
	for stored, limit := range config.MetadataLimits {
		if limit > 0 && sameVideoSourceURL(stored, videoURL) {
			return limit
		}
	}
	return 0
}

func normalizeVideoSubtitleLanguages(existing map[string]string, urls []string) map[string]string {
	result := map[string]string{}
	for _, configured := range sanitizeVideoURLs(urls) {
		value := ""
		for stored, languages := range existing {
			if sameVideoSourceURL(stored, configured) {
				value = sanitizeSubtitleLanguagePreference(languages)
				break
			}
		}
		if value == "" {
			value = defaultSubtitleLanguageForVideoURL(configured)
		}
		if value != "" {
			result[configured] = value
		}
	}
	return result
}

func subtitleLanguagesForVideoURL(config videoURLConfig, videoURL string) string {
	for stored, languages := range config.SubtitleLanguages {
		if sameVideoSourceURL(stored, videoURL) {
			if value := sanitizeSubtitleLanguagePreference(languages); value != "" {
				return value
			}
		}
	}
	return defaultSubtitleLanguageForVideoURL(videoURL)
}

func defaultSubtitleLanguageForVideoURL(videoURL string) string {
	normalized := normalizeVideoSourceURL(videoURL)
	switch {
	case strings.Contains(normalized, "youtube.com/@ferumi"):
		return "ja-orig"
	case strings.Contains(normalized, "youtube.com/@lingdujieshuo"),
		strings.Contains(normalized, "youtube.com/@programmer-wang"),
		strings.Contains(normalized, "youtube.com/@wuyuesanren"):
		return "zh-Hans"
	default:
		if value := sanitizeSubtitleLanguagePreference(ytDlpSubtitleLanguages()); value != "" {
			return value
		}
		return "en"
	}
}

func sanitizeSubtitleLanguagePreference(value string) string {
	parts := strings.FieldsFunc(strings.TrimSpace(value), func(r rune) bool {
		return r == ',' || r == ';' || r == ' ' || r == '\n' || r == '\t'
	})
	if len(parts) == 0 {
		return ""
	}
	return strings.TrimSpace(parts[0])
}

func sameVideoMetadataLimits(left map[string]int, right map[string]int, urls []string) bool {
	left = normalizeVideoMetadataLimits(left, urls)
	right = normalizeVideoMetadataLimits(right, urls)
	if len(left) != len(right) {
		return false
	}
	for key, leftValue := range left {
		if right[key] != leftValue {
			return false
		}
	}
	return true
}

func limitPlaylistEntries(entries []playlistVideoEntry, metadataLimit int) []playlistVideoEntry {
	if metadataLimit <= 0 || len(entries) <= metadataLimit {
		return entries
	}
	return append([]playlistVideoEntry(nil), entries[:metadataLimit]...)
}

func formatPlaylistSyncExcerpt(base string, metadataLimit int, beforeLimit int) string {
	if metadataLimit <= 0 || beforeLimit <= metadataLimit {
		return base
	}
	return fmt.Sprintf("%s；已按配置限制为前 %d 个（原待处理 %d 个）", base, metadataLimit, beforeLimit)
}

func summarizeVideoURLsForLog(urls []string) string {
	urls = sanitizeVideoURLs(urls)
	if len(urls) == 0 {
		return "[]"
	}
	parts := make([]string, 0, len(urls))
	for _, raw := range urls {
		parts = append(parts, summarizeVideoURLForLog(raw))
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

func summarizeVideoURLForLog(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return fmt.Sprintf("unparseable hash=%s", shortHash(raw))
	}
	host := parsed.Host
	if host == "" {
		host = "unknown-host"
	}
	path := parsed.EscapedPath()
	if len(path) > 36 {
		path = path[:36]
	}
	return fmt.Sprintf("%s%s query=%t hash=%s", host, path, parsed.RawQuery != "", shortHash(raw))
}

func shortHash(value string) string {
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(value))
	return fmt.Sprintf("%08x", hash.Sum32())
}

func mergeVideoURLs(existing []string, incoming []string) []string {
	return sanitizeVideoURLs(append(existing, incoming...))
}

func sameVideoURLs(left []string, right []string) bool {
	left = sanitizeVideoURLs(left)
	right = sanitizeVideoURLs(right)
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}

func sameFullSyncCompletion(left map[string]string, right map[string]string) bool {
	if len(left) != len(right) {
		return false
	}
	for key, leftValue := range left {
		if right[key] != leftValue {
			return false
		}
	}
	return true
}

func loadVideoURLConfig() (videoURLConfig, error) {
	path := videoURLConfigPath()
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return normalizeVideoURLConfig(videoURLConfig{}), nil
		}
		return videoURLConfig{}, err
	}
	var config videoURLConfig
	if err := json.Unmarshal(data, &config); err != nil {
		return videoURLConfig{}, err
	}
	return normalizeVideoURLConfig(config), nil
}

func normalizeVideoURLConfig(config videoURLConfig) videoURLConfig {
	config.URLs = mergeBuiltInVideoSourceURLs(config.URLs)
	if config.RecentDays <= 0 {
		config.RecentDays = 1
	}
	config.URLs = sanitizeVideoURLs(config.URLs)
	config.MetadataLimits = normalizeVideoMetadataLimits(config.MetadataLimits, config.URLs)
	config.SubtitleLanguages = normalizeVideoSubtitleLanguages(config.SubtitleLanguages, config.URLs)
	config.FullSyncCompletedAt = normalizeFullSyncCompletion(config.FullSyncCompletedAt, config.URLs)
	return config
}

func saveVideoURLConfig(config videoURLConfig) error {
	if err := os.MkdirAll(filepath.Dir(videoURLConfigPath()), 0o755); err != nil {
		return err
	}
	config = normalizeVideoURLConfig(config)
	data, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(videoURLConfigPath(), append(data, '\n'), 0o644)
}

func mergeBuiltInVideoSourceURLs(urls []string) []string {
	return mergeVideoURLs(urls, builtInVideoSourceURLs)
}

func updateVideoURLConfigLastSyncAt(ts time.Time) error {
	config, err := loadVideoURLConfig()
	if err != nil {
		return err
	}
	config.LastSyncAt = ts.Format(time.RFC3339)
	return saveVideoURLConfig(config)
}

func markVideoURLFullSyncCompleted(videoURL string, ts time.Time) error {
	videoURL = strings.TrimSpace(videoURL)
	if videoURL == "" {
		return nil
	}
	config, err := loadVideoURLConfig()
	if err != nil {
		return err
	}
	if config.FullSyncCompletedAt == nil {
		config.FullSyncCompletedAt = map[string]string{}
	}
	for _, configured := range config.URLs {
		if sameVideoSourceURL(configured, videoURL) {
			config.FullSyncCompletedAt[configured] = ts.Format(time.RFC3339)
			return saveVideoURLConfig(config)
		}
	}
	config.FullSyncCompletedAt[videoURL] = ts.Format(time.RFC3339)
	return saveVideoURLConfig(config)
}

func retainFullSyncCompletion(existing map[string]string, urls []string) map[string]string {
	return normalizeFullSyncCompletion(existing, urls)
}

func normalizeFullSyncCompletion(existing map[string]string, urls []string) map[string]string {
	if len(existing) == 0 {
		return map[string]string{}
	}
	result := map[string]string{}
	for _, configured := range sanitizeVideoURLs(urls) {
		for stored, completedAt := range existing {
			if strings.TrimSpace(completedAt) == "" {
				continue
			}
			if sameVideoSourceURL(stored, configured) {
				result[configured] = completedAt
				break
			}
		}
	}
	return result
}

func isVideoURLFullSyncCompleted(config videoURLConfig, videoURL string) bool {
	for stored, completedAt := range config.FullSyncCompletedAt {
		if strings.TrimSpace(completedAt) != "" && sameVideoSourceURL(stored, videoURL) {
			return true
		}
	}
	return false
}

func orderVideoURLsForSync(urls []string) []string {
	urls = sanitizeVideoURLs(urls)
	if len(urls) <= 1 {
		return urls
	}
	index, err := loadVideoSourceIndex()
	if err != nil {
		log.Printf("[YOUTUBE] load source index for sync ordering failed: %v", err)
		return urls
	}
	fresh := []string{}
	existing := []string{}
	for _, videoURL := range urls {
		if hasAnyVideoForSourceURL(videoURL, index) {
			existing = append(existing, videoURL)
		} else {
			fresh = append(fresh, videoURL)
		}
	}
	ordered := append(fresh, existing...)
	if len(fresh) > 0 {
		log.Printf("[YOUTUBE] sync order prioritizes new urls fresh=%s existing=%s", summarizeVideoURLsForLog(fresh), summarizeVideoURLsForLog(existing))
	}
	return ordered
}

func hasAnyVideoForSourceURL(videoURL string, index videoSourceIndex) bool {
	return len(videoIDsForIndexedSource(index, videoURL)) > 0
}

func videoURLConfigPath() string {
	return filepath.Join(runtimeDir, "youtube_url_config.json")
}

func videoSourceIndexPath() string {
	return filepath.Join(runtimeDir, "youtube_source_index.json")
}

func videoSourceDBPath() string {
	return filepath.Join(runtimeDir, "video_library.db")
}

func videoSyncStatusPath() string {
	return filepath.Join(runtimeDir, "youtube_sync_status.json")
}

func removedVideoURLs(previous []string, next []string) []string {
	nextSet := map[string]bool{}
	for _, url := range sanitizeVideoURLs(next) {
		nextSet[url] = true
	}
	removed := []string{}
	for _, url := range sanitizeVideoURLs(previous) {
		if !nextSet[url] {
			removed = append(removed, url)
		}
	}
	return removed
}

func loadVideoSourceIndex() (videoSourceIndex, error) {
	db, err := openVideoSourceDB()
	if err != nil {
		return videoSourceIndex{}, err
	}
	defer db.Close()
	rows, err := db.Query(`SELECT source_url, video_id FROM video_source_members ORDER BY source_url, video_id`)
	if err != nil {
		return videoSourceIndex{}, err
	}
	defer rows.Close()
	index := videoSourceIndex{Sources: map[string][]string{}}
	for rows.Next() {
		var sourceURL, videoID string
		if err := rows.Scan(&sourceURL, &videoID); err != nil {
			return videoSourceIndex{}, err
		}
		if strings.TrimSpace(sourceURL) == "" || strings.TrimSpace(videoID) == "" {
			continue
		}
		index.Sources[sourceURL] = append(index.Sources[sourceURL], videoID)
	}
	for url, ids := range index.Sources {
		index.Sources[url] = uniqueNonBlank(ids)
	}
	if err := rows.Err(); err != nil {
		return videoSourceIndex{}, err
	}
	return index, nil
}

func saveVideoSourceIndex(index videoSourceIndex) error {
	db, err := openVideoSourceDB()
	if err != nil {
		return err
	}
	defer db.Close()
	if index.Sources == nil {
		index.Sources = map[string][]string{}
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM video_source_members`); err != nil {
		_ = tx.Rollback()
		return err
	}
	if _, err := tx.Exec(`DELETE FROM video_sources`); err != nil {
		_ = tx.Rollback()
		return err
	}
	now := time.Now().Format(time.RFC3339)
	for sourceURL, ids := range index.Sources {
		if err := upsertVideoSourceTx(tx, sourceURL, uniqueNonBlank(ids), now); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

func recordVideoSource(sourceURL string, videoIDs []string) error {
	sourceURL = strings.TrimSpace(sourceURL)
	if sourceURL == "" {
		return nil
	}
	videoIDs = uniqueNonBlank(videoIDs)
	if len(videoIDs) == 0 {
		return nil
	}
	db, err := openVideoSourceDB()
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	if err := upsertVideoSourceTx(tx, sourceURL, videoIDs, time.Now().Format(time.RFC3339)); err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for _, videoID := range videoIDs {
		upsertVideoInfoFromKnownID(videoID, sourceURL)
	}
	return nil
}

func deleteVideosForRemovedURLs(removedURLs []string, remainingURLs []string) ([]string, error) {
	removedURLs = sanitizeVideoURLs(removedURLs)
	if len(removedURLs) == 0 {
		return []string{}, nil
	}
	db, err := openVideoSourceDB()
	if err != nil {
		return nil, err
	}
	defer db.Close()
	deleteCandidates := map[string]bool{}
	for _, url := range removedURLs {
		for _, id := range videoIDsForSourceDB(db, url) {
			deleteCandidates[id] = true
		}
	}
	protected := map[string]bool{}
	for _, url := range sanitizeVideoURLs(remainingURLs) {
		for _, id := range videoIDsForSourceDB(db, url) {
			protected[id] = true
		}
	}
	deleted := []string{}
	keptCount := 0
	for id := range deleteCandidates {
		if protected[id] {
			keptCount++
			continue
		}
		if err := deleteVideoDirByID(id); err != nil {
			log.Printf("[YOUTUBE] delete video failed id=%s err=%v", id, err)
			continue
		}
		if err := markVideoDeletedInDB(id); err != nil {
			log.Printf("[YOUTUBE][DB] mark removed-url video deleted failed id=%s err=%v", id, err)
		}
		deleted = append(deleted, id)
		if _, err := db.Exec(`DELETE FROM video_source_members WHERE video_id = ?`, id); err != nil {
			log.Printf("[YOUTUBE] delete video source memberships failed id=%s err=%v", id, err)
		}
	}
	for _, url := range removedURLs {
		if _, err := db.Exec(`DELETE FROM video_source_members WHERE normalized_url = ?`, normalizeVideoSourceURL(url)); err != nil {
			return deleted, err
		}
		if _, err := db.Exec(`DELETE FROM video_sources WHERE normalized_url = ?`, normalizeVideoSourceURL(url)); err != nil {
			return deleted, err
		}
	}
	sort.Strings(deleted)
	log.Printf("[YOUTUBE] removed configured urls=%s candidates=%d kept=%d deleted=%d deletedVideoIDs=%v", summarizeVideoURLsForLog(removedURLs), len(deleteCandidates), keptCount, len(deleted), deleted)
	return deleted, nil
}

func openVideoSourceDB() (*sql.DB, error) {
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		return nil, err
	}
	dbPath := videoSourceDBPath()
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if _, err := db.Exec(`PRAGMA busy_timeout = 15000`); err != nil {
		_ = db.Close()
		return nil, err
	}
	videoSourceDBSchemaMu.Lock()
	if videoSourceDBSchemaReady[dbPath] {
		videoSourceDBSchemaMu.Unlock()
		return db, nil
	}
	if _, err := db.Exec(`PRAGMA journal_mode = WAL`); err != nil {
		videoSourceDBSchemaMu.Unlock()
		_ = db.Close()
		return nil, err
	}
	schema := []string{
		`DROP INDEX IF EXISTS idx_video_sources_normalized`,
		`CREATE TABLE IF NOT EXISTS video_sources (
			source_url TEXT PRIMARY KEY,
			normalized_url TEXT NOT NULL,
			updated_at TEXT NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_video_sources_normalized ON video_sources(normalized_url)`,
		`CREATE TABLE IF NOT EXISTS video_source_members (
			source_url TEXT NOT NULL,
			normalized_url TEXT NOT NULL,
			video_id TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			PRIMARY KEY (source_url, video_id)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_video_source_members_normalized ON video_source_members(normalized_url)`,
		`CREATE INDEX IF NOT EXISTS idx_video_source_members_video ON video_source_members(video_id)`,
		`CREATE TABLE IF NOT EXISTS video_db_metadata (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS videos (
			video_id TEXT PRIMARY KEY,
			title TEXT NOT NULL DEFAULT '',
			uploader TEXT NOT NULL DEFAULT '',
			description TEXT NOT NULL DEFAULT '',
			duration INTEGER NOT NULL DEFAULT 0,
			upload_date TEXT NOT NULL DEFAULT '',
			published_at TEXT NOT NULL DEFAULT '',
			source_language TEXT NOT NULL DEFAULT '',
			updated_at TEXT NOT NULL DEFAULT '',
			downloaded_at TEXT NOT NULL DEFAULT '',
			source_kind TEXT NOT NULL DEFAULT '',
			source_url TEXT NOT NULL DEFAULT '',
			normalized_source_url TEXT NOT NULL DEFAULT '',
			source_title TEXT NOT NULL DEFAULT '',
			source_avatar_url TEXT NOT NULL DEFAULT '',
			source_avatar_candidates_json TEXT NOT NULL DEFAULT '[]',
			source_refs_json TEXT NOT NULL DEFAULT '[]',
			relative_path TEXT NOT NULL DEFAULT '',
			video_url TEXT NOT NULL DEFAULT '',
			video_candidates_json TEXT NOT NULL DEFAULT '[]',
			direct_video_candidates_json TEXT NOT NULL DEFAULT '[]',
			direct_video_expires_at TEXT NOT NULL DEFAULT '',
			original_video_url TEXT NOT NULL DEFAULT '',
			playable_video_url TEXT NOT NULL DEFAULT '',
			playback_status TEXT NOT NULL DEFAULT '',
			asset_kind TEXT NOT NULL DEFAULT '',
			transcode_job_id TEXT NOT NULL DEFAULT '',
			transcode_target_profile TEXT NOT NULL DEFAULT '',
			transcode_progress INTEGER NOT NULL DEFAULT 0,
			transcode_estimated_ready_seconds INTEGER NOT NULL DEFAULT 0,
			transcode_error TEXT NOT NULL DEFAULT '',
			transcode_updated_at TEXT NOT NULL DEFAULT '',
			thumbnail_url TEXT NOT NULL DEFAULT '',
			thumbnail_candidates_json TEXT NOT NULL DEFAULT '[]',
			subtitle_url TEXT NOT NULL DEFAULT '',
			subtitle_candidates_json TEXT NOT NULL DEFAULT '[]',
			subtitles_json TEXT NOT NULL DEFAULT '[]',
			subtitle_source_kind TEXT NOT NULL DEFAULT '',
			info_url TEXT NOT NULL DEFAULT '',
			info_candidates_json TEXT NOT NULL DEFAULT '[]',
			size INTEGER NOT NULL DEFAULT 0,
			has_video INTEGER NOT NULL DEFAULT 0,
			has_thumbnail INTEGER NOT NULL DEFAULT 0,
			has_subtitle INTEGER NOT NULL DEFAULT 0,
			has_info INTEGER NOT NULL DEFAULT 0,
			ready_state TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL DEFAULT '',
			db_updated_at TEXT NOT NULL DEFAULT '',
			deleted_at TEXT NOT NULL DEFAULT ''
		)`,
	}
	for _, statement := range schema {
		if _, err := db.Exec(statement); err != nil {
			videoSourceDBSchemaMu.Unlock()
			_ = db.Close()
			return nil, err
		}
	}
	if err := migrateVideoTableToCurrentSchema(db); err != nil {
		videoSourceDBSchemaMu.Unlock()
		_ = db.Close()
		return nil, err
	}
	indexes := []string{
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_videos_relative_path ON videos(relative_path) WHERE relative_path != ''`,
		`CREATE INDEX IF NOT EXISTS idx_videos_normalized_source_url ON videos(normalized_source_url)`,
		`CREATE INDEX IF NOT EXISTS idx_videos_source_kind ON videos(source_kind)`,
		`CREATE INDEX IF NOT EXISTS idx_videos_published_at ON videos(published_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_videos_updated_at ON videos(updated_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_videos_downloaded_at ON videos(downloaded_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_videos_ready_state ON videos(ready_state)`,
		`CREATE INDEX IF NOT EXISTS idx_videos_deleted_at ON videos(deleted_at)`,
	}
	for _, statement := range indexes {
		if _, err := db.Exec(statement); err != nil {
			videoSourceDBSchemaMu.Unlock()
			_ = db.Close()
			return nil, err
		}
	}
	if err := migrateLegacyVideoSourceIndex(db); err != nil {
		videoSourceDBSchemaMu.Unlock()
		_ = db.Close()
		return nil, err
	}
	videoSourceDBSchemaReady[dbPath] = true
	videoSourceDBSchemaMu.Unlock()
	return db, nil
}

func migrateVideoTableToCurrentSchema(db *sql.DB) error {
	columns, err := sqliteTableColumns(db, "videos")
	if err != nil {
		return err
	}
	if err := ensureVideoPlaybackColumns(db, columns); err != nil {
		return err
	}
	columns, err = sqliteTableColumns(db, "videos")
	if err != nil {
		return err
	}
	if hasExactSQLiteColumns(columns, currentVideoTableColumns) {
		return nil
	}
	_, err = db.Exec(`
		CREATE TABLE videos_current_schema (
			video_id TEXT PRIMARY KEY,
			title TEXT NOT NULL DEFAULT '',
			uploader TEXT NOT NULL DEFAULT '',
			description TEXT NOT NULL DEFAULT '',
			duration INTEGER NOT NULL DEFAULT 0,
			upload_date TEXT NOT NULL DEFAULT '',
			published_at TEXT NOT NULL DEFAULT '',
			source_language TEXT NOT NULL DEFAULT '',
			updated_at TEXT NOT NULL DEFAULT '',
			downloaded_at TEXT NOT NULL DEFAULT '',
			source_kind TEXT NOT NULL DEFAULT '',
			source_url TEXT NOT NULL DEFAULT '',
			normalized_source_url TEXT NOT NULL DEFAULT '',
			source_title TEXT NOT NULL DEFAULT '',
			source_avatar_url TEXT NOT NULL DEFAULT '',
			source_avatar_candidates_json TEXT NOT NULL DEFAULT '[]',
			source_refs_json TEXT NOT NULL DEFAULT '[]',
			relative_path TEXT NOT NULL DEFAULT '',
			video_url TEXT NOT NULL DEFAULT '',
			video_candidates_json TEXT NOT NULL DEFAULT '[]',
			direct_video_candidates_json TEXT NOT NULL DEFAULT '[]',
			direct_video_expires_at TEXT NOT NULL DEFAULT '',
			original_video_url TEXT NOT NULL DEFAULT '',
			playable_video_url TEXT NOT NULL DEFAULT '',
			playback_status TEXT NOT NULL DEFAULT '',
			asset_kind TEXT NOT NULL DEFAULT '',
			transcode_job_id TEXT NOT NULL DEFAULT '',
			transcode_target_profile TEXT NOT NULL DEFAULT '',
			transcode_progress INTEGER NOT NULL DEFAULT 0,
			transcode_estimated_ready_seconds INTEGER NOT NULL DEFAULT 0,
			transcode_error TEXT NOT NULL DEFAULT '',
			transcode_updated_at TEXT NOT NULL DEFAULT '',
			thumbnail_url TEXT NOT NULL DEFAULT '',
			thumbnail_candidates_json TEXT NOT NULL DEFAULT '[]',
			subtitle_url TEXT NOT NULL DEFAULT '',
			subtitle_candidates_json TEXT NOT NULL DEFAULT '[]',
			subtitles_json TEXT NOT NULL DEFAULT '[]',
			subtitle_source_kind TEXT NOT NULL DEFAULT '',
			info_url TEXT NOT NULL DEFAULT '',
			info_candidates_json TEXT NOT NULL DEFAULT '[]',
			size INTEGER NOT NULL DEFAULT 0,
			has_video INTEGER NOT NULL DEFAULT 0,
			has_thumbnail INTEGER NOT NULL DEFAULT 0,
			has_subtitle INTEGER NOT NULL DEFAULT 0,
			has_info INTEGER NOT NULL DEFAULT 0,
			ready_state TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL DEFAULT '',
			db_updated_at TEXT NOT NULL DEFAULT '',
			deleted_at TEXT NOT NULL DEFAULT ''
		);
		INSERT INTO videos_current_schema (
			video_id, title, uploader, description, duration, upload_date, published_at,
			source_language, updated_at, downloaded_at, source_kind, source_url, normalized_source_url,
			source_title, source_avatar_url, source_avatar_candidates_json, source_refs_json,
			relative_path, video_url, video_candidates_json, direct_video_candidates_json,
			direct_video_expires_at, original_video_url, playable_video_url, playback_status,
			asset_kind, transcode_job_id, transcode_target_profile, transcode_progress,
			transcode_estimated_ready_seconds, transcode_error, transcode_updated_at,
			thumbnail_url, thumbnail_candidates_json, subtitle_url,
			subtitle_candidates_json, subtitles_json, subtitle_source_kind, info_url, info_candidates_json, size,
			has_video, has_thumbnail, has_subtitle, has_info, ready_state,
			created_at, db_updated_at, deleted_at
		)
		SELECT
			video_id, title, uploader, description, duration, upload_date, published_at,
			source_language, updated_at, downloaded_at, source_kind, source_url, normalized_source_url,
			source_title, source_avatar_url, source_avatar_candidates_json, source_refs_json,
			relative_path, video_url, video_candidates_json, direct_video_candidates_json,
			direct_video_expires_at, COALESCE(NULLIF(original_video_url, ''), video_url),
			playable_video_url, playback_status, asset_kind, transcode_job_id,
			transcode_target_profile, transcode_progress, transcode_estimated_ready_seconds,
			transcode_error, transcode_updated_at, thumbnail_url, thumbnail_candidates_json, subtitle_url,
			subtitle_candidates_json, subtitles_json, COALESCE(subtitle_source_kind, ''), info_url, info_candidates_json, size,
			has_video, has_thumbnail, has_subtitle, has_info, ready_state,
			created_at, db_updated_at, deleted_at
		FROM videos;
		DROP TABLE videos;
		ALTER TABLE videos_current_schema RENAME TO videos`)
	return err
}

var currentVideoTableColumns = []string{
	"video_id",
	"title",
	"uploader",
	"description",
	"duration",
	"upload_date",
	"published_at",
	"source_language",
	"updated_at",
	"downloaded_at",
	"source_kind",
	"source_url",
	"normalized_source_url",
	"source_title",
	"source_avatar_url",
	"source_avatar_candidates_json",
	"source_refs_json",
	"relative_path",
	"video_url",
	"video_candidates_json",
	"direct_video_candidates_json",
	"direct_video_expires_at",
	"original_video_url",
	"playable_video_url",
	"playback_status",
	"asset_kind",
	"transcode_job_id",
	"transcode_target_profile",
	"transcode_progress",
	"transcode_estimated_ready_seconds",
	"transcode_error",
	"transcode_updated_at",
	"thumbnail_url",
	"thumbnail_candidates_json",
	"subtitle_url",
	"subtitle_candidates_json",
	"subtitles_json",
	"subtitle_source_kind",
	"info_url",
	"info_candidates_json",
	"size",
	"has_video",
	"has_thumbnail",
	"has_subtitle",
	"has_info",
	"ready_state",
	"created_at",
	"db_updated_at",
	"deleted_at",
}

func ensureVideoPlaybackColumns(db *sql.DB, columns map[string]bool) error {
	statements := map[string]string{
		"original_video_url":                "ALTER TABLE videos ADD COLUMN original_video_url TEXT NOT NULL DEFAULT ''",
		"playable_video_url":                "ALTER TABLE videos ADD COLUMN playable_video_url TEXT NOT NULL DEFAULT ''",
		"playback_status":                   "ALTER TABLE videos ADD COLUMN playback_status TEXT NOT NULL DEFAULT ''",
		"asset_kind":                        "ALTER TABLE videos ADD COLUMN asset_kind TEXT NOT NULL DEFAULT ''",
		"transcode_job_id":                  "ALTER TABLE videos ADD COLUMN transcode_job_id TEXT NOT NULL DEFAULT ''",
		"transcode_target_profile":          "ALTER TABLE videos ADD COLUMN transcode_target_profile TEXT NOT NULL DEFAULT ''",
		"transcode_progress":                "ALTER TABLE videos ADD COLUMN transcode_progress INTEGER NOT NULL DEFAULT 0",
		"transcode_estimated_ready_seconds": "ALTER TABLE videos ADD COLUMN transcode_estimated_ready_seconds INTEGER NOT NULL DEFAULT 0",
		"transcode_error":                   "ALTER TABLE videos ADD COLUMN transcode_error TEXT NOT NULL DEFAULT ''",
		"transcode_updated_at":              "ALTER TABLE videos ADD COLUMN transcode_updated_at TEXT NOT NULL DEFAULT ''",
		"subtitle_source_kind":              "ALTER TABLE videos ADD COLUMN subtitle_source_kind TEXT NOT NULL DEFAULT ''",
	}
	for column, statement := range statements {
		if columns[column] {
			continue
		}
		if _, err := db.Exec(statement); err != nil {
			return err
		}
	}
	if !columns["original_video_url"] {
		if _, err := db.Exec(`UPDATE videos SET original_video_url = video_url WHERE original_video_url = ''`); err != nil {
			return err
		}
	}
	return nil
}

func hasExactSQLiteColumns(columns map[string]bool, expected []string) bool {
	if len(columns) != len(expected) {
		return false
	}
	for _, column := range expected {
		if !columns[column] {
			return false
		}
	}
	return true
}

func sqliteTableColumns(db *sql.DB, tableName string) (map[string]bool, error) {
	rows, err := db.Query(`PRAGMA table_info(` + tableName + `)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	columns := map[string]bool{}
	for rows.Next() {
		var cid int
		var name string
		var columnType string
		var notNull int
		var defaultValue sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &pk); err != nil {
			return nil, err
		}
		columns[name] = true
	}
	return columns, rows.Err()
}

func listDownloadedVideosFromDB(r *http.Request) ([]videoInfo, bool, error) {
	db, err := openVideoSourceDB()
	if err != nil {
		return nil, false, err
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var total int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM videos WHERE deleted_at = ''`).Scan(&total); err != nil {
		return nil, false, err
	}
	if total == 0 {
		return nil, false, nil
	}
	const displayReadyWhere = `deleted_at = '' AND ready_state = 'ready' AND has_video = 1 AND has_thumbnail = 1 AND (has_subtitle = 1 OR source_kind = 'archive115')`
	var readyTotal int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM videos WHERE `+displayReadyWhere).Scan(&readyTotal); err != nil {
		return nil, false, err
	}
	if readyTotal == 0 {
		return nil, false, nil
	}
	rows, err := db.QueryContext(ctx, `
		SELECT
			video_id, title, uploader, description, duration, upload_date, published_at,
			source_language, updated_at, downloaded_at, source_kind, source_url, source_title, source_avatar_url,
			source_avatar_candidates_json, video_url, video_candidates_json, direct_video_candidates_json,
			direct_video_expires_at, original_video_url, playable_video_url, playback_status, asset_kind,
			transcode_job_id, transcode_target_profile, transcode_progress, transcode_estimated_ready_seconds,
			transcode_error, transcode_updated_at, thumbnail_url, thumbnail_candidates_json, subtitle_url,
			subtitle_candidates_json, subtitles_json, subtitle_source_kind, info_url, info_candidates_json, size,
			has_video, has_thumbnail, has_subtitle, relative_path
		FROM videos
		WHERE `+displayReadyWhere+`
		ORDER BY
			COALESCE(NULLIF(published_at, ''), NULLIF(updated_at, ''), NULLIF(downloaded_at, '')) DESC,
			video_id ASC`)
	if err != nil {
		return nil, true, err
	}
	defer rows.Close()
	items := []videoInfo{}
	for rows.Next() {
		var item videoInfo
		var sourceAvatarCandidatesJSON string
		var videoCandidatesJSON string
		var directVideoCandidatesJSON string
		var thumbnailCandidatesJSON string
		var subtitleCandidatesJSON string
		var subtitlesJSON string
		var infoCandidatesJSON string
		var playbackStatus string
		var assetKind string
		var transcodeJobID string
		var transcodeTargetProfile string
		var transcodeError string
		var transcodeUpdatedAt string
		var hasVideo int
		var hasThumbnail int
		var hasSubtitle int
		if err := rows.Scan(
			&item.ID,
			&item.Title,
			&item.Uploader,
			&item.Description,
			&item.Duration,
			&item.UploadDate,
			&item.PublishedAt,
			&item.SourceLanguage,
			&item.UpdatedAt,
			&item.DownloadedAt,
			&item.SourceKind,
			&item.SourceURL,
			&item.SourceTitle,
			&item.SourceAvatarURL,
			&sourceAvatarCandidatesJSON,
			&item.VideoURL,
			&videoCandidatesJSON,
			&directVideoCandidatesJSON,
			&item.DirectVideoURLExpiresAt,
			&item.OriginalVideoURL,
			&item.PlayableVideoURL,
			&playbackStatus,
			&assetKind,
			&transcodeJobID,
			&transcodeTargetProfile,
			&item.TranscodeProgress,
			&item.EstimatedReadySeconds,
			&transcodeError,
			&transcodeUpdatedAt,
			&item.ThumbnailURL,
			&thumbnailCandidatesJSON,
			&item.SubtitleURL,
			&subtitleCandidatesJSON,
			&subtitlesJSON,
			&item.SubtitleSourceKind,
			&item.InfoURL,
			&infoCandidatesJSON,
			&item.Size,
			&hasVideo,
			&hasThumbnail,
			&hasSubtitle,
			&item.RelativePath,
		); err != nil {
			return nil, true, err
		}
		item.SourceAvatarURLCandidates = decodeStringListJSON(sourceAvatarCandidatesJSON)
		item.PlaybackStatus = strings.TrimSpace(playbackStatus)
		item.AssetKind = strings.TrimSpace(assetKind)
		item.TranscodeJobID = strings.TrimSpace(transcodeJobID)
		item.TranscodeTargetProfile = strings.TrimSpace(transcodeTargetProfile)
		item.TranscodeError = strings.TrimSpace(transcodeError)
		item.TranscodeUpdatedAt = strings.TrimSpace(transcodeUpdatedAt)
		item.VideoURLCandidates = decodeStringListJSON(videoCandidatesJSON)
		item.DirectVideoURLCandidates = decodeStringListJSON(directVideoCandidatesJSON)
		if expiresAt := earliestDirectVideoURLExpiry(item.DirectVideoURLCandidates); !expiresAt.IsZero() {
			item.DirectVideoURLExpiresAt = expiresAt.Format(time.RFC3339)
			item.DirectVideoURLExpiresAtMs = expiresAt.UnixMilli()
		}
		item.ThumbnailURLCandidates = decodeStringListJSON(thumbnailCandidatesJSON)
		item.SubtitleURLCandidates = decodeStringListJSON(subtitleCandidatesJSON)
		item.Subtitles = decodeSubtitleInfoListJSON(subtitlesJSON)
		item.InfoURLCandidates = decodeStringListJSON(infoCandidatesJSON)
		item.HasVideo = hasVideo != 0
		item.HasThumbnail = hasThumbnail != 0
		item.HasSubtitle = hasSubtitle != 0
		item = withVideoLibraryMetadata(item)
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, true, err
	}
	return normalizeVideoInfosAccessURLs(r, items), true, nil
}

func upsertVideoInfoRecord(info videoInfo, relativePath string, sourceRefs []string, readyState string) error {
	info.ID = strings.TrimSpace(info.ID)
	if info.ID == "" {
		return nil
	}
	if strings.TrimSpace(info.Title) == "" {
		info.Title = info.ID
	}
	relativePath = filepath.ToSlash(strings.Trim(strings.TrimSpace(relativePath), "/"))
	readyState = firstNonBlank(strings.TrimSpace(readyState), "ready")
	recordRelativePath := videoRecordRelativePath(info, relativePath)
	now := time.Now().Format(time.RFC3339)
	sourceKind := videoSourceKindForRelativePath(recordRelativePath)
	hasVideo := strings.TrimSpace(info.VideoURL) != "" || len(info.VideoURLCandidates) > 0 || len(info.DirectVideoURLCandidates) > 0
	hasThumbnail := strings.TrimSpace(info.ThumbnailURL) != "" || len(info.ThumbnailURLCandidates) > 0
	hasSubtitle := strings.TrimSpace(info.SubtitleURL) != "" || len(info.SubtitleURLCandidates) > 0 || len(info.Subtitles) > 0
	hasInfo := strings.TrimSpace(info.InfoURL) != "" || len(info.InfoURLCandidates) > 0
	db, err := openVideoSourceDB()
	if err != nil {
		return err
	}
	defer db.Close()
	_, err = db.Exec(`
		INSERT INTO videos (
			video_id, title, uploader, description, duration, upload_date, published_at,
			source_language, updated_at, downloaded_at, source_kind, source_url, normalized_source_url,
			source_title, source_avatar_url, source_avatar_candidates_json, source_refs_json,
			relative_path, video_url, video_candidates_json, direct_video_candidates_json,
			direct_video_expires_at, thumbnail_url, thumbnail_candidates_json, subtitle_url,
			subtitle_candidates_json, subtitles_json, subtitle_source_kind, info_url, info_candidates_json, size,
			has_video, has_thumbnail, has_subtitle, has_info, ready_state,
			created_at, db_updated_at, deleted_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '')
		ON CONFLICT(video_id) DO UPDATE SET
			title = excluded.title,
			uploader = excluded.uploader,
			description = excluded.description,
			duration = excluded.duration,
			upload_date = excluded.upload_date,
			published_at = excluded.published_at,
			source_language = excluded.source_language,
			updated_at = excluded.updated_at,
			downloaded_at = excluded.downloaded_at,
			source_kind = excluded.source_kind,
			source_url = excluded.source_url,
			normalized_source_url = excluded.normalized_source_url,
			source_title = excluded.source_title,
			source_avatar_url = excluded.source_avatar_url,
			source_avatar_candidates_json = excluded.source_avatar_candidates_json,
			source_refs_json = excluded.source_refs_json,
			relative_path = excluded.relative_path,
			video_url = CASE
				WHEN videos.playback_status = 'playable_ready' AND videos.playable_video_url != '' THEN videos.video_url
				ELSE excluded.video_url
			END,
			video_candidates_json = CASE
				WHEN videos.playback_status = 'playable_ready' AND videos.playable_video_url != '' THEN videos.video_candidates_json
				ELSE excluded.video_candidates_json
			END,
			direct_video_candidates_json = excluded.direct_video_candidates_json,
			direct_video_expires_at = excluded.direct_video_expires_at,
			thumbnail_url = excluded.thumbnail_url,
			thumbnail_candidates_json = excluded.thumbnail_candidates_json,
			subtitle_url = excluded.subtitle_url,
			subtitle_candidates_json = excluded.subtitle_candidates_json,
			subtitles_json = excluded.subtitles_json,
			subtitle_source_kind = excluded.subtitle_source_kind,
			info_url = excluded.info_url,
			info_candidates_json = excluded.info_candidates_json,
			size = excluded.size,
			has_video = excluded.has_video,
			has_thumbnail = excluded.has_thumbnail,
			has_subtitle = excluded.has_subtitle,
			has_info = excluded.has_info,
			ready_state = excluded.ready_state,
			db_updated_at = excluded.db_updated_at,
		deleted_at = ''`,
		info.ID,
		info.Title,
		info.Uploader,
		info.Description,
		info.Duration,
		info.UploadDate,
		info.PublishedAt,
		info.SourceLanguage,
		info.UpdatedAt,
		info.DownloadedAt,
		sourceKind,
		info.SourceURL,
		normalizeVideoSourceURL(info.SourceURL),
		info.SourceTitle,
		info.SourceAvatarURL,
		encodeJSONValue(info.SourceAvatarURLCandidates),
		encodeJSONValue(uniqueNonBlank(append(sourceRefs, info.SourceURL))),
		recordRelativePath,
		info.VideoURL,
		encodeJSONValue(info.VideoURLCandidates),
		encodeJSONValue(info.DirectVideoURLCandidates),
		info.DirectVideoURLExpiresAt,
		info.ThumbnailURL,
		encodeJSONValue(info.ThumbnailURLCandidates),
		info.SubtitleURL,
		encodeJSONValue(info.SubtitleURLCandidates),
		encodeJSONValue(info.Subtitles),
		normalizeSubtitleSourceKind(info.SubtitleSourceKind),
		info.InfoURL,
		encodeJSONValue(info.InfoURLCandidates),
		info.Size,
		boolToDBInt(hasVideo),
		boolToDBInt(hasThumbnail),
		boolToDBInt(hasSubtitle),
		boolToDBInt(hasInfo),
		readyState,
		now,
		now,
	)
	if err == nil {
		scheduleVideoDatabaseAListSync("video upsert")
	}
	return err
}

func videoRecordRelativePath(info videoInfo, fallbackRelativePath string) string {
	for _, value := range uniqueNonBlank(append([]string{info.VideoURL}, info.VideoURLCandidates...)) {
		relative := alistVideoRelativePathFromURL(value)
		if isConcreteVideoRelativePath(relative) {
			return relative
		}
	}
	fallbackRelativePath = cleanAListRelativePath(fallbackRelativePath)
	if isConcreteVideoRelativePath(fallbackRelativePath) {
		return fallbackRelativePath
	}
	return fallbackRelativePath
}

func isConcreteVideoRelativePath(relative string) bool {
	relative = cleanAListRelativePath(relative)
	if relative == "" {
		return false
	}
	ext := strings.ToLower(filepath.Ext(relative))
	return ext != "" && hasAllowedExtension(ext, alistResourceExtensions("video"))
}

func markVideoDeletedInDB(videoID string) error {
	videoID = strings.TrimSpace(videoID)
	if videoID == "" {
		return nil
	}
	db, err := openVideoSourceDB()
	if err != nil {
		return err
	}
	defer db.Close()
	result, err := db.Exec(`UPDATE videos SET deleted_at = ?, db_updated_at = ? WHERE video_id = ?`, time.Now().Format(time.RFC3339), time.Now().Format(time.RFC3339), videoID)
	if err == nil {
		if affected, affectedErr := result.RowsAffected(); affectedErr == nil && affected > 0 {
			scheduleVideoDatabaseAListSync("video deleted")
		}
	}
	return err
}

func videoInfoDBHasRows() bool {
	db, err := openVideoSourceDB()
	if err != nil {
		log.Printf("[YOUTUBE][DB] check existing rows failed: %v", err)
		return false
	}
	defer db.Close()
	var total int
	if err := db.QueryRow(`SELECT COUNT(*) FROM videos WHERE deleted_at = ''`).Scan(&total); err != nil {
		log.Printf("[YOUTUBE][DB] count existing rows failed: %v", err)
		return false
	}
	return total > 0
}

func updateVideoDurationInDB(videoID string, duration int64) (bool, error) {
	videoID = strings.TrimSpace(videoID)
	if videoID == "" || duration <= 0 {
		return false, nil
	}
	db, err := openVideoSourceDB()
	if err != nil {
		return false, err
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	now := time.Now().Format(time.RFC3339)
	result, err := db.ExecContext(ctx, `
		UPDATE videos
		SET duration = ?, db_updated_at = ?
		WHERE video_id = ?
			AND deleted_at = ''
			AND duration <= 0`,
		duration,
		now,
		videoID,
	)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	changed := affected > 0
	if changed {
		scheduleVideoDatabaseAListSync("video duration updated")
	}
	return changed, nil
}

func upsertVideoInfoFromKnownID(videoID string, sourceURL string) {
	videoID = strings.TrimSpace(videoID)
	if videoID == "" {
		return
	}
	candidates := []string{}
	if strings.TrimSpace(sourceURL) != "" {
		candidates = append(candidates, videoStorageDirCandidatesForSource(sourceURL, videoID)...)
	}
	if stored, err := findStoredVideoDirByID(videoID); err == nil {
		candidates = append(candidates, stored.Dir)
	}
	for _, dir := range uniqueNonBlank(candidates) {
		originalDir := dir
		info, ok := videoInfoFromDirForEvent(videoID, dir, sourceURL)
		if !ok {
			continue
		}
		assets, err := publishedAListVideoAssetsFromInfo(info)
		if err != nil {
			log.Printf("[YOUTUBE][PUBLISH] assets resolve failed id=%s dir=%s err=%v", videoID, dir, err)
			return
		}
		ctx := context.Background()
		sourceRefs := readVideoSourceRefs(dir)
		standardDir, standardAssets, err := standardizeLocalYouTubePublishedAssets(ctx, dir, info, assets)
		if err != nil {
			log.Printf("[YOUTUBE][PUBLISH] standardize failed id=%s dir=%s err=%v", videoID, dir, err)
			return
		}
		dir = standardDir
		assets = standardAssets
		if err := uploadLocalPublishedAListVideoAssets(ctx, assets); err != nil {
			log.Printf("[YOUTUBE][ALIST] publish upload failed id=%s dir=%s err=%v", videoID, dir, err)
			return
		}
		registered, err := registerReadyAListVideo(ctx, info, assets, sourceRefs)
		if err != nil {
			log.Printf("[YOUTUBE][DB] upsert known video failed id=%s dir=%s err=%v", videoID, dir, err)
			return
		}
		cleanupPublishedLocalVideoDir(dir, registered.ID)
		if !sameFilesystemPath(originalDir, dir) {
			cleanupPublishedLocalVideoDir(originalDir, registered.ID)
		}
		return
	}
}

func encodeJSONValue(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		return "[]"
	}
	return string(data)
}

func decodeStringListJSON(value string) []string {
	var result []string
	if err := json.Unmarshal([]byte(firstNonBlank(strings.TrimSpace(value), "[]")), &result); err != nil {
		return []string{}
	}
	return uniqueNonBlank(result)
}

func decodeSubtitleInfoListJSON(value string) []subtitleInfo {
	var result []subtitleInfo
	if err := json.Unmarshal([]byte(firstNonBlank(strings.TrimSpace(value), "[]")), &result); err != nil {
		return []subtitleInfo{}
	}
	return result
}

func boolToDBInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func videoSourceKindForRelativePath(relativePath string) string {
	relativePath = filepath.ToSlash(strings.TrimSpace(relativePath))
	if relativePath == "" {
		return ""
	}
	if isYouTubeSubscriptionRelativePath(relativePath) {
		return videoSourceKindYouTubeSubscription
	}
	if isArchive115RelativePath(relativePath) {
		return videoSourceKindArchive115
	}
	switch strings.Split(relativePath, "/")[0] {
	default:
		return "local"
	}
}

func migrateLegacyVideoSourceIndex(db *sql.DB) error {
	data, err := os.ReadFile(videoSourceIndexPath())
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var index videoSourceIndex
	if err := json.Unmarshal(data, &index); err != nil {
		return err
	}
	if len(index.Sources) == 0 {
		return nil
	}
	var existing int
	if err := db.QueryRow(`SELECT COUNT(*) FROM video_source_members`).Scan(&existing); err != nil {
		return err
	}
	if existing > 0 {
		return nil
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	now := time.Now().Format(time.RFC3339)
	for sourceURL, ids := range index.Sources {
		if err := upsertVideoSourceTx(tx, sourceURL, uniqueNonBlank(ids), now); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	log.Printf("[YOUTUBE] migrated legacy source index to sqlite sources=%d", len(index.Sources))
	return nil
}

func upsertVideoSourceTx(tx *sql.Tx, sourceURL string, videoIDs []string, updatedAt string) error {
	sourceURL = strings.TrimSpace(sourceURL)
	if sourceURL == "" {
		return nil
	}
	normalizedURL := normalizeVideoSourceURL(sourceURL)
	if normalizedURL == "" {
		normalizedURL = sourceURL
	}
	if _, err := tx.Exec(
		`INSERT INTO video_sources(source_url, normalized_url, updated_at)
		 VALUES(?, ?, ?)
		 ON CONFLICT(source_url) DO UPDATE SET normalized_url = excluded.normalized_url, updated_at = excluded.updated_at`,
		sourceURL,
		normalizedURL,
		updatedAt,
	); err != nil {
		return err
	}
	for _, videoID := range uniqueNonBlank(videoIDs) {
		if _, err := tx.Exec(
			`INSERT INTO video_source_members(source_url, normalized_url, video_id, updated_at)
			 VALUES(?, ?, ?, ?)
			 ON CONFLICT(source_url, video_id) DO UPDATE SET normalized_url = excluded.normalized_url, updated_at = excluded.updated_at`,
			sourceURL,
			normalizedURL,
			videoID,
			updatedAt,
		); err != nil {
			return err
		}
	}
	return nil
}

func videoIDsForSourceDB(db *sql.DB, sourceURL string) []string {
	normalizedURL := normalizeVideoSourceURL(sourceURL)
	rows, err := db.Query(`SELECT video_id FROM video_source_members WHERE normalized_url = ? ORDER BY video_id`, normalizedURL)
	if err != nil {
		log.Printf("[YOUTUBE] query source members failed source=%s err=%v", summarizeVideoURLForLog(sourceURL), err)
		return []string{}
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			log.Printf("[YOUTUBE] scan source member failed source=%s err=%v", summarizeVideoURLForLog(sourceURL), err)
			continue
		}
		if strings.TrimSpace(id) != "" {
			ids = append(ids, id)
		}
	}
	if err := rows.Err(); err != nil {
		log.Printf("[YOUTUBE] iterate source members failed source=%s err=%v", summarizeVideoURLForLog(sourceURL), err)
	}
	return uniqueNonBlank(ids)
}

func loadVideoSyncStatus() (videoSyncStatus, error) {
	data, err := os.ReadFile(videoSyncStatusPath())
	if err != nil {
		if os.IsNotExist(err) {
			return videoSyncStatus{State: "idle"}, nil
		}
		return videoSyncStatus{}, err
	}
	var status videoSyncStatus
	if err := json.Unmarshal(data, &status); err != nil {
		return videoSyncStatus{}, err
	}
	if strings.TrimSpace(status.State) == "" {
		status.State = "idle"
	}
	return status, nil
}

func saveVideoSyncStatus(status videoSyncStatus) error {
	if err := os.MkdirAll(filepath.Dir(videoSyncStatusPath()), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(status, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(videoSyncStatusPath(), append(data, '\n'), 0o644)
}

func updateVideoSyncStatus(update func(*videoSyncStatus)) {
	videoSyncStatusMu.Lock()
	defer videoSyncStatusMu.Unlock()
	status, err := loadVideoSyncStatus()
	if err != nil {
		log.Printf("[YOUTUBE] load sync status failed: %v", err)
		status = videoSyncStatus{State: "idle"}
	}
	update(&status)
	status.LastUpdatedAt = time.Now().Format(time.RFC3339)
	if err := saveVideoSyncStatus(status); err != nil {
		log.Printf("[YOUTUBE] save sync status failed: %v", err)
	}
}

func ytDlpTimeout() time.Duration {
	value := strings.TrimSpace(os.Getenv("FOCUSLEARNING_YTDLP_TIMEOUT"))
	if value == "" {
		return 20 * time.Minute
	}
	duration, err := time.ParseDuration(value)
	if err != nil || duration <= 0 {
		return 20 * time.Minute
	}
	return duration
}

func ytDlpVideoDownloadTimeout() time.Duration {
	value := strings.TrimSpace(os.Getenv("FOCUSLEARNING_YTDLP_VIDEO_DOWNLOAD_TIMEOUT"))
	if value == "" {
		return 2 * time.Hour
	}
	duration, err := time.ParseDuration(value)
	if err != nil || duration <= 0 {
		return 2 * time.Hour
	}
	return duration
}

func ytDlpPlaylistScanTimeout() time.Duration {
	value := strings.TrimSpace(os.Getenv("FOCUSLEARNING_YTDLP_PLAYLIST_TIMEOUT"))
	if value == "" {
		return 90 * time.Second
	}
	duration, err := time.ParseDuration(value)
	if err != nil || duration <= 0 {
		return 90 * time.Second
	}
	return duration
}

func ytDlpYouTubeExtractorArgs() string {
	if value := strings.TrimSpace(os.Getenv("FOCUSLEARNING_YTDLP_YOUTUBE_EXTRACTOR_ARGS")); value != "" {
		return value
	}
	return "youtube:player_client=android"
}

func ytDlpYouTubeFormat() string {
	if value := strings.TrimSpace(os.Getenv("FOCUSLEARNING_YTDLP_FORMAT")); value != "" {
		return value
	}
	return "bestvideo[height<=1080][ext=mp4]+bestaudio[ext=m4a]/bestvideo[height<=1080]+bestaudio/best[height<=1080][ext=mp4]/best[height<=1080]/18/best"
}

func ytDlpSubtitleLanguages() string {
	if value := strings.TrimSpace(os.Getenv("FOCUSLEARNING_YTDLP_SUB_LANGS")); value != "" {
		return value
	}
	return "all"
}

func ytDlpPlaylistWindow(recentDays int) int {
	if value := strings.TrimSpace(os.Getenv("FOCUSLEARNING_YTDLP_PLAYLIST_WINDOW")); value != "" {
		var parsed int
		if _, err := fmt.Sscanf(value, "%d", &parsed); err == nil && parsed > 0 {
			return parsed
		}
	}
	window := recentDays * 3
	if window < 12 {
		window = 12
	}
	if window > 40 {
		window = 40
	}
	return window
}

func playlistRefreshScanWindow(metadataLimit int) int {
	if metadataLimit > 0 {
		return metadataLimit
	}
	return 1
}

func ytDlpPlaylistScanConcurrency() int {
	if value := strings.TrimSpace(os.Getenv("FOCUSLEARNING_YTDLP_SCAN_CONCURRENCY")); value != "" {
		parsed, err := strconv.Atoi(value)
		if err == nil && parsed > 0 {
			if parsed > 8 {
				return 8
			}
			return parsed
		}
	}
	return 4
}

func ytDlpFullPlaylistPageSize() int {
	if value := strings.TrimSpace(os.Getenv("FOCUSLEARNING_YTDLP_FULL_PLAYLIST_PAGE_SIZE")); value != "" {
		parsed, err := strconv.Atoi(value)
		if err == nil && parsed > 0 {
			if parsed > 200 {
				return 200
			}
			return parsed
		}
	}
	return 100
}

func ytDlpFullPlaylistMaxWindows() int {
	if value := strings.TrimSpace(os.Getenv("FOCUSLEARNING_YTDLP_FULL_PLAYLIST_MAX_WINDOWS")); value != "" {
		parsed, err := strconv.Atoi(value)
		if err == nil && parsed > 0 {
			return parsed
		}
	}
	return 30
}

func ytDlpMetadataHydrateConcurrency() int {
	if value := strings.TrimSpace(os.Getenv("FOCUSLEARNING_YTDLP_METADATA_CONCURRENCY")); value != "" {
		parsed, err := strconv.Atoi(value)
		if err == nil && parsed > 0 {
			if parsed > 8 {
				return 8
			}
			return parsed
		}
	}
	return 1
}

func runYtDlpCommand(ctx context.Context, cmd *exec.Cmd, label string) ([]byte, error) {
	if ctx != nil {
		cmd = exec.CommandContext(ctx, cmd.Path, cmd.Args[1:]...)
		cmd.Dir = repoRoot
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	type streamChunk struct {
		text string
	}
	chunks := make(chan streamChunk, 64)
	var wg sync.WaitGroup
	readStream := func(name string, reader io.Reader) {
		defer wg.Done()
		scanner := bufio.NewScanner(reader)
		scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for scanner.Scan() {
			line := scanner.Text()
			log.Printf("[YOUTUBE][%s][%s] %s", label, name, line)
			chunks <- streamChunk{text: line + "\n"}
		}
		if err := scanner.Err(); err != nil {
			log.Printf("[YOUTUBE][%s][%s] scanner error: %v", label, name, err)
			chunks <- streamChunk{text: "scanner error: " + err.Error() + "\n"}
		}
	}
	wg.Add(2)
	go readStream("stdout", stdout)
	go readStream("stderr", stderr)
	go func() {
		wg.Wait()
		close(chunks)
	}()
	var builder strings.Builder
	for chunk := range chunks {
		builder.WriteString(chunk.text)
		text := builder.String()
		if len(text) > 4000 {
			builder.Reset()
			builder.WriteString(text[len(text)-4000:])
		}
	}
	err = cmd.Wait()
	return []byte(builder.String()), err
}

func runYtDlpJSONCommand(ctx context.Context, cmd *exec.Cmd, label string) ([]byte, error) {
	if ctx != nil {
		cmd = exec.CommandContext(ctx, cmd.Path, cmd.Args[1:]...)
		cmd.Dir = repoRoot
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	var stderrWG sync.WaitGroup
	stderrWG.Add(1)
	go func() {
		defer stderrWG.Done()
		scanner := bufio.NewScanner(stderr)
		scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for scanner.Scan() {
			log.Printf("[YOUTUBE][%s][stderr] %s", label, scanner.Text())
		}
		if err := scanner.Err(); err != nil {
			log.Printf("[YOUTUBE][%s][stderr] scanner error: %v", label, err)
		}
	}()
	data, readErr := io.ReadAll(stdout)
	stderrWG.Wait()
	waitErr := cmd.Wait()
	if readErr != nil {
		return nil, readErr
	}
	return data, waitErr
}

func isProbablyVideoListURL(videoURL string) bool {
	lower := strings.ToLower(videoURL)
	return strings.Contains(lower, "list=") ||
		strings.Contains(lower, "/playlist") ||
		strings.Contains(lower, "/channel/") ||
		strings.Contains(lower, "/c/") ||
		strings.Contains(lower, "/user/") ||
		strings.Contains(lower, "/@")
}

func buildYtDlpCommand(args ...string) (*exec.Cmd, error) {
	if configured := strings.TrimSpace(os.Getenv("FOCUSLEARNING_YTDLP_BIN")); configured != "" {
		return exec.Command(configured, args...), nil
	}
	if bin, err := exec.LookPath("yt-dlp"); err == nil {
		return exec.Command(bin, args...), nil
	}
	if bin, err := exec.LookPath("python3"); err == nil {
		fullArgs := append([]string{"-m", "yt_dlp"}, args...)
		return exec.Command(bin, fullArgs...), nil
	}
	return nil, fmt.Errorf("yt-dlp not found; install yt-dlp or set FOCUSLEARNING_YTDLP_BIN")
}

func findStoredVideoDirByID(videoID string) (storedVideoDir, error) {
	videoID = strings.TrimSpace(videoID)
	if videoID == "" {
		return storedVideoDir{}, os.ErrNotExist
	}
	if info, _, ok := readVideoInfoFromDB("", videoID); ok {
		relative := filepath.ToSlash(strings.Trim(strings.TrimSpace(info.RelativePath), "/"))
		if relative != "" && !strings.Contains(relative, "..") {
			dirRelative := relative
			if isConcreteVideoRelativePath(relative) {
				dirRelative = filepath.ToSlash(filepath.Dir(relative))
			}
			dir := filepath.Join(youtubeMediaDir, filepath.FromSlash(dirRelative))
			return storedVideoDir{
				ID:           firstNonBlank(info.ID, videoID),
				Name:         filepath.Base(dir),
				RelativePath: relative,
				Dir:          dir,
			}, nil
		}
	}
	storedDirs, err := listStoredVideoDirs()
	if err != nil {
		return storedVideoDir{}, err
	}
	for _, stored := range storedDirs {
		if stored.ID == videoID || stored.Name == videoID {
			return stored, nil
		}
	}
	return storedVideoDir{}, os.ErrNotExist
}

func relativeMediaPath(path string) (string, error) {
	for _, root := range uniqueNonBlank([]string{youtubeMediaDir, youtubeHostedMediaDir}) {
		relative, err := filepath.Rel(root, path)
		if err != nil {
			continue
		}
		relative = filepath.ToSlash(relative)
		if relative != "." && !strings.HasPrefix(relative, "../") {
			return relative, nil
		}
	}
	return "", fmt.Errorf("invalid media relative path for %s", path)
}

func videoStorageRootForSource(sourceURL string) string {
	bucket := videoSourceBucketName(sourceURL)
	if bucket == "" {
		return youtubeMediaDir
	}
	return filepath.Join(youtubeMediaDir, filepath.FromSlash(videoYoutubeLibraryRootRelative), bucket)
}

func videoStorageDirForSource(sourceURL string, videoID string) string {
	videoID = strings.TrimSpace(videoID)
	if videoID == "" {
		return ""
	}
	return filepath.Join(videoStorageRootForSource(sourceURL), videoID)
}

func videoStorageDirCandidatesForSource(sourceURL string, videoID string) []string {
	videoID = strings.TrimSpace(videoID)
	if videoID == "" {
		return nil
	}
	candidates := []string{}
	if dir := videoStorageDirForSource(sourceURL, videoID); dir != "" {
		candidates = append(candidates, dir)
	}
	return uniqueNonBlank(candidates)
}

func mergeVideoDirectoryInto(sourceDir string, targetDir string) error {
	sourceDir = strings.TrimSpace(sourceDir)
	targetDir = strings.TrimSpace(targetDir)
	if sourceDir == "" || targetDir == "" || sourceDir == targetDir {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(targetDir), 0o755); err != nil {
		return err
	}
	if _, err := os.Stat(targetDir); os.IsNotExist(err) {
		return os.Rename(sourceDir, targetDir)
	}
	files, err := os.ReadDir(sourceDir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return err
	}
	for _, file := range files {
		sourcePath := filepath.Join(sourceDir, file.Name())
		targetPath := filepath.Join(targetDir, file.Name())
		if _, err := os.Stat(targetPath); err == nil {
			if removeErr := os.RemoveAll(sourcePath); removeErr != nil {
				return removeErr
			}
			continue
		}
		if err := os.Rename(sourcePath, targetPath); err != nil {
			return err
		}
	}
	return os.RemoveAll(sourceDir)
}

func startVideoArchiveWorkerProcess() {
	if strings.TrimSpace(youtubeArchiveDir) == "" {
		log.Printf("[YOUTUBE][archive] archive root not configured; archive worker disabled")
		return
	}
	if sameFilesystemPath(youtubeArchiveDir, youtubeMediaDir) {
		log.Printf("[YOUTUBE][archive] archive root equals media root; archive worker disabled root=%s", youtubeArchiveDir)
		return
	}
	go func() {
		for {
			cmd := exec.Command(os.Args[0], "--archive-worker")
			cmd.Dir = repoRoot
			cmd.Env = append(os.Environ(), "FOCUSLEARNING_ARCHIVE_WORKER=1")
			cmd.Stdout = os.Stdout
			cmd.Stderr = os.Stderr
			log.Printf("[YOUTUBE][archive] starting archive worker mediaRoot=%s archiveRoot=%s", youtubeMediaDir, youtubeArchiveDir)
			if err := cmd.Run(); err != nil {
				log.Printf("[YOUTUBE][archive] archive worker exited err=%v; restarting in 30s", err)
			} else {
				log.Printf("[YOUTUBE][archive] archive worker exited; restarting in 30s")
			}
			time.Sleep(30 * time.Second)
		}
	}()
}

func runVideoArchiveWorkerLoop() {
	if strings.TrimSpace(youtubeArchiveDir) == "" {
		log.Printf("[YOUTUBE][archive] archive worker disabled; archive root not configured")
		return
	}
	if sameFilesystemPath(youtubeArchiveDir, youtubeMediaDir) {
		log.Printf("[YOUTUBE][archive] archive worker disabled; archive root equals media root root=%s", youtubeArchiveDir)
		return
	}
	log.Printf("[YOUTUBE][archive] worker running mediaRoot=%s archiveRoot=%s", youtubeMediaDir, youtubeArchiveDir)
	for {
		started := time.Now()
		archived, pruned, err := archiveLocalVideosOnce()
		if err != nil {
			log.Printf("[YOUTUBE][archive] cycle failed archived=%d pruned=%d err=%v duration=%s", archived, pruned, err, time.Since(started).Round(time.Millisecond))
		} else if archived > 0 || pruned > 0 {
			log.Printf("[YOUTUBE][archive] cycle completed archived=%d pruned=%d duration=%s", archived, pruned, time.Since(started).Round(time.Millisecond))
		}
		time.Sleep(30 * time.Second)
	}
}

func restoreLatestLocalVideosFromArchive() {
	if strings.TrimSpace(youtubeArchiveDir) == "" || sameFilesystemPath(youtubeArchiveDir, youtubeMediaDir) {
		return
	}
	config, err := loadVideoURLConfig()
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("[YOUTUBE][archive] restore skipped; load config failed err=%v", err)
		}
		return
	}
	sourceIndex, err := loadVideoSourceIndex()
	if err != nil {
		log.Printf("[YOUTUBE][archive] restore using empty source index err=%v", err)
		sourceIndex = videoSourceIndex{Sources: map[string][]string{}}
	}
	restored := 0
	for _, sourceURL := range sanitizeVideoURLs(config.URLs) {
		if hasDownloadedVideoForSource(sourceURL) {
			continue
		}
		stored, ok := latestArchivedVideoForSource(sourceURL, sourceIndex, config.URLs)
		if !ok {
			continue
		}
		targetDir := filepath.Join(youtubeMediaDir, filepath.FromSlash(stored.RelativePath))
		if err := copyDirectoryInto(stored.Dir, targetDir); err != nil {
			log.Printf("[YOUTUBE][archive] restore latest failed source=%s id=%s err=%v", summarizeVideoURLForLog(sourceURL), stored.ID, err)
			continue
		}
		restored++
		log.Printf("[YOUTUBE][archive] restored latest local video source=%s id=%s", summarizeVideoURLForLog(sourceURL), stored.ID)
	}
	if restored > 0 {
		log.Printf("[YOUTUBE][archive] restored latest local videos count=%d", restored)
	}
}

func archiveLocalVideosOnce() (int, int, error) {
	videoArchiveMu.Lock()
	defer videoArchiveMu.Unlock()
	if !hasAnyVideoArchiveDir() {
		return 0, 0, nil
	}
	if err := ensureVideoArchiveRoots(); err != nil {
		return 0, 0, err
	}
	config, _ := loadVideoURLConfig()
	sourceIndex, err := loadVideoSourceIndex()
	if err != nil {
		sourceIndex = videoSourceIndex{Sources: map[string][]string{}}
	}
	storedDirs, err := listStoredVideoDirs()
	if err != nil {
		if os.IsNotExist(err) {
			return 0, 0, nil
		}
		return 0, 0, err
	}
	archived := 0
	pruned := 0
	for _, stored := range storedDirs {
		if _, file, err := findHostedVideoFileForDir(stored.Dir, stored.Name, stored.ID); err != nil || file == "" {
			continue
		}
		sourceURL := sourceURLForStoredVideoDir(stored, sourceIndex, config.URLs)
		wasArchived := archivedVideoDirReady(stored)
		targetDir := archivedVideoTargetDir(stored.RelativePath, sourceURL)
		if strings.TrimSpace(targetDir) == "" {
			continue
		}
		if err := copyDirectoryInto(stored.Dir, targetDir); err != nil {
			log.Printf("[YOUTUBE][archive] copy failed id=%s source=%s err=%v", stored.ID, summarizeVideoURLForLog(sourceURL), err)
			continue
		}
		if !wasArchived {
			archived++
		}
	}
	return archived, pruned, nil
}

func pruneLocalVideosForSource(sourceURL string) (int, error) {
	sourceURL = strings.TrimSpace(sourceURL)
	if sourceURL == "" {
		return 0, nil
	}
	if !shouldPruneArchivedSource(sourceURL) {
		return 0, nil
	}
	sourceIndex, err := loadVideoSourceIndex()
	if err != nil {
		sourceIndex = videoSourceIndex{Sources: map[string][]string{}}
	}
	config, _ := loadVideoURLConfig()
	storedDirs, err := listStoredVideoDirs()
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	candidates := []storedVideoDir{}
	for _, stored := range storedDirs {
		if !sameVideoSourceURL(sourceURLForStoredVideoDir(stored, sourceIndex, config.URLs), sourceURL) {
			continue
		}
		if _, file, err := findHostedVideoFileForDir(stored.Dir, stored.Name, stored.ID); err != nil || file == "" {
			continue
		}
		if !archivedVideoDirReady(stored) {
			continue
		}
		candidates = append(candidates, stored)
	}
	if len(candidates) <= 1 {
		return 0, nil
	}
	sort.Slice(candidates, func(i, j int) bool {
		return storedVideoDirSortKey(candidates[i]) > storedVideoDirSortKey(candidates[j])
	})
	deleted := 0
	for _, stored := range candidates[1:] {
		cleanRoot, _ := filepath.Abs(youtubeMediaDir)
		cleanDir, _ := filepath.Abs(stored.Dir)
		if !strings.HasPrefix(cleanDir, cleanRoot+string(os.PathSeparator)) {
			continue
		}
		if err := os.RemoveAll(cleanDir); err != nil {
			return deleted, err
		}
		deleted++
		log.Printf("[YOUTUBE][archive] pruned local archived video source=%s id=%s", summarizeVideoURLForLog(sourceURL), stored.ID)
	}
	return deleted, nil
}

func shouldPruneArchivedSource(sourceURL string) bool {
	normalized := strings.ToLower(normalizeVideoSourceURL(sourceURL))
	return strings.Contains(normalized, "youtube.com/") || strings.HasPrefix(normalized, "youtu.be/")
}

func latestArchivedVideoForSource(sourceURL string, sourceIndex videoSourceIndex, configuredURLs []string) (storedVideoDir, bool) {
	dirs, err := listArchivedVideoDirs()
	if err != nil {
		return storedVideoDir{}, false
	}
	matches := []storedVideoDir{}
	for _, stored := range dirs {
		if !sameVideoSourceURL(sourceURLForStoredVideoDir(stored, sourceIndex, configuredURLs), sourceURL) {
			continue
		}
		if file, err := findFirstVideoFile(stored.Dir); err != nil || file == "" {
			continue
		}
		matches = append(matches, stored)
	}
	if len(matches) == 0 {
		return storedVideoDir{}, false
	}
	sort.Slice(matches, func(i, j int) bool {
		return storedVideoDirSortKey(matches[i]) > storedVideoDirSortKey(matches[j])
	})
	return matches[0], true
}

func listArchivedVideoDirs() ([]storedVideoDir, error) {
	roots := listConfiguredVideoArchiveRoots()
	if len(roots) == 0 {
		return nil, os.ErrNotExist
	}
	result := []storedVideoDir{}
	seen := map[string]bool{}
	for _, root := range roots {
		dirs, err := listStoredVideoDirsInRoot(root)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		for _, stored := range dirs {
			key := stored.RelativePath
			if key == "" || seen[key] {
				continue
			}
			seen[key] = true
			result = append(result, stored)
		}
	}
	if len(result) == 0 {
		return nil, os.ErrNotExist
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].RelativePath < result[j].RelativePath
	})
	return result, nil
}

func listStoredVideoDirs() ([]storedVideoDir, error) {
	return listStoredVideoDirsInRoot(youtubeMediaDir)
}

func listStoredVideoDirsInRoot(root string) ([]storedVideoDir, error) {
	info, err := os.Stat(root)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("youtube media root is not a directory: %s", root)
	}
	result := []storedVideoDir{}
	err = filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !entry.IsDir() || path == root {
			return nil
		}
		if shouldSkipVideoScanDir(root, path) {
			return filepath.SkipDir
		}
		if !directoryHasVideoFiles(path) {
			return nil
		}
		relative, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return relErr
		}
		name := filepath.Base(path)
		info := readVideoInfo(path, name)
		result = append(result, storedVideoDir{
			ID:           firstNonBlank(info.ID, name),
			Name:         name,
			RelativePath: filepath.ToSlash(relative),
			Dir:          path,
		})
		return filepath.SkipDir
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].RelativePath < result[j].RelativePath
	})
	return result, nil
}

func shouldSkipVideoScanDir(root string, path string) bool {
	relative, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	relative = filepath.ToSlash(relative)
	if relative == "." {
		return false
	}
	if strings.HasPrefix(relative, videoIncoming115RootRelative+"/") ||
		strings.HasPrefix(relative, "video/incoming/") ||
		strings.HasPrefix(relative, "video/database/") ||
		relative == "video/incoming" ||
		relative == "video/database" {
		return true
	}
	first := strings.Split(relative, "/")[0]
	return first == videoLegacyPreMediaRootRelative || first == ".processing" || first == "youtube" || first == "database"
}

func sourceURLForStoredVideoDir(stored storedVideoDir, sourceIndex videoSourceIndex, configuredURLs []string) string {
	if sourceURL := sourceURLForRelativeVideoPath(stored.RelativePath, configuredURLs); sourceURL != "" {
		return sourceURL
	}
	if sourceURL := configuredSourceURLForVideo(stored.ID, sourceIndex, configuredURLs); sourceURL != "" {
		return sourceURL
	}
	if sourceURL := configuredSourceURLForDir(stored.Dir, configuredURLs); sourceURL != "" {
		return sourceURL
	}
	return firstNonBlank(readVideoSourceRefs(stored.Dir)...)
}

func sourceURLForRelativeVideoPath(relativePath string, configuredURLs []string) string {
	relativePath = filepath.ToSlash(strings.TrimSpace(relativePath))
	if relativePath == "" {
		return ""
	}
	segments := strings.Split(relativePath, "/")
	firstSegment := segments[0]
	if strings.HasPrefix(relativePath, videoYoutubeLibraryRootRelative+"/") {
		parts := strings.Split(relativePath, "/")
		if len(parts) > 3 {
			firstSegment = parts[3]
		}
	}
	for _, sourceURL := range sanitizeVideoURLs(configuredURLs) {
		if firstSegment == videoSourceBucketName(sourceURL) {
			return sourceURL
		}
	}
	return ""
}

func archivedVideoDirReady(stored storedVideoDir) bool {
	dir := archivedVideoExistingDir(stored.RelativePath)
	if dir == "" {
		return false
	}
	if _, err := os.Stat(dir); err != nil {
		return false
	}
	if file, err := findFirstVideoFile(dir); err != nil || file == "" {
		return false
	}
	return true
}

func hasAnyVideoArchiveDir() bool {
	return len(listConfiguredVideoArchiveRoots()) > 0
}

func ensureVideoArchiveRoots() error {
	for _, root := range uniqueNonEmptyStrings(youtubeArchiveDir, youtubeOtherArchiveDir) {
		if err := os.MkdirAll(root, 0o755); err != nil {
			return err
		}
	}
	return nil
}

func listConfiguredVideoArchiveRoots() []string {
	roots := uniqueNonEmptyStrings(
		youtubeArchiveDir,
		youtubeOtherArchiveDir,
	)
	return roots
}

func archivedVideoTargetDir(relativePath string, sourceURL string) string {
	root := archiveRootForVideoSource(sourceURL)
	if strings.TrimSpace(root) == "" {
		return ""
	}
	return filepath.Join(root, filepath.FromSlash(relativePath))
}

func archivedVideoExistingDir(relativePath string) string {
	for _, root := range listConfiguredVideoArchiveRoots() {
		dir := filepath.Join(root, filepath.FromSlash(relativePath))
		if _, err := os.Stat(dir); err == nil {
			return dir
		}
	}
	return ""
}

func archiveRootForVideoSource(sourceURL string) string {
	if shouldPruneArchivedSource(sourceURL) {
		return strings.TrimSpace(youtubeArchiveDir)
	}
	if strings.TrimSpace(youtubeOtherArchiveDir) != "" {
		return youtubeOtherArchiveDir
	}
	return strings.TrimSpace(youtubeArchiveDir)
}

func uniqueNonEmptyStrings(values ...string) []string {
	result := make([]string, 0, len(values))
	seen := make(map[string]bool, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		result = append(result, value)
	}
	return result
}

func processPreMediaDirectories() error {
	preMediaProcessingMu.Lock()
	defer preMediaProcessingMu.Unlock()
	return processAListPreMediaDirectories(context.Background())
}

func processPreMediaSeries(sourceDir string, seriesName string) error {
	videoFiles, err := collectVideoFiles(sourceDir)
	if err != nil {
		return err
	}
	if len(videoFiles) == 0 {
		return nil
	}
	seriesSlug := standardPreMediaSeriesSlug(seriesName)
	if seriesSlug == "" {
		seriesSlug = "series-" + shortHash(seriesName)
	}
	for index, videoFile := range videoFiles {
		videoID := localEpisodeVideoID(seriesSlug, videoFile, index)
		targetDir := filepath.Join(youtubeOtherArchiveDir, seriesSlug, videoID)
		if existing, err := findFirstVideoFile(targetDir); err == nil && existing != "" {
			removeDuplicatePreMediaVideo(videoFile, existing)
			continue
		}
		_ = os.RemoveAll(targetDir)
		if err := os.MkdirAll(targetDir, 0o755); err != nil {
			return err
		}
		targetVideo := filepath.Join(targetDir, videoID+strings.ToLower(filepath.Ext(videoFile)))
		if err := os.Rename(videoFile, targetVideo); err != nil {
			return fmt.Errorf("move source video into archive failed: %w", err)
		}
		info := localPreMediaVideoInfo(seriesName, videoID, targetVideo)
		if err := writeLocalVideoInfo(targetDir, videoID, info); err != nil {
			return err
		}
		if err := finishProcessingEpisode(seriesSlug, videoID, targetDir); err != nil {
			return err
		}
		log.Printf("[VIDEO_PREMEDIA] processed episode series=%s id=%s source=%s", seriesName, videoID, filepath.Base(videoFile))
	}
	return nil
}

func finishProcessingEpisode(seriesSlug string, videoID string, workDir string) error {
	videoFile, err := findFirstVideoFile(workDir)
	if err != nil || videoFile == "" {
		return firstNonNilError(err, fmt.Errorf("no video file in processing dir"))
	}
	info := readVideoInfo(workDir, videoID)
	if info.ID == "" {
		info = localPreMediaVideoInfo(seriesSlug, videoID, videoFile)
		if err := writeLocalVideoInfo(workDir, videoID, info); err != nil {
			return err
		}
	}
	if updated, changed, err := ensureLocalVideoDurationMetadata(workDir, videoID, videoFile, info, probeVideoDurationSeconds); err != nil {
		log.Printf("[VIDEO_PREMEDIA] duration backfill failed id=%s err=%v", videoID, err)
	} else if changed {
		info = updated
	}
	if err := generateLocalVideoThumbnail(videoFile, filepath.Join(workDir, videoID+".jpg")); err != nil {
		log.Printf("[VIDEO_PREMEDIA] thumbnail generation failed id=%s err=%v", videoID, err)
	}
	mediaInfo, probeErr := probeEmbeddedMediaInfo(videoFile)
	if probeErr != nil {
		log.Printf("[VIDEO_PREMEDIA] embedded subtitle probe failed id=%s err=%v", videoID, probeErr)
	}
	if info.SourceLanguage == "" && mediaInfo.AudioLanguage != "" {
		info.SourceLanguage = mediaInfo.AudioLanguage
		if err := writeLocalVideoInfo(workDir, videoID, info); err != nil {
			return err
		}
	}
	extracted := false
	if track := selectOriginalEmbeddedSubtitle(mediaInfo, info.SourceLanguage); track != nil {
		language := firstNonBlank(track.Language, info.SourceLanguage, mediaInfo.AudioLanguage, "und")
		_, err := extractEmbeddedSubtitle(videoFile, workDir, videoID, *track, language)
		if err != nil {
			log.Printf("[VIDEO_PREMEDIA] embedded subtitle extract failed id=%s stream=%d err=%v", videoID, track.Index, err)
		} else {
			info.SourceLanguage = normalizeSubtitleLanguage(firstNonBlank(language, info.SourceLanguage))
			if err := writeLocalVideoInfo(workDir, videoID, info); err != nil {
				return err
			}
			extracted = true
			log.Printf("[VIDEO_PREMEDIA] embedded subtitle extracted id=%s stream=%d lang=%s codec=%s", videoID, track.Index, info.SourceLanguage, track.Codec)
		}
	}
	if !extracted {
		subtitleLanguage := firstNonBlank(info.SourceLanguage, mediaInfo.AudioLanguage, "en")
		if info.SourceLanguage == "" {
			info.SourceLanguage = normalizeSubtitleLanguage(subtitleLanguage)
			if err := writeLocalVideoInfo(workDir, videoID, info); err != nil {
				return err
			}
		}
		maybeGenerateHostedSubtitleForVideo(firstNonBlank(info.SourceURL, localSeriesSourceURL(seriesSlug)), videoID, workDir, subtitleLanguage)
	}
	upsertVideoInfoFromKnownID(videoID, firstNonBlank(info.SourceURL, localSeriesSourceURL(seriesSlug)))
	return nil
}

func removeDuplicatePreMediaVideo(sourceFile string, archivedFile string) {
	sourceInfo, sourceErr := os.Stat(sourceFile)
	archivedInfo, archivedErr := os.Stat(archivedFile)
	if sourceErr != nil || archivedErr != nil || sourceInfo.Size() != archivedInfo.Size() {
		return
	}
	if err := os.Remove(sourceFile); err != nil {
		log.Printf("[VIDEO_PREMEDIA] remove duplicate source failed source=%s archived=%s err=%v", sourceFile, archivedFile, err)
		return
	}
	log.Printf("[VIDEO_PREMEDIA] removed duplicate source source=%s archived=%s", sourceFile, archivedFile)
}

func firstNonNilError(values ...error) error {
	for _, value := range values {
		if value != nil {
			return value
		}
	}
	return nil
}

func probeEmbeddedMediaInfo(videoFile string) (embeddedMediaInfo, error) {
	ffmpeg, err := resolveFFmpegBinary()
	if err != nil {
		return embeddedMediaInfo{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	args := append([]string{"-hide_banner"}, ffmpegInputArgs(videoFile)...)
	cmd := exec.CommandContext(ctx, ffmpeg, args...)
	output, runErr := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return embeddedMediaInfo{}, fmt.Errorf("ffmpeg media probe timeout: %w output=%s", ctx.Err(), summarizeText(string(output), 500))
	}
	text := string(output)
	if strings.TrimSpace(text) == "" && runErr != nil {
		return embeddedMediaInfo{}, fmt.Errorf("ffmpeg media probe failed: %w output=%s", runErr, summarizeText(text, 500))
	}
	return parseEmbeddedMediaInfo(text), nil
}

func parseEmbeddedMediaInfo(text string) embeddedMediaInfo {
	info := embeddedMediaInfo{}
	lastAudio := -1
	lastSubtitle := -1
	for _, rawLine := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(rawLine)
		if strings.HasPrefix(line, "Stream #") {
			lastAudio = -1
			lastSubtitle = -1
			index, language, body, ok := parseFFmpegStreamLine(line)
			if !ok {
				continue
			}
			language = normalizeSubtitleLanguage(language)
			lowerBody := strings.ToLower(body)
			switch {
			case strings.HasPrefix(body, "Audio:"):
				info.HasAudio = true
				if info.AudioLanguage == "" {
					info.AudioLanguage = language
				}
				info.AudioTracks = append(info.AudioTracks, embeddedAudioTrack{
					Index:    index,
					Language: language,
				})
				lastAudio = len(info.AudioTracks) - 1
			case strings.HasPrefix(body, "Subtitle:"):
				track := embeddedSubtitleTrack{
					Index:           index,
					Language:        language,
					Codec:           embeddedSubtitleCodec(body),
					HearingImpaired: strings.Contains(lowerBody, "hearing impaired") || strings.Contains(lowerBody, "sdh"),
				}
				info.Subtitles = append(info.Subtitles, track)
				lastSubtitle = len(info.Subtitles) - 1
			}
			continue
		}
		if lastAudio >= 0 && strings.HasPrefix(strings.ToLower(line), "title") {
			if _, value, ok := strings.Cut(line, ":"); ok {
				info.AudioTracks[lastAudio].Title = strings.TrimSpace(value)
			}
		}
		if lastSubtitle >= 0 && strings.HasPrefix(strings.ToLower(line), "title") {
			if _, value, ok := strings.Cut(line, ":"); ok {
				title := strings.TrimSpace(value)
				info.Subtitles[lastSubtitle].Title = title
				lowerTitle := strings.ToLower(title)
				if strings.Contains(lowerTitle, "sdh") || strings.Contains(lowerTitle, "hearing impaired") {
					info.Subtitles[lastSubtitle].HearingImpaired = true
				}
			}
		}
	}
	return info
}

func parseFFmpegStreamLine(line string) (int, string, string, bool) {
	hash := strings.Index(line, "#")
	if hash < 0 {
		return 0, "", "", false
	}
	rest := line[hash+1:]
	colon := strings.Index(rest, ":")
	if colon < 0 {
		return 0, "", "", false
	}
	rest = rest[colon+1:]
	indexEnd := 0
	for indexEnd < len(rest) && rest[indexEnd] >= '0' && rest[indexEnd] <= '9' {
		indexEnd++
	}
	if indexEnd == 0 {
		return 0, "", "", false
	}
	index, err := strconv.Atoi(rest[:indexEnd])
	if err != nil {
		return 0, "", "", false
	}
	language := ""
	rest = rest[indexEnd:]
	if strings.HasPrefix(rest, "[") {
		if closeIndex := strings.Index(rest, "]"); closeIndex > 0 {
			rest = rest[closeIndex+1:]
		}
	}
	if strings.HasPrefix(rest, "(") {
		if closeIndex := strings.Index(rest, ")"); closeIndex > 1 {
			language = rest[1:closeIndex]
			rest = rest[closeIndex+1:]
		}
	}
	rest = strings.TrimSpace(strings.TrimPrefix(rest, ":"))
	return index, language, rest, true
}

func embeddedSubtitleCodec(streamBody string) string {
	body := strings.TrimSpace(strings.TrimPrefix(streamBody, "Subtitle:"))
	for _, separator := range []string{",", "("} {
		if index := strings.Index(body, separator); index >= 0 {
			body = body[:index]
		}
	}
	return strings.ToLower(strings.TrimSpace(body))
}

// audioLanguagePreference defines the preferred audio language order when a video
// has multiple audio tracks. The first match wins; if none match the first track
// is used as fallback.
var audioLanguagePreference = []string{"ja", "en", "zh"}

// resolvePreferredAudioLanguage picks the best audio language from the available
// tracks according to audioLanguagePreference (ja > en > zh). If no track matches
// the preference list, it falls back to the first audio track's language, or the
// legacy AudioLanguage field.
func resolvePreferredAudioLanguage(info embeddedMediaInfo) string {
	for _, preferred := range audioLanguagePreference {
		for _, track := range info.AudioTracks {
			if normalizeSubtitleLanguage(track.Language) == preferred {
				return preferred
			}
		}
	}
	if len(info.AudioTracks) > 0 {
		lang := normalizeSubtitleLanguage(info.AudioTracks[0].Language)
		if lang != "" && lang != "und" {
			return lang
		}
	}
	return normalizeSubtitleLanguage(info.AudioLanguage)
}

func selectOriginalEmbeddedAudio(info embeddedMediaInfo, sourceLanguage string) *embeddedAudioTrack {
	if len(info.AudioTracks) == 0 {
		return nil
	}
	preferredLanguage := normalizeSubtitleLanguage(firstNonBlank(sourceLanguage, resolvePreferredAudioLanguage(info)))
	candidates := append([]embeddedAudioTrack(nil), info.AudioTracks...)
	sort.SliceStable(candidates, func(i, j int) bool {
		left := embeddedAudioRank(candidates[i], preferredLanguage)
		right := embeddedAudioRank(candidates[j], preferredLanguage)
		if left == right {
			return candidates[i].Index < candidates[j].Index
		}
		return left < right
	})
	return &candidates[0]
}

func embeddedAudioRank(track embeddedAudioTrack, preferredLanguage string) int {
	rank := 0
	if preferredLanguage != "" {
		language := normalizeSubtitleLanguage(track.Language)
		if language == "" || language == "und" {
			rank += 20
		} else if language != preferredLanguage {
			rank += 100
		}
	}
	title := strings.ToLower(track.Title)
	if strings.Contains(title, "commentary") || strings.Contains(title, "director") || strings.Contains(title, "描述") || strings.Contains(title, "解说") {
		rank += 30
	}
	return rank
}

func selectOriginalEmbeddedSubtitle(info embeddedMediaInfo, sourceLanguage string) *embeddedSubtitleTrack {
	if len(info.Subtitles) == 0 {
		return nil
	}
	preferredLanguage := normalizeSubtitleLanguage(firstNonBlank(sourceLanguage, resolvePreferredAudioLanguage(info)))
	candidates := make([]embeddedSubtitleTrack, 0, len(info.Subtitles))
	for _, track := range info.Subtitles {
		if isExtractableTextSubtitleCodec(track.Codec) {
			candidates = append(candidates, track)
		}
	}
	if len(candidates) == 0 {
		return nil
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		left := embeddedSubtitleRank(candidates[i], preferredLanguage)
		right := embeddedSubtitleRank(candidates[j], preferredLanguage)
		if left == right {
			return candidates[i].Index < candidates[j].Index
		}
		return left < right
	})
	return &candidates[0]
}

func embeddedSubtitleRank(track embeddedSubtitleTrack, preferredLanguage string) int {
	rank := 0
	if preferredLanguage != "" && normalizeSubtitleLanguage(track.Language) != preferredLanguage {
		rank += 100
	}
	if track.HearingImpaired {
		rank += 20
	}
	switch strings.ToLower(track.Codec) {
	case "subrip", "srt":
		rank += 0
	case "webvtt":
		rank += 1
	case "ass", "ssa":
		rank += 2
	case "mov_text", "text":
		rank += 3
	default:
		rank += 10
	}
	return rank
}

func isExtractableTextSubtitleCodec(codec string) bool {
	switch strings.ToLower(strings.TrimSpace(codec)) {
	case "subrip", "srt", "ass", "ssa", "webvtt", "mov_text", "text":
		return true
	default:
		return false
	}
}

func extractEmbeddedSubtitle(videoFile string, dir string, videoID string, track embeddedSubtitleTrack, language string) (string, error) {
	ffmpeg, err := resolveFFmpegBinary()
	if err != nil {
		return "", err
	}
	language = normalizeSubtitleLanguage(firstNonBlank(language, track.Language, "und"))
	target := filepath.Join(dir, fmt.Sprintf("%s.%s.srt", videoID, subtitleFileLanguageStem(language)))
	removeSubtitleFilesExcept(dir, target)
	ctx, cancel := context.WithTimeout(context.Background(), embeddedSubtitleExtractTimeout())
	defer cancel()
	args := []string{"-nostdin", "-hide_banner", "-loglevel", "error", "-y"}
	args = append(args, ffmpegInputArgs(videoFile)...)
	args = append(args, "-map", fmt.Sprintf("0:%d", track.Index), "-c:s", "srt", target)
	cmd := exec.CommandContext(ctx, ffmpeg, args...)
	output, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return "", fmt.Errorf("%w: %s", ctx.Err(), summarizeText(string(output), 500))
	}
	if err != nil {
		return "", fmt.Errorf("%w: %s", err, summarizeText(string(output), 500))
	}
	info, err := os.Stat(target)
	if err != nil {
		return "", err
	}
	if info.Size() == 0 {
		_ = os.Remove(target)
		return "", fmt.Errorf("extracted subtitle is empty")
	}
	return target, nil
}

func embeddedSubtitleExtractTimeout() time.Duration {
	return envDurationSeconds("FOCUSLOCK_EMBEDDED_SUBTITLE_TIMEOUT_SECONDS", 15*time.Minute)
}

func removeSubtitleFilesExcept(dir string, keep string) {
	keepAbs, _ := filepath.Abs(keep)
	for _, pattern := range []string{"*.srt", "*.vtt", "*.ttml", "*.srv1", "*.srv2", "*.srv3", "*.json3"} {
		matches, _ := filepath.Glob(filepath.Join(dir, pattern))
		for _, match := range matches {
			matchAbs, _ := filepath.Abs(match)
			if keepAbs != "" && matchAbs == keepAbs {
				continue
			}
			_ = os.Remove(match)
		}
	}
}

func collectVideoFiles(root string) ([]string, error) {
	files := []string{}
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		if isVideoFileName(entry.Name()) {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	return files, nil
}

func isVideoFileName(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".mp4", ".mkv", ".webm", ".mov", ".m4v", ".avi":
		return true
	default:
		return false
	}
}

func localEpisodeVideoID(seriesSlug string, videoFile string, index int) string {
	return standardPreMediaEpisodeID(seriesSlug, preMediaEpisodeNumber(filepath.Base(videoFile), index+1))
}

func localPreMediaVideoInfo(seriesName string, videoID string, videoFile string) videoInfo {
	now := time.Now().Format(time.RFC3339)
	size := int64(0)
	if fi, err := os.Stat(videoFile); err == nil {
		size = fi.Size()
	}
	return videoInfo{
		ID:           videoID,
		Title:        videoID,
		Uploader:     strings.TrimSpace(seriesName),
		SourceURL:    localSeriesSourceURL(seriesName),
		SourceTitle:  strings.TrimSpace(seriesName),
		UpdatedAt:    now,
		DownloadedAt: now,
		Size:         size,
	}
}

type videoDurationProbeFunc func(string) (float64, error)

func ensureLocalVideoDurationMetadata(dir string, videoID string, videoFile string, info videoInfo, probe videoDurationProbeFunc) (videoInfo, bool, error) {
	if info.Duration > 0 {
		return info, false, nil
	}
	if strings.TrimSpace(videoFile) == "" || probe == nil {
		return info, false, nil
	}
	duration, err := probe(videoFile)
	if err != nil {
		return info, false, err
	}
	seconds := int64(math.Round(duration))
	if seconds <= 0 && duration > 0 {
		seconds = 1
	}
	if seconds <= 0 {
		return info, false, nil
	}
	if info.ID == "" {
		info.ID = videoID
	}
	info.Duration = seconds
	if err := writeLocalVideoInfo(dir, firstNonBlank(videoID, info.ID), info); err != nil {
		return info, false, err
	}
	return info, true, nil
}

func writeLocalVideoInfo(dir string, videoID string, info videoInfo) error {
	relative, err := relativeMediaPath(dir)
	if err != nil {
		return err
	}
	if info.ID == "" {
		info.ID = firstNonBlank(videoID, filepath.Base(dir))
	}
	if info.Title == "" {
		info.Title = info.ID
	}
	if strings.TrimSpace(info.UploadDate) == "" {
		info.UploadDate = time.Now().Format("20060102")
	}
	info.RelativePath = relative
	return upsertVideoInfoRecord(info, relative, readVideoSourceRefs(dir), "ready")
}

type thumbnailGenerationOptions struct {
	Force         bool
	MaxCandidates int
}

type thumbnailTarget struct {
	VideoID       string
	Dir           string
	VideoPath     string
	ThumbnailPath string
}

type thumbnailRegenerationSummary struct {
	Total     int
	Generated int
	Failed    int
}

func generateLocalVideoThumbnail(videoFile string, target string) error {
	return generateLocalVideoThumbnailWithOptions(videoFile, target, thumbnailGenerationOptions{})
}

func generateLocalVideoThumbnailWithOptions(videoFile string, target string, options thumbnailGenerationOptions) error {
	if _, err := os.Stat(target); err == nil {
		if !options.Force {
			return nil
		}
	}
	ffmpeg, err := resolveFFmpegBinary()
	if err != nil {
		return err
	}
	duration, probeErr := probeVideoDurationSeconds(videoFile)
	if probeErr != nil {
		log.Printf("[YOUTUBE][thumbnail] duration probe failed file=%s err=%v; fallback to 5s", filepath.Base(videoFile), probeErr)
	}
	candidates := thumbnailCandidateTimestamps(duration)
	if options.MaxCandidates > 0 && len(candidates) > options.MaxCandidates {
		candidates = candidates[:options.MaxCandidates]
	}
	tempDir := filepath.Dir(target)
	targetStem := strings.TrimSuffix(filepath.Base(target), filepath.Ext(target))
	cleanupThumbnailCandidateFiles(tempDir, targetStem)
	tempPrefix := fmt.Sprintf(".%s.thumb-%d-", targetStem, os.Getpid())
	defer cleanupThumbnailCandidateFiles(tempDir, targetStem)
	type generatedCandidate struct {
		path  string
		size  int64
		score float64
	}
	generated := []generatedCandidate{}
	darkGenerated := []generatedCandidate{}
	var lastErr error
	for index, seconds := range candidates {
		tempPath := filepath.Join(tempDir, fmt.Sprintf("%s%d.jpg", tempPrefix, index))
		_ = os.Remove(tempPath)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		args := []string{"-y", "-ss", thumbnailTimestampArg(seconds), "-analyzeduration", "100M", "-probesize", "100M"}
		args = append(args, ffmpegInputArgs(videoFile)...)
		args = append(args, "-an", "-sn", "-dn", "-frames:v", "1", "-update", "1", "-q:v", "2", tempPath)
		cmd := exec.CommandContext(ctx, ffmpeg, args...)
		output, runErr := cmd.CombinedOutput()
		ctxErr := ctx.Err()
		cancel()
		if ctxErr != nil {
			runErr = ctxErr
		}
		if runErr != nil {
			lastErr = fmt.Errorf("%w: %s", runErr, summarizeText(string(output), 500))
			_ = os.Remove(tempPath)
			continue
		}
		info, statErr := os.Stat(tempPath)
		if statErr != nil || info.Size() <= 0 {
			if statErr != nil {
				lastErr = statErr
			} else {
				lastErr = fmt.Errorf("empty thumbnail candidate at %.1fs", seconds)
			}
			_ = os.Remove(tempPath)
			continue
		}
		score, scoreErr := thumbnailBrightnessScore(tempPath)
		if scoreErr != nil {
			lastErr = scoreErr
			_ = os.Remove(tempPath)
			continue
		}
		if score < 12 {
			lastErr = fmt.Errorf("dark thumbnail candidate at %.1fs score=%.1f", seconds, score)
			darkGenerated = append(darkGenerated, generatedCandidate{path: tempPath, size: info.Size(), score: score})
			continue
		}
		generated = append(generated, generatedCandidate{path: tempPath, size: info.Size(), score: score})
	}
	if len(generated) == 0 {
		if len(darkGenerated) > 0 {
			log.Printf("[YOUTUBE][thumbnail] all generated candidates are dark file=%s target=%s candidates=%d lastErr=%v; using best dark candidate", filepath.Base(videoFile), filepath.Base(target), len(darkGenerated), lastErr)
			generated = darkGenerated
		} else {
			if lastErr != nil {
				return lastErr
			}
			return fmt.Errorf("no thumbnail candidate generated")
		}
	}
	sort.SliceStable(generated, func(i, j int) bool {
		if math.Abs(generated[i].score-generated[j].score) > 20 {
			return generated[i].score > generated[j].score
		}
		return generated[i].size > generated[j].size
	})
	best := generated[0].path
	for _, candidate := range generated[1:] {
		_ = os.Remove(candidate.path)
	}
	if err := os.Rename(best, target); err != nil {
		_ = os.Remove(best)
		return err
	}
	return nil
}

func cleanupThumbnailCandidateFiles(dir string, targetStem string) {
	if strings.TrimSpace(dir) == "" || strings.TrimSpace(targetStem) == "" {
		return
	}
	matches, _ := filepath.Glob(filepath.Join(dir, "."+targetStem+".thumb-*.jpg"))
	for _, match := range matches {
		_ = os.Remove(match)
	}
}

func thumbnailCandidateTimestamps(durationSeconds float64) []float64 {
	if durationSeconds <= 0 {
		return []float64{30, 120, 300, 600}
	}
	if durationSeconds <= 60 {
		return []float64{roundThumbnailSeconds(clampFloat(durationSeconds/2, 1, math.Max(1, durationSeconds-1)))}
	}
	maxSecond := math.Max(1, durationSeconds-1)
	ratios := []float64{0.50, 0.58, 0.42}
	result := make([]float64, 0, len(ratios))
	seen := map[float64]bool{}
	for _, ratio := range ratios {
		seconds := roundThumbnailSeconds(clampFloat(durationSeconds*ratio, 1, maxSecond))
		if seen[seconds] {
			continue
		}
		seen[seconds] = true
		result = append(result, seconds)
	}
	return result
}

func thumbnailBrightnessScore(path string) (float64, error) {
	ffmpeg, err := resolveFFmpegBinary()
	if err != nil {
		return 0, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, ffmpeg, "-hide_banner", "-i", path, "-vf", "scale=1:1,format=gray", "-frames:v", "1", "-f", "rawvideo", "-")
	output, runErr := cmd.Output()
	if ctx.Err() != nil {
		return 0, ctx.Err()
	}
	if runErr != nil {
		return 0, runErr
	}
	if len(output) == 0 {
		return 0, fmt.Errorf("empty thumbnail brightness output")
	}
	return float64(output[0]), nil
}

func roundThumbnailSeconds(value float64) float64 {
	return math.Round(value*10) / 10
}

func clampFloat(value float64, minValue float64, maxValue float64) float64 {
	if value < minValue {
		return minValue
	}
	if value > maxValue {
		return maxValue
	}
	return value
}

func thumbnailTimestampArg(seconds float64) string {
	if seconds < 0 {
		seconds = 0
	}
	return strconv.FormatFloat(seconds, 'f', 1, 64)
}

func probeVideoDurationSeconds(videoFile string) (float64, error) {
	var ffprobeErr error
	ffprobe, err := resolveFFprobeBinary()
	if err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		args := []string{"-v", "error"}
		args = append(args, ffprobeInputOptions(videoFile)...)
		args = append(args, "-show_entries", "format=duration", "-of", "default=noprint_wrappers=1:nokey=1", videoFile)
		cmd := exec.CommandContext(ctx, ffprobe, args...)
		output, runErr := cmd.CombinedOutput()
		ctxErr := ctx.Err()
		cancel()
		if ctxErr != nil {
			runErr = ctxErr
		}
		value := strings.TrimSpace(string(output))
		if runErr == nil {
			if value != "" && !strings.EqualFold(value, "N/A") {
				duration, parseErr := strconv.ParseFloat(value, 64)
				if parseErr == nil && duration > 0 {
					return duration, nil
				}
			}
		}
		if runErr != nil {
			ffprobeErr = fmt.Errorf("ffprobe duration probe failed: %w output=%s", runErr, summarizeText(string(output), 500))
		} else {
			ffprobeErr = fmt.Errorf("ffprobe duration missing output=%s", summarizeText(value, 500))
		}
	} else {
		ffprobeErr = fmt.Errorf("ffprobe unavailable: %w", err)
	}
	duration, err := probeVideoDurationSecondsWithFFmpeg(videoFile)
	if err != nil && ffprobeErr != nil {
		return 0, fmt.Errorf("%v; ffmpeg fallback: %w", ffprobeErr, err)
	}
	return duration, err
}

func probeVideoDurationSecondsWithFFmpeg(videoFile string) (float64, error) {
	ffmpeg, err := resolveFFmpegBinary()
	if err != nil {
		return 0, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	args := append([]string{"-hide_banner"}, ffmpegInputArgs(videoFile)...)
	cmd := exec.CommandContext(ctx, ffmpeg, args...)
	output, runErr := cmd.CombinedOutput()
	text := string(output)
	if ctx.Err() != nil {
		return 0, fmt.Errorf("ffmpeg duration probe timeout: %w output=%s", ctx.Err(), summarizeText(text, 500))
	}
	duration, ok := parseFFmpegDurationSeconds(text)
	if ok {
		return duration, nil
	}
	if runErr != nil {
		return 0, fmt.Errorf("ffmpeg duration probe failed: %w output=%s", runErr, summarizeText(text, 500))
	}
	return 0, fmt.Errorf("ffmpeg duration not found output=%s", summarizeText(text, 500))
}

func ffmpegInputArgs(videoFile string) []string {
	args := ffprobeInputOptions(videoFile)
	return append(args, "-i", videoFile)
}

func ffprobeInputOptions(videoFile string) []string {
	if !isAListWebDAVMediaURL(videoFile) {
		return nil
	}
	header := alistWebDAVAuthorizationHeader()
	if header == "" {
		return nil
	}
	return []string{"-headers", header}
}

func isAListWebDAVMediaURL(value string) bool {
	base := strings.TrimRight(alistBaseURL(), "/") + "/dav/"
	return strings.HasPrefix(strings.TrimSpace(value), base)
}

func parseFFmpegDurationSeconds(output string) (float64, bool) {
	for _, rawLine := range strings.Split(strings.ReplaceAll(output, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(rawLine)
		index := strings.Index(line, "Duration:")
		if index < 0 {
			continue
		}
		value := strings.TrimSpace(line[index+len("Duration:"):])
		if comma := strings.Index(value, ","); comma >= 0 {
			value = strings.TrimSpace(value[:comma])
		}
		parts := strings.Split(value, ":")
		if len(parts) != 3 {
			continue
		}
		hours, hourErr := strconv.ParseFloat(parts[0], 64)
		minutes, minuteErr := strconv.ParseFloat(parts[1], 64)
		seconds, secondErr := strconv.ParseFloat(parts[2], 64)
		if hourErr != nil || minuteErr != nil || secondErr != nil {
			continue
		}
		duration := hours*3600 + minutes*60 + seconds
		if duration > 0 {
			return duration, true
		}
	}
	return 0, false
}

func listOneOneFiveThumbnailTargets() ([]thumbnailTarget, error) {
	root := strings.TrimSpace(youtubeOtherArchiveDir)
	if root == "" {
		return []thumbnailTarget{}, nil
	}
	if _, err := os.Stat(root); err != nil {
		if os.IsNotExist(err) {
			return []thumbnailTarget{}, nil
		}
		return nil, err
	}
	targets := []thumbnailTarget{}
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !entry.IsDir() || path == root {
			return nil
		}
		if !directoryHasVideoFiles(path) {
			return nil
		}
		videoFile, err := findFirstVideoFile(path)
		if err != nil {
			return err
		}
		if videoFile == "" {
			return filepath.SkipDir
		}
		info := readVideoInfo(path, filepath.Base(path))
		videoID := firstNonBlank(info.ID, filepath.Base(path))
		if videoID == "" {
			return filepath.SkipDir
		}
		targets = append(targets, thumbnailTarget{
			VideoID:       videoID,
			Dir:           path,
			VideoPath:     videoFile,
			ThumbnailPath: filepath.Join(path, videoID+".jpg"),
		})
		return filepath.SkipDir
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(targets, func(i, j int) bool {
		return targets[i].Dir < targets[j].Dir
	})
	return targets, nil
}

func regenerateOneOneFiveVideoThumbnails() (thumbnailRegenerationSummary, error) {
	targets, err := listOneOneFiveThumbnailTargets()
	if err != nil {
		return thumbnailRegenerationSummary{}, err
	}
	summary := thumbnailRegenerationSummary{Total: len(targets)}
	for _, target := range targets {
		if err := generateLocalVideoThumbnailWithOptions(target.VideoPath, target.ThumbnailPath, thumbnailGenerationOptions{Force: true, MaxCandidates: 2}); err != nil {
			summary.Failed++
			log.Printf("[YOUTUBE][thumbnail] regenerate failed id=%s file=%s err=%v", target.VideoID, target.VideoPath, err)
			continue
		}
		summary.Generated++
		upsertVideoInfoFromKnownID(target.VideoID, "")
		log.Printf("[YOUTUBE][thumbnail] regenerated id=%s thumbnail=%s", target.VideoID, target.ThumbnailPath)
	}
	if summary.Failed > 0 {
		return summary, fmt.Errorf("thumbnail regeneration failed for %d of %d videos", summary.Failed, summary.Total)
	}
	return summary, nil
}

func regenerateOneOneFiveVideoThumbnailByID(videoID string) (thumbnailRegenerationSummary, error) {
	videoID = strings.TrimSpace(videoID)
	if videoID == "" {
		return thumbnailRegenerationSummary{}, fmt.Errorf("empty video id")
	}
	targets, err := listOneOneFiveThumbnailTargets()
	if err != nil {
		return thumbnailRegenerationSummary{}, err
	}
	for _, target := range targets {
		if target.VideoID != videoID {
			continue
		}
		summary := thumbnailRegenerationSummary{Total: 1}
		if err := generateLocalVideoThumbnailWithOptions(target.VideoPath, target.ThumbnailPath, thumbnailGenerationOptions{Force: true, MaxCandidates: 2}); err != nil {
			summary.Failed = 1
			return summary, err
		}
		summary.Generated = 1
		upsertVideoInfoFromKnownID(target.VideoID, "")
		log.Printf("[YOUTUBE][thumbnail] regenerated id=%s thumbnail=%s", target.VideoID, target.ThumbnailPath)
		return summary, nil
	}
	return thumbnailRegenerationSummary{}, fmt.Errorf("115 video id not found: %s", videoID)
}

func resolveFFmpegBinary() (string, error) {
	output, err := exec.Command("python3", "-c", "import imageio_ffmpeg; print(imageio_ffmpeg.get_ffmpeg_exe())").Output()
	imageioFFmpeg := ""
	if err == nil {
		imageioFFmpeg = strings.TrimSpace(string(output))
	}
	candidates := []string{
		os.Getenv("FOCUSLOCK_FFMPEG_BIN"),
		imageioFFmpeg,
		"/home/tao/.local/lib/python3.9/site-packages/imageio_ffmpeg/binaries/ffmpeg-linux-x86_64-v7.0.2",
		"/usr/local/bin/ffmpeg",
		"ffmpeg",
		"/usr/bin/ffmpeg",
	}
	for _, candidate := range uniqueNonEmptyStrings(candidates...) {
		if path, err := exec.LookPath(candidate); err == nil {
			return path, nil
		}
		if fi, err := os.Stat(candidate); err == nil && !fi.IsDir() {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("ffmpeg binary not found")
}

func resolveFFprobeBinary() (string, error) {
	candidates := []string{
		os.Getenv("FOCUSLOCK_FFPROBE_BIN"),
		"ffprobe",
		"/usr/bin/ffprobe",
		"/usr/local/bin/ffprobe",
	}
	if ffmpeg, err := resolveFFmpegBinary(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(ffmpeg), "ffprobe"))
	}
	for _, candidate := range uniqueNonEmptyStrings(candidates...) {
		if path, err := exec.LookPath(candidate); err == nil {
			return path, nil
		}
		if fi, err := os.Stat(candidate); err == nil && !fi.IsDir() {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("ffprobe binary not found")
}

func localSeriesSourceURL(seriesName string) string {
	return "https://local.focuslock/library/" + safeMediaFileStem(seriesName)
}

func safeMediaFileStem(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	var builder strings.Builder
	lastDash := false
	for _, r := range value {
		// Blocklist: file-system / URL unsafe characters → collapse to '-'
		if r == '/' || r == '\\' || r == ':' || r == '*' ||
			r == '?' || r == '"' || r == '<' || r == '>' || r == '|' ||
			r < 0x20 {
			if !lastDash {
				builder.WriteByte('-')
				lastDash = true
			}
			continue
		}
		// Whitespace (spaces, tabs, newlines, etc.) → collapse to single '-'
		if unicode.IsSpace(r) {
			if !lastDash {
				builder.WriteByte('-')
				lastDash = true
			}
			continue
		}
		builder.WriteRune(r)
		lastDash = false
	}
	return strings.Trim(builder.String(), "-")
}

func storedVideoDirSortKey(stored storedVideoDir) int64 {
	info := readVideoInfo(stored.Dir, stored.Name)
	if key := videoInfoSortKey(info); key > 0 {
		return key
	}
	if fi, err := os.Stat(stored.Dir); err == nil {
		return fi.ModTime().Unix()
	}
	return 0
}

func copyDirectoryInto(sourceDir string, targetDir string) error {
	sourceDir = strings.TrimSpace(sourceDir)
	targetDir = strings.TrimSpace(targetDir)
	if sourceDir == "" || targetDir == "" {
		return nil
	}
	cleanSource, _ := filepath.Abs(sourceDir)
	cleanTarget, _ := filepath.Abs(targetDir)
	if cleanSource == cleanTarget {
		return nil
	}
	return filepath.WalkDir(sourceDir, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(sourceDir, path)
		if err != nil {
			return err
		}
		targetPath := filepath.Join(targetDir, relative)
		if entry.IsDir() {
			return os.MkdirAll(targetPath, 0o755)
		}
		return copyFileIfChanged(path, targetPath)
	})
}

func copyFileIfChanged(sourcePath string, targetPath string) error {
	sourceInfo, err := os.Stat(sourcePath)
	if err != nil {
		return err
	}
	if targetInfo, err := os.Stat(targetPath); err == nil && targetInfo.Size() == sourceInfo.Size() && !targetInfo.ModTime().Before(sourceInfo.ModTime()) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
		return err
	}
	in, err := os.Open(sourcePath)
	if err != nil {
		return err
	}
	defer in.Close()
	tempPath := fmt.Sprintf("%s.tmp-%d-%d", targetPath, os.Getpid(), time.Now().UnixNano())
	out, err := os.OpenFile(tempPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, sourceInfo.Mode())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(tempPath)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tempPath)
		return err
	}
	_ = os.Chtimes(tempPath, sourceInfo.ModTime(), sourceInfo.ModTime())
	return os.Rename(tempPath, targetPath)
}

func sameFilesystemPath(left string, right string) bool {
	leftAbs, _ := filepath.Abs(strings.TrimSpace(left))
	rightAbs, _ := filepath.Abs(strings.TrimSpace(right))
	return leftAbs != "" && rightAbs != "" && leftAbs == rightAbs
}

func videoSourceBucketName(sourceURL string) string {
	normalized := normalizeVideoSourceURL(sourceURL)
	if normalized == "" {
		return ""
	}
	return videoSourceBucketStem(sourceURL) + "-" + shortHash(normalized)
}

func videoSourceBucketStem(sourceURL string) string {
	normalized := normalizeVideoSourceURL(sourceURL)
	if normalized == "" {
		return ""
	}
	candidate := normalized
	if !strings.HasPrefix(candidate, "http://") && !strings.HasPrefix(candidate, "https://") {
		candidate = "https://" + candidate
	}
	if parsed, err := url.Parse(candidate); err == nil {
		parts := []string{parsed.Host}
		trimmedPath := strings.Trim(parsed.Path, "/")
		if trimmedPath != "" {
			parts = append(parts, strings.Split(trimmedPath, "/")...)
		}
		candidate = strings.Join(parts, "-")
	}
	var builder strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(candidate) {
		allowed := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
		if allowed {
			builder.WriteRune(r)
			lastDash = false
			continue
		}
		if !lastDash {
			builder.WriteByte('-')
			lastDash = true
		}
	}
	value := strings.Trim(builder.String(), "-")
	if value == "" {
		value = "source"
	}
	if len(value) > 48 {
		value = strings.Trim(value[:48], "-")
	}
	return value
}

func currentVideoServerSummary() map[string]any {
	videoServerSummaryMu.Lock()
	if cachedVideoServerSummary != nil && time.Since(cachedVideoServerSummaryAt) < 30*time.Second {
		summary := copyMapAny(cachedVideoServerSummary)
		videoServerSummaryMu.Unlock()
		return summary
	}
	if !videoServerSummaryRefreshRunning {
		videoServerSummaryRefreshRunning = true
		go refreshVideoServerSummaryCache()
	}
	summary := copyMapAny(cachedVideoServerSummary)
	videoServerSummaryMu.Unlock()
	if summary == nil {
		summary = map[string]any{}
	}
	summary["summaryRefreshing"] = true
	return summary
}

func refreshVideoServerSummaryCache() {
	started := time.Now()
	summary := currentVideoServerSummarySlow()
	summary["summaryUpdatedAt"] = time.Now().Format(time.RFC3339)
	videoServerSummaryMu.Lock()
	cachedVideoServerSummary = summary
	cachedVideoServerSummaryAt = time.Now()
	videoServerSummaryRefreshRunning = false
	videoServerSummaryMu.Unlock()
	log.Printf("[YOUTUBE] refreshed server summary duration=%s", time.Since(started).Round(time.Millisecond))
}

func copyMapAny(source map[string]any) map[string]any {
	if source == nil {
		return nil
	}
	copied := make(map[string]any, len(source))
	for key, value := range source {
		copied[key] = value
	}
	return copied
}

func currentVideoServerSummarySlow() map[string]any {
	directoryCount := 0
	metadataCount := 0
	directReadyCount := 0
	hostedVideoCount := 0
	archiveDirectoryCount := 0
	storedDirs, err := listStoredVideoDirs()
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]any{"metadataCount": 0, "directoryCount": 0, "hostedVideoCount": 0}
		}
		return map[string]any{"error": err.Error()}
	}
	directoryCount = len(storedDirs)
	for _, stored := range storedDirs {
		dir := stored.Dir
		if _, _, ok := readVideoInfoFromDB(dir, filepath.Base(dir)); ok {
			metadataCount++
		}
		if len(readDirectVideoURLCandidates(dir)) > 0 {
			directReadyCount++
		}
		if _, hostedFile, err := findHostedVideoFileForDir(dir, stored.ID, stored.Name); err == nil && hostedFile != "" {
			hostedVideoCount++
		}
	}
	if dirs, archiveErr := listArchivedVideoDirs(); archiveErr == nil {
		archiveDirectoryCount = len(dirs)
	}
	return map[string]any{
		"directoryCount":        directoryCount,
		"metadataCount":         metadataCount,
		"directReadyCount":      directReadyCount,
		"hostedVideoCount":      hostedVideoCount,
		"archiveDirectoryCount": archiveDirectoryCount,
		"mediaRoot":             youtubeMediaDir,
		"archiveRoot":           youtubeArchiveDir,
		"archiveRoots":          listConfiguredVideoArchiveRoots(),
		"otherArchiveRoot":      youtubeOtherArchiveDir,
	}
}

func listDownloadedVideos(r *http.Request) ([]videoInfo, error) {
	if items, ok, err := listDownloadedVideosFromDB(r); err != nil {
		return nil, err
	} else if ok {
		log.Printf("[YOUTUBE][DB] list returned=%d", len(items))
		return items, nil
	}
	return nil, fmt.Errorf("video database has no ready rows")
}

func storedVideoDirReadyForEnumeration(stored storedVideoDir, hasVideo bool) (bool, string) {
	if !videoDirRequiresCompleteResources(stored.RelativePath) {
		return true, ""
	}
	if !hasVideo {
		return false, "video_missing"
	}
	if findThumbnailFile(stored.Dir) == "" {
		return false, "thumbnail_missing"
	}
	if len(findReadySubtitleFilesForDir(stored.Dir, stored.RelativePath)) == 0 {
		return false, "subtitle_missing"
	}
	return true, ""
}

func videoDirRequiresCompleteResources(relativePath string) bool {
	relativePath = filepath.ToSlash(strings.TrimSpace(relativePath))
	if relativePath == "" {
		return false
	}
	if isYouTubeSubscriptionRelativePath(relativePath) || isArchive115RelativePath(relativePath) {
		return true
	}
	return false
}

func findReadySubtitleFilesForDir(dir string, relativePath string) []string {
	preferredLanguage := preferredSubtitleLanguageForVideoDir(dir, relativePath)
	files := findSubtitleFiles(dir)
	if preferredLanguage == "" || preferredLanguage == "all" {
		return files
	}
	result := make([]string, 0, len(files))
	for _, file := range files {
		if normalizeSubtitleLanguage(subtitleLanguage(filepath.Base(file))) == preferredLanguage {
			result = append(result, file)
		}
	}
	return result
}

func publishVideoMetadataEventFromDir(videoID string, dir string, sourceURL string) {
	publishVideoMetadataEventFromDirWithFallback(videoID, dir, sourceURL, videoInfo{})
}

func publishPlaylistVideoMetadataEventFromDir(entry playlistVideoEntry, dir string, sourceURL string) {
	videoID := firstNonBlank(entry.ID, videoIDFromYouTubeURL(canonicalPlaylistEntryVideoURL(entry)))
	publishVideoMetadataEventFromDirWithFallback(videoID, dir, sourceURL, videoInfoFromPlaylistEntry(entry, sourceURL))
}

func publishVideoMetadataEventFromDirWithFallback(videoID string, dir string, sourceURL string, fallback videoInfo) {
	originalDir := dir
	info, ok := videoInfoFromDirForEventWithFallback(videoID, dir, sourceURL, fallback)
	if !ok {
		return
	}
	assets, err := publishedAListVideoAssetsFromInfo(info)
	if err != nil {
		log.Printf("[YOUTUBE][PUBLISH] metadata event assets resolve failed id=%s dir=%s err=%v", info.ID, dir, err)
		return
	}
	ctx := context.Background()
	sourceRefs := readVideoSourceRefs(dir)
	standardDir, standardAssets, err := standardizeLocalYouTubePublishedAssets(ctx, dir, info, assets)
	if err != nil {
		log.Printf("[YOUTUBE][PUBLISH] metadata event standardize failed id=%s dir=%s err=%v", info.ID, dir, err)
		return
	}
	dir = standardDir
	assets = standardAssets
	if err := uploadLocalPublishedAListVideoAssets(ctx, assets); err != nil {
		log.Printf("[YOUTUBE][ALIST] metadata event upload failed id=%s dir=%s err=%v", info.ID, dir, err)
		return
	}
	registered, err := registerReadyAListVideo(ctx, info, assets, sourceRefs)
	if err != nil {
		log.Printf("[YOUTUBE][DB] event upsert failed id=%s dir=%s err=%v", info.ID, dir, err)
		return
	}
	videoStreamHub.publish(registered)
	cleanupPublishedLocalVideoDir(dir, registered.ID)
	if !sameFilesystemPath(originalDir, dir) {
		cleanupPublishedLocalVideoDir(originalDir, registered.ID)
	}
	log.Printf("[YOUTUBE] published metadata event id=%s title=%s", registered.ID, summarizeText(registered.Title, 120))
}

func videoInfoFromDirForEvent(videoID string, dir string, sourceURL string) (videoInfo, bool) {
	return videoInfoFromDirForEventWithFallback(videoID, dir, sourceURL, videoInfo{})
}

func videoInfoFromDirForEventWithFallback(videoID string, dir string, sourceURL string, fallback videoInfo) (videoInfo, bool) {
	videoID = strings.TrimSpace(videoID)
	dir = strings.TrimSpace(dir)
	if videoID == "" || dir == "" {
		return videoInfo{}, false
	}
	directCandidates := readDirectVideoURLCandidates(dir)
	hostedFile, hostedErr := findFirstVideoFile(dir)
	hostedRelative := ""
	if hostedErr == nil && hostedFile != "" {
		hostedRelative, hostedErr = relativeMediaPath(hostedFile)
	}
	hasHostedVideo := hostedErr == nil && hostedFile != ""
	if len(directCandidates) == 0 && !hasHostedVideo {
		return videoInfo{}, false
	}
	relative, err := relativeMediaPath(dir)
	if err != nil {
		log.Printf("[YOUTUBE] metadata event relative path failed id=%s dir=%s err=%v", videoID, dir, err)
		return videoInfo{}, false
	}
	info := readVideoInfo(dir, videoID)
	info = mergeVideoInfoFallback(info, fallback)
	info.ID = firstNonBlank(info.ID, videoID)
	stored := storedVideoDir{
		ID:           info.ID,
		Name:         filepath.Base(dir),
		RelativePath: relative,
		Dir:          dir,
	}
	if ready, reason := storedVideoDirReadyForEnumeration(stored, hasHostedVideo); !ready {
		log.Printf("[YOUTUBE] metadata event delayed id=%s rel=%s reason=%s", info.ID, relative, reason)
		return videoInfo{}, false
	}
	if info.Title == "" {
		info.Title = info.ID
	}
	info.SourceURL = firstNonBlank(sourceURL, info.SourceURL)
	info.UpdatedAt = firstNonBlank(info.UpdatedAt, bestAvailableDownloadedAt(dir))
	info.DownloadedAt = bestAvailableDownloadedAt(dir)
	if len(directCandidates) > 0 {
		info.VideoURL = directCandidates[0]
		info.VideoURLCandidates = append([]string(nil), directCandidates...)
	}
	info.DirectVideoURLCandidates = directCandidates
	if expiresAt := earliestDirectVideoURLExpiry(directCandidates); !expiresAt.IsZero() {
		info.DirectVideoURLExpiresAt = expiresAt.Format(time.RFC3339)
		info.DirectVideoURLExpiresAtMs = expiresAt.UnixMilli()
	}
	if thumbnailFile := findThumbnailFile(dir); thumbnailFile != "" {
		thumbnailPath := joinAListRelative(relative, filepath.Base(thumbnailFile))
		info.ThumbnailURL = thumbnailPath
		info.ThumbnailURLCandidates = []string{thumbnailPath}
	}
	subtitles := readHostedSubtitleInfos(nil, dir, relative)
	if len(subtitles) > 0 {
		info.SubtitleURL = subtitles[0].URL
		info.SubtitleURLCandidates = subtitles[0].URLCandidates
		info.Subtitles = subtitles
	}
	if hasHostedVideo {
		info.VideoURL = hostedRelative
		info.VideoURLCandidates = []string{hostedRelative}
		if fi, statErr := os.Stat(hostedFile); statErr == nil {
			info.Size = fi.Size()
			if fi.ModTime().After(videoUpdatedTime(info)) {
				info.DownloadedAt = fi.ModTime().Format(time.RFC3339)
			}
		}
	}
	if enriched, changed, enrichErr := enrichVideoInfoWithTransientYouTubeMetadata(context.Background(), info, sourceURL); enrichErr != nil {
		log.Printf("[YOUTUBE][METADATA] transient enrich failed id=%s source=%s title=%s duration=%d err=%v", info.ID, summarizeVideoURLForLog(sourceURL), summarizeText(info.Title, 80), info.Duration, enrichErr)
	} else if changed {
		log.Printf("[YOUTUBE][METADATA] transient enrich applied id=%s title=%s->%s duration=%d->%d", info.ID, summarizeText(info.Title, 80), summarizeText(enriched.Title, 80), info.Duration, enriched.Duration)
		info = enriched
	}
	if enriched, changed, durationErr := enrichVideoInfoWithLocalVideoDuration(info, hostedFile, probeVideoDurationSeconds); durationErr != nil {
		log.Printf("[YOUTUBE][METADATA] local duration probe failed id=%s file=%s err=%v", info.ID, filepath.Base(hostedFile), durationErr)
	} else if changed {
		log.Printf("[YOUTUBE][METADATA] local duration probe applied id=%s duration=%d", info.ID, enriched.Duration)
		info = enriched
	}
	info = applyVideoSourceProfile(nil, info)
	return info, true
}

func videoInfoFromPlaylistEntry(entry playlistVideoEntry, sourceURL string) videoInfo {
	videoID := firstNonBlank(entry.ID, videoIDFromYouTubeURL(canonicalPlaylistEntryVideoURL(entry)))
	now := time.Now().Format(time.RFC3339)
	duration := int64(0)
	if entry.Duration > 0 {
		duration = int64(math.Round(entry.Duration))
		if duration <= 0 {
			duration = 1
		}
	}
	return videoInfo{
		ID:             videoID,
		Title:          firstNonBlank(entry.DisplayTitle, entry.Title, videoID),
		Uploader:       firstNonBlank(entry.Uploader, entry.Channel),
		Duration:       duration,
		UploadDate:     strings.TrimSpace(entry.UploadDate),
		PublishedAt:    videoPublishedAt(entry.UploadDate, entry.Timestamp, entry.ReleaseTS),
		SourceLanguage: strings.TrimSpace(entry.SourceLanguage),
		UpdatedAt:      now,
		DownloadedAt:   now,
		SourceURL:      strings.TrimSpace(sourceURL),
		SourceTitle:    firstNonBlank(entry.SourceTitle, entry.Channel, entry.Uploader),
	}
}

func mergeVideoInfoFallback(info videoInfo, fallback videoInfo) videoInfo {
	info.ID = firstNonBlank(info.ID, fallback.ID)
	if strings.TrimSpace(info.Title) == "" || strings.TrimSpace(info.Title) == strings.TrimSpace(info.ID) {
		info.Title = firstNonBlank(fallback.Title, info.Title)
	}
	info.Uploader = firstNonBlank(info.Uploader, fallback.Uploader)
	info.Description = firstNonBlank(info.Description, fallback.Description)
	if info.Duration <= 0 {
		info.Duration = fallback.Duration
	}
	info.UploadDate = firstNonBlank(info.UploadDate, fallback.UploadDate)
	info.PublishedAt = firstNonBlank(info.PublishedAt, fallback.PublishedAt)
	info.SourceLanguage = firstNonBlank(info.SourceLanguage, fallback.SourceLanguage)
	info.UpdatedAt = firstNonBlank(info.UpdatedAt, fallback.UpdatedAt)
	info.DownloadedAt = firstNonBlank(info.DownloadedAt, fallback.DownloadedAt)
	info.SourceURL = firstNonBlank(info.SourceURL, fallback.SourceURL)
	info.SourceTitle = firstNonBlank(info.SourceTitle, fallback.SourceTitle)
	info.SourceAvatarURL = firstNonBlank(info.SourceAvatarURL, fallback.SourceAvatarURL)
	if len(info.SourceAvatarURLCandidates) == 0 {
		info.SourceAvatarURLCandidates = append([]string(nil), fallback.SourceAvatarURLCandidates...)
	}
	info.VideoURL = firstNonBlank(info.VideoURL, fallback.VideoURL)
	if len(info.VideoURLCandidates) == 0 {
		info.VideoURLCandidates = append([]string(nil), fallback.VideoURLCandidates...)
	}
	if len(info.DirectVideoURLCandidates) == 0 {
		info.DirectVideoURLCandidates = append([]string(nil), fallback.DirectVideoURLCandidates...)
	}
	info.DirectVideoURLExpiresAt = firstNonBlank(info.DirectVideoURLExpiresAt, fallback.DirectVideoURLExpiresAt)
	info.ThumbnailURL = firstNonBlank(info.ThumbnailURL, fallback.ThumbnailURL)
	if len(info.ThumbnailURLCandidates) == 0 {
		info.ThumbnailURLCandidates = append([]string(nil), fallback.ThumbnailURLCandidates...)
	}
	info.SubtitleURL = firstNonBlank(info.SubtitleURL, fallback.SubtitleURL)
	if len(info.SubtitleURLCandidates) == 0 {
		info.SubtitleURLCandidates = append([]string(nil), fallback.SubtitleURLCandidates...)
	}
	if len(info.Subtitles) == 0 {
		info.Subtitles = append([]subtitleInfo(nil), fallback.Subtitles...)
	}
	info.InfoURL = firstNonBlank(info.InfoURL, fallback.InfoURL)
	if len(info.InfoURLCandidates) == 0 {
		info.InfoURLCandidates = append([]string(nil), fallback.InfoURLCandidates...)
	}
	if info.Size <= 0 {
		info.Size = fallback.Size
	}
	return info
}

func publishVideoMetadataEvent(videoID string) {
	videoID = strings.TrimSpace(videoID)
	if videoID == "" {
		return
	}
	videos, err := listDownloadedVideos(nil)
	if err != nil {
		log.Printf("[YOUTUBE] publish metadata event list failed id=%s err=%v", videoID, err)
		return
	}
	for _, video := range videos {
		if strings.TrimSpace(video.ID) == videoID {
			videoStreamHub.publish(video)
			log.Printf("[YOUTUBE] published metadata event id=%s title=%s", video.ID, summarizeText(video.Title, 120))
			return
		}
	}
	log.Printf("[YOUTUBE] metadata event skipped; id=%s not listable yet", videoID)
}

func refreshDirectVideoURLsIfNeeded(videoID string) (videoInfo, error) {
	dir, info, err := findVideoDirAndInfo(videoID)
	if err != nil {
		return videoInfo{}, err
	}
	directCandidates := readDirectVideoURLCandidates(dir)
	if len(directCandidates) == 0 || directVideoURLsExpiringWithin(directCandidates, 10*time.Minute) {
		sourceURL := firstNonBlank(readVideoSourceRefs(dir)...)
		if sourceURL == "" {
			sourceURL = info.SourceURL
		}
		if sourceURL == "" {
			return videoInfo{}, fmt.Errorf("video %s has no source url for direct refresh", videoID)
		}
		log.Printf("[YOUTUBE] refresh direct urls id=%s source=%s", videoID, summarizeVideoURLForLog(sourceURL))
		config, _ := loadVideoURLConfig()
		if err := downloadVideoMetadataOnlyToRoot(sourceURL, filepath.Dir(dir), subtitleLanguagesForVideoURL(config, sourceURL)); err != nil {
			return videoInfo{}, fmt.Errorf("refresh direct urls failed: %w", err)
		}
		dir, info, err = findVideoDirAndInfo(videoID)
		if err != nil {
			return videoInfo{}, err
		}
		directCandidates = readDirectVideoURLCandidates(dir)
	}
	if len(directCandidates) == 0 {
		return videoInfo{}, fmt.Errorf("video %s has no direct url candidates", videoID)
	}
	info.VideoURL = directCandidates[0]
	info.VideoURLCandidates = append([]string(nil), directCandidates...)
	info.DirectVideoURLCandidates = directCandidates
	info.DownloadedAt = bestAvailableDownloadedAt(dir)
	info.UpdatedAt = bestAvailableDownloadedAt(dir)
	if expiresAt := earliestDirectVideoURLExpiry(directCandidates); !expiresAt.IsZero() {
		info.DirectVideoURLExpiresAt = expiresAt.Format(time.RFC3339)
		info.DirectVideoURLExpiresAtMs = expiresAt.UnixMilli()
	}
	return info, nil
}

func findVideoDirAndInfo(videoID string) (string, videoInfo, error) {
	stored, err := findStoredVideoDirByID(videoID)
	if err != nil {
		return "", videoInfo{}, err
	}
	return stored.Dir, readVideoInfo(stored.Dir, stored.Name), nil
}

func directVideoURLsExpiringWithin(urls []string, within time.Duration) bool {
	expiresAt := earliestDirectVideoURLExpiry(urls)
	if expiresAt.IsZero() {
		return false
	}
	return time.Until(expiresAt) <= within
}

func earliestDirectVideoURLExpiry(urls []string) time.Time {
	var earliest time.Time
	for _, raw := range urls {
		expiresAt := directVideoURLExpiry(raw)
		if expiresAt.IsZero() {
			continue
		}
		if earliest.IsZero() || expiresAt.Before(earliest) {
			earliest = expiresAt
		}
	}
	return earliest
}

func directVideoURLExpiry(raw string) time.Time {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return time.Time{}
	}
	value := strings.TrimSpace(parsed.Query().Get("expire"))
	if value == "" {
		value = strings.TrimSpace(parsed.Query().Get("expires"))
	}
	if value == "" {
		return time.Time{}
	}
	seconds, err := strconv.ParseInt(value, 10, 64)
	if err != nil || seconds <= 0 {
		return time.Time{}
	}
	return time.Unix(seconds, 0)
}

func videoInfoSortKey(info videoInfo) int64 {
	if parsed := parseTimeSortKey(info.PublishedAt); parsed > 0 {
		return parsed
	}
	if parsed := parseTimeSortKey(info.UploadDate); parsed > 0 {
		return parsed
	}
	if parsed := parseTimeSortKey(info.UpdatedAt); parsed > 0 {
		return parsed
	}
	return 0
}

func parseTimeSortKey(value string) int64 {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	if parsed, err := time.Parse(time.RFC3339, value); err == nil {
		return parsed.Unix()
	}
	digits := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, value)
	if len(digits) >= 8 {
		if parsed, err := time.Parse("20060102", digits[:8]); err == nil {
			return parsed.Unix()
		}
	}
	return 0
}

func matchesRequestedVideoURLs(dir string, info videoInfo, requestedURLs []string, sourceIndex videoSourceIndex) bool {
	if len(requestedURLs) == 0 {
		return false
	}
	for _, requested := range requestedURLs {
		if sameVideoSourceURL(info.SourceURL, requested) {
			return true
		}
		for _, id := range videoIDsForIndexedSource(sourceIndex, requested) {
			if strings.TrimSpace(id) != "" && strings.TrimSpace(id) == strings.TrimSpace(info.ID) {
				return true
			}
		}
		if videoInfoReferencesURL(dir, requested) {
			return true
		}
	}
	return false
}

func configuredSourceURLForVideo(videoID string, sourceIndex videoSourceIndex, preferredSources []string) string {
	videoID = strings.TrimSpace(videoID)
	if videoID == "" {
		return ""
	}
	for _, sourceURL := range sanitizeVideoURLs(preferredSources) {
		for _, id := range videoIDsForIndexedSource(sourceIndex, sourceURL) {
			if strings.TrimSpace(id) == videoID {
				return sourceURL
			}
		}
	}
	sources := make([]string, 0, len(sourceIndex.Sources))
	for sourceURL, ids := range sourceIndex.Sources {
		for _, id := range ids {
			if strings.TrimSpace(id) == videoID {
				sources = append(sources, sourceURL)
				break
			}
		}
	}
	sort.Strings(sources)
	if len(sources) == 0 {
		return ""
	}
	return sources[0]
}

func videoIDsForIndexedSource(sourceIndex videoSourceIndex, sourceURL string) []string {
	ids := []string{}
	for indexedURL, indexedIDs := range sourceIndex.Sources {
		if sameVideoSourceURL(indexedURL, sourceURL) {
			ids = append(ids, indexedIDs...)
		}
	}
	return uniqueNonBlank(ids)
}

func indexedVideoIDSetForSource(sourceURL string) map[string]bool {
	db, err := openVideoSourceDB()
	if err != nil {
		log.Printf("[YOUTUBE] load source index for incremental sync failed source=%s err=%v", summarizeVideoURLForLog(sourceURL), err)
		return map[string]bool{}
	}
	defer db.Close()
	ids := videoIDsForSourceDB(db, sourceURL)
	result := make(map[string]bool, len(ids))
	for _, id := range ids {
		if strings.TrimSpace(id) != "" {
			result[id] = true
		}
	}
	return result
}

func hasDownloadedVideoForSource(sourceURL string) bool {
	db, err := openVideoSourceDB()
	if err != nil {
		log.Printf("[YOUTUBE] load source index for downloaded source check failed source=%s err=%v", summarizeVideoURLForLog(sourceURL), err)
		return false
	}
	defer db.Close()
	for _, videoID := range videoIDsForSourceDB(db, sourceURL) {
		if strings.TrimSpace(videoID) == "" {
			continue
		}
		file, err := findFirstVideoFile(videoStorageDirForSource(sourceURL, videoID))
		if err != nil {
			if !os.IsNotExist(err) {
				log.Printf("[YOUTUBE] downloaded source check skipped unreadable dir source=%s id=%s err=%v", summarizeVideoURLForLog(sourceURL), videoID, err)
			}
			continue
		}
		if file != "" {
			return true
		}
	}
	return false
}

func configuredSourceURLForDir(dir string, configuredURLs []string) string {
	for _, sourceURL := range sanitizeVideoURLs(configuredURLs) {
		if videoInfoReferencesURL(dir, sourceURL) {
			return sourceURL
		}
	}
	return ""
}

func bestAvailableDownloadedAt(dir string) string {
	if info, _, ok := readVideoInfoFromDB(dir, filepath.Base(dir)); ok {
		if strings.TrimSpace(info.DownloadedAt) != "" {
			return info.DownloadedAt
		}
	}
	paths := []string{findThumbnailFile(dir)}
	var latest time.Time
	for _, path := range paths {
		if path == "" {
			continue
		}
		if fi, err := os.Stat(path); err == nil && fi.ModTime().After(latest) {
			latest = fi.ModTime()
		}
	}
	if latest.IsZero() {
		return ""
	}
	return latest.Format(time.RFC3339)
}

func listVideoDirectoryIDs() []string {
	storedDirs, err := listStoredVideoDirs()
	if err != nil {
		return []string{}
	}
	ids := []string{}
	for _, stored := range storedDirs {
		info := readVideoInfo(stored.Dir, stored.Name)
		id := firstNonBlank(info.ID, stored.Name)
		if id != "" {
			ids = append(ids, id)
		}
	}
	return uniqueNonBlank(ids)
}

func newVideoIDs(before []string, after []string) []string {
	beforeSet := map[string]bool{}
	for _, id := range before {
		beforeSet[id] = true
	}
	ids := []string{}
	for _, id := range after {
		if strings.TrimSpace(id) != "" && !beforeSet[id] {
			ids = append(ids, id)
		}
	}
	return uniqueNonBlank(ids)
}

func findVideoIDsReferencingURL(sourceURL string) []string {
	sourceURL = strings.TrimSpace(sourceURL)
	if sourceURL == "" {
		return []string{}
	}
	storedDirs, err := listStoredVideoDirs()
	if err != nil {
		return []string{}
	}
	ids := []string{}
	for _, stored := range storedDirs {
		dir := stored.Dir
		info := readVideoInfo(dir, stored.Name)
		if videoInfoReferencesURL(dir, sourceURL) {
			ids = append(ids, firstNonBlank(info.ID, stored.Name))
		}
	}
	return uniqueNonBlank(ids)
}

func deleteVideoDirByID(id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil
	}
	stored, err := findStoredVideoDirByID(id)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	cleanRoot, _ := filepath.Abs(youtubeMediaDir)
	cleanDir, _ := filepath.Abs(stored.Dir)
	if !strings.HasPrefix(cleanDir, cleanRoot+string(os.PathSeparator)) {
		return fmt.Errorf("invalid video dir for id %s", id)
	}
	if err := os.RemoveAll(cleanDir); err != nil {
		return err
	}
	if err := markVideoDeletedInDB(id); err != nil {
		log.Printf("[YOUTUBE][DB] mark deleted failed id=%s err=%v", id, err)
	}
	return nil
}

func videoInfoReferencesURL(dir string, sourceURL string) bool {
	sourceURL = strings.TrimSpace(sourceURL)
	if sourceURL == "" {
		return false
	}
	for _, candidate := range readVideoSourceRefs(dir) {
		if sameVideoSourceURL(candidate, sourceURL) {
			return true
		}
	}
	return false
}

func readVideoSourceRefs(dir string) []string {
	info, sourceRefs, ok := readVideoInfoFromDB(dir, filepath.Base(dir))
	if ok && len(sourceRefs) > 0 {
		return sourceRefs
	}
	if ok && strings.TrimSpace(info.SourceURL) != "" {
		return uniqueNonBlank(append(sourceRefs, info.SourceURL))
	}
	return []string{}
}

func directoryHasVideoFiles(dir string) bool {
	file, err := findFirstVideoFile(dir)
	return err == nil && file != ""
}

func readVideoInfoFromDB(dir string, fallbackID string) (videoInfo, []string, bool) {
	relative, relErr := relativeMediaPath(dir)
	if relErr != nil {
		relative = ""
	}
	db, err := openVideoSourceDB()
	if err != nil {
		return videoInfo{}, nil, false
	}
	defer db.Close()
	if relative != "" && relative != "." {
		if info, refs, ok := readVideoInfoFromDBByQuery(db, "relative_path", relative); ok {
			return info, refs, true
		}
	}
	fallbackID = strings.TrimSpace(fallbackID)
	if fallbackID == "" && dir != "" {
		fallbackID = strings.TrimSpace(filepath.Base(dir))
	}
	if fallbackID == "" {
		return videoInfo{}, nil, false
	}
	return readVideoInfoFromDBByQuery(db, "video_id", fallbackID)
}

func readReadyVideoInfoFromDBByID(videoID string) (videoInfo, bool, error) {
	videoID = strings.TrimSpace(videoID)
	if videoID == "" {
		return videoInfo{}, false, nil
	}
	db, err := openVideoSourceDB()
	if err != nil {
		return videoInfo{}, false, err
	}
	defer db.Close()
	var readyState string
	err = db.QueryRow(`
		SELECT ready_state
		FROM videos
		WHERE deleted_at = '' AND video_id = ?
		ORDER BY db_updated_at DESC LIMIT 1`, videoID).Scan(&readyState)
	if err == sql.ErrNoRows {
		return videoInfo{}, false, nil
	}
	if err != nil {
		return videoInfo{}, false, err
	}
	if readyState != "ready" {
		return videoInfo{}, false, nil
	}
	info, _, ok := readVideoInfoFromDBByQuery(db, "video_id", videoID)
	return info, ok, nil
}

func readVideoInfoFromDBByQuery(db *sql.DB, where string, value string) (videoInfo, []string, bool) {
	if db == nil {
		return videoInfo{}, nil, false
	}
	value = strings.TrimSpace(value)
	if value == "" {
		return videoInfo{}, nil, false
	}
	var item videoInfo
	var sourceAvatarCandidatesJSON string
	var videoCandidatesJSON string
	var directVideoCandidatesJSON string
	var thumbnailCandidatesJSON string
	var subtitleCandidatesJSON string
	var subtitlesJSON string
	var infoCandidatesJSON string
	var sourceRefsJSON string
	var sourceKind string
	var relativePath string
	var playbackStatus string
	var assetKind string
	var transcodeJobID string
	var transcodeTargetProfile string
	var transcodeError string
	var transcodeUpdatedAt string
	var hasVideo int
	var hasThumbnail int
	var hasSubtitle int
	err := db.QueryRow(`
		SELECT
			video_id, title, uploader, description, duration, upload_date, published_at,
			source_language, updated_at, downloaded_at, source_kind, source_url, source_title,
			source_avatar_url, source_avatar_candidates_json, source_refs_json, relative_path,
			video_url, video_candidates_json, direct_video_candidates_json, direct_video_expires_at,
			original_video_url, playable_video_url, playback_status, asset_kind, transcode_job_id,
			transcode_target_profile, transcode_progress, transcode_estimated_ready_seconds,
			transcode_error, transcode_updated_at,
			thumbnail_url, thumbnail_candidates_json, subtitle_url, subtitle_candidates_json,
			subtitles_json, subtitle_source_kind, info_url, info_candidates_json, size,
			has_video, has_thumbnail, has_subtitle
		FROM videos
		WHERE deleted_at = '' AND `+where+` = ?
		ORDER BY db_updated_at DESC LIMIT 1`, value).Scan(
		&item.ID,
		&item.Title,
		&item.Uploader,
		&item.Description,
		&item.Duration,
		&item.UploadDate,
		&item.PublishedAt,
		&item.SourceLanguage,
		&item.UpdatedAt,
		&item.DownloadedAt,
		&sourceKind,
		&item.SourceURL,
		&item.SourceTitle,
		&item.SourceAvatarURL,
		&sourceAvatarCandidatesJSON,
		&sourceRefsJSON,
		&relativePath,
		&item.VideoURL,
		&videoCandidatesJSON,
		&directVideoCandidatesJSON,
		&item.DirectVideoURLExpiresAt,
		&item.OriginalVideoURL,
		&item.PlayableVideoURL,
		&playbackStatus,
		&assetKind,
		&transcodeJobID,
		&transcodeTargetProfile,
		&item.TranscodeProgress,
		&item.EstimatedReadySeconds,
		&transcodeError,
		&transcodeUpdatedAt,
		&item.ThumbnailURL,
		&thumbnailCandidatesJSON,
		&item.SubtitleURL,
		&subtitleCandidatesJSON,
		&subtitlesJSON,
		&item.SubtitleSourceKind,
		&item.InfoURL,
		&infoCandidatesJSON,
		&item.Size,
		&hasVideo,
		&hasThumbnail,
		&hasSubtitle,
	)
	if err != nil {
		return videoInfo{}, nil, false
	}
	item.RelativePath = strings.TrimSpace(relativePath)
	item.SourceKind = strings.TrimSpace(sourceKind)
	item.PlaybackStatus = strings.TrimSpace(playbackStatus)
	item.AssetKind = strings.TrimSpace(assetKind)
	item.TranscodeJobID = strings.TrimSpace(transcodeJobID)
	item.TranscodeTargetProfile = strings.TrimSpace(transcodeTargetProfile)
	item.TranscodeError = strings.TrimSpace(transcodeError)
	item.TranscodeUpdatedAt = strings.TrimSpace(transcodeUpdatedAt)
	item.SourceAvatarURLCandidates = decodeStringListJSON(sourceAvatarCandidatesJSON)
	item.VideoURLCandidates = decodeStringListJSON(videoCandidatesJSON)
	item.DirectVideoURLCandidates = decodeStringListJSON(directVideoCandidatesJSON)
	item.ThumbnailURLCandidates = decodeStringListJSON(thumbnailCandidatesJSON)
	item.SubtitleURLCandidates = decodeStringListJSON(subtitleCandidatesJSON)
	item.Subtitles = decodeSubtitleInfoListJSON(subtitlesJSON)
	item.InfoURLCandidates = decodeStringListJSON(infoCandidatesJSON)
	item.HasVideo = hasVideo != 0
	item.HasThumbnail = hasThumbnail != 0
	item.HasSubtitle = hasSubtitle != 0
	if expiresAt := earliestDirectVideoURLExpiry(item.DirectVideoURLCandidates); !expiresAt.IsZero() {
		item.DirectVideoURLExpiresAt = expiresAt.Format(time.RFC3339)
		item.DirectVideoURLExpiresAtMs = expiresAt.UnixMilli()
	}
	sourceRefs := decodeStringListJSON(sourceRefsJSON)
	if strings.TrimSpace(item.ID) == "" {
		return videoInfo{}, nil, false
	}
	return withVideoLibraryMetadata(item), sourceRefs, true
}

func filterSubtitleInfosByPreferred(items []subtitleInfo, preferredLanguage string) []subtitleInfo {
	preferredLanguage = normalizeSubtitleLanguage(preferredLanguage)
	if preferredLanguage == "" {
		seen := map[string]bool{}
		result := make([]subtitleInfo, 0, len(items))
		for _, item := range items {
			language := firstNonBlank(normalizeSubtitleLanguage(item.Language), "und")
			label := strings.TrimSpace(item.Label)
			if label == "" {
				label = subtitleLabel(language)
			}
			key := language + "|" + label
			if seen[key] {
				continue
			}
			seen[key] = true
			item.Language = language
			item.Label = label
			result = append(result, item)
		}
		return result
	}
	filtered := make([]subtitleInfo, 0, 2)
	for _, item := range items {
		if normalizeSubtitleLanguage(item.Language) == preferredLanguage {
			filtered = append(filtered, item)
			break
		}
	}
	return filtered
}

func sameVideoSourceURL(left string, right string) bool {
	left = normalizeVideoSourceURL(left)
	right = normalizeVideoSourceURL(right)
	if left == "" || right == "" {
		return false
	}
	return left == right
}

func normalizeVideoSourceURL(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	value = strings.ReplaceAll(value, "\\u0026", "&")
	value = strings.ReplaceAll(value, "&amp;", "&")
	if parsed, err := url.Parse(value); err == nil {
		query := parsed.Query()
		query.Del("si")
		parsed.RawQuery = query.Encode()
		if strings.Contains(strings.ToLower(parsed.Host), "youtube.com") && parsed.RawQuery == "" {
			segments := strings.Split(strings.Trim(parsed.Path, "/"), "/")
			if len(segments) == 2 && segments[1] == "videos" && (strings.HasPrefix(segments[0], "@") || segments[0] == "channel" || segments[0] == "user" || segments[0] == "c") {
				parsed.Path = "/" + segments[0]
			} else if len(segments) == 3 && segments[2] == "videos" && (segments[0] == "channel" || segments[0] == "user" || segments[0] == "c") {
				parsed.Path = "/" + segments[0] + "/" + segments[1]
			}
		}
		value = parsed.String()
	}
	value = strings.TrimRight(value, "/")
	value = strings.TrimPrefix(value, "http://")
	value = strings.TrimPrefix(value, "https://")
	value = strings.TrimPrefix(value, "www.")
	return value
}

func readVideoInfo(dir string, fallbackID string) videoInfo {
	if info, _, ok := readVideoInfoFromDB(dir, fallbackID); ok {
		if strings.TrimSpace(info.ID) == "" {
			info.ID = firstNonBlank(fallbackID, filepath.Base(dir))
		}
		if info.ID == "" {
			return videoInfo{ID: firstNonBlank(fallbackID, filepath.Base(dir))}
		}
		if strings.TrimSpace(info.Title) == "" {
			info.Title = info.ID
		}
		if strings.TrimSpace(info.UpdatedAt) == "" {
			info.UpdatedAt = bestAvailableDownloadedAt(dir)
		}
		return info
	}
	fallbackID = firstNonBlank(strings.TrimSpace(fallbackID), strings.TrimSpace(filepath.Base(dir)))
	return videoInfo{ID: fallbackID}
}

func videoPublishedAt(uploadDate string, timestamp int64, releaseTS int64) string {
	if timestamp > 0 {
		return time.Unix(timestamp, 0).UTC().Format(time.RFC3339)
	}
	if releaseTS > 0 {
		return time.Unix(releaseTS, 0).UTC().Format(time.RFC3339)
	}
	digits := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, uploadDate)
	if len(digits) >= 8 {
		if parsed, err := time.Parse("20060102", digits[:8]); err == nil {
			return parsed.UTC().Format(time.RFC3339)
		}
	}
	return ""
}

func readDirectVideoURLCandidates(dir string) []string {
	if info, _, ok := readVideoInfoFromDB(dir, filepath.Base(dir)); ok {
		candidates := uniqueNonBlank(append([]string{}, info.DirectVideoURLCandidates...))
		if len(candidates) > 0 {
			return candidates
		}
		if len(info.VideoURLCandidates) > 0 {
			return uniqueNonBlank(info.VideoURLCandidates)
		}
		if strings.TrimSpace(info.VideoURL) != "" {
			return uniqueNonBlank([]string{info.VideoURL})
		}
	}
	return []string{}
}

func directVideoURLCandidatesFromInfo(data []byte) []string {
	var raw struct {
		URL                string `json:"url"`
		Ext                string `json:"ext"`
		FormatID           string `json:"format_id"`
		Filesize           int64  `json:"filesize"`
		FilesizeApprox     int64  `json:"filesize_approx"`
		RequestedDownloads []struct {
			URL            string `json:"url"`
			Ext            string `json:"ext"`
			Filesize       int64  `json:"filesize"`
			FilesizeApprox int64  `json:"filesize_approx"`
		} `json:"requested_downloads"`
		Formats []struct {
			URL            string `json:"url"`
			Ext            string `json:"ext"`
			Protocol       string `json:"protocol"`
			FormatID       string `json:"format_id"`
			VCodec         string `json:"vcodec"`
			ACodec         string `json:"acodec"`
			Filesize       int64  `json:"filesize"`
			FilesizeApprox int64  `json:"filesize_approx"`
		} `json:"formats"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return []string{}
	}

	type directCandidate struct {
		url   string
		score int64
	}
	candidates := []directCandidate{}
	addCandidate := func(url string, ext string, formatID string, size int64) {
		if !isDirectDownloadVideoURL(url, ext) {
			return
		}
		score := size
		if score <= 0 {
			score = 1
		}
		if strings.Contains(strings.ToLower(formatID), "1200") {
			score += 1_000_000_000
		}
		candidates = append(candidates, directCandidate{url: strings.TrimSpace(url), score: score})
	}
	addCandidate(raw.URL, raw.Ext, raw.FormatID, firstPositive(raw.Filesize, raw.FilesizeApprox))
	for _, item := range raw.RequestedDownloads {
		addCandidate(item.URL, item.Ext, "", firstPositive(item.Filesize, item.FilesizeApprox))
	}
	for _, format := range raw.Formats {
		if strings.EqualFold(format.Protocol, "m3u8") || strings.EqualFold(format.Protocol, "m3u8_native") {
			continue
		}
		addCandidate(format.URL, format.Ext, format.FormatID, firstPositive(format.Filesize, format.FilesizeApprox))
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		return candidates[i].score > candidates[j].score
	})
	result := []string{}
	seen := map[string]bool{}
	for _, candidate := range candidates {
		if seen[candidate.url] {
			continue
		}
		seen[candidate.url] = true
		result = append(result, candidate.url)
		if len(result) >= 8 {
			break
		}
	}
	return result
}

func isDirectDownloadVideoURL(rawURL string, ext string) bool {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return false
	}
	lowerURL := strings.ToLower(rawURL)
	if !strings.HasPrefix(lowerURL, "http://") && !strings.HasPrefix(lowerURL, "https://") {
		return false
	}
	if strings.Contains(lowerURL, ".m3u8") || strings.Contains(lowerURL, "manifest/") {
		return false
	}
	ext = strings.ToLower(strings.TrimSpace(ext))
	return ext == "" || ext == "mp4" || strings.Contains(lowerURL, ".mp4")
}

func firstPositive(values ...int64) int64 {
	for _, value := range values {
		if value > 0 {
			return value
		}
	}
	return 0
}

func findVideoFile(dir string) (string, error) {
	matches, err := filepath.Glob(filepath.Join(dir, "*.mp4"))
	if err != nil || len(matches) == 0 {
		return "", err
	}
	sort.Strings(matches)
	return matches[0], nil
}

func hostedVideoDir(videoID string) string {
	videoID = strings.TrimSpace(videoID)
	if videoID == "" || strings.TrimSpace(youtubeHostedMediaDir) == "" {
		return ""
	}
	return filepath.Join(youtubeHostedMediaDir, videoID)
}

func findHostedVideoFile(names ...string) (string, string, error) {
	for _, name := range uniqueNonBlank(names) {
		dirs := []string{}
		if dir, err := findVideoDirByID(name); err == nil && dir != "" {
			dirs = append(dirs, dir)
		}
		if dir := hostedVideoDir(name); dir != "" {
			dirs = append(dirs, dir)
		}
		for _, dir := range uniqueNonBlank(dirs) {
			file, err := findFirstVideoFile(dir)
			if err != nil || file == "" {
				continue
			}
			relative, relErr := relativeMediaPath(file)
			if relErr != nil {
				return "", "", relErr
			}
			return relative, file, nil
		}
	}
	return "", "", nil
}

func findHostedVideoFileForDir(dir string, names ...string) (string, string, error) {
	if file, err := findFirstVideoFile(dir); err != nil {
		return "", "", err
	} else if file != "" {
		relative, relErr := relativeMediaPath(file)
		if relErr != nil {
			return "", "", relErr
		}
		return relative, file, nil
	}
	return findHostedVideoFile(names...)
}

func findFirstVideoFile(dir string) (string, error) {
	files, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	candidates := make([]string, 0, len(files))
	for _, file := range files {
		if file.IsDir() {
			continue
		}
		switch strings.ToLower(filepath.Ext(file.Name())) {
		case ".mp4", ".m4v", ".mkv", ".webm", ".mov", ".avi":
			candidates = append(candidates, filepath.Join(dir, file.Name()))
		}
	}
	if len(candidates) == 0 {
		return "", nil
	}
	sort.Strings(candidates)
	return candidates[0], nil
}

func ensureHostedVideosForConfiguredURL(videoURL string, config videoURLConfig) error {
	if err := os.MkdirAll(youtubeHostedMediaDir, 0o755); err != nil {
		return err
	}
	items, err := listDownloadedVideos(nil)
	if err != nil {
		return err
	}
	for _, item := range items {
		if !sameVideoSourceURL(item.SourceURL, videoURL) {
			continue
		}
		if _, hostedFile, err := findHostedVideoFile(item.ID); err != nil {
			return err
		} else if hostedFile != "" {
			continue
		}
		sourceURL := strings.TrimSpace(item.SourceURL)
		if sourceURL == "" {
			continue
		}
		if err := downloadHostedVideoFile(item.ID, sourceURL, videoURL); err != nil {
			return err
		}
		maybeGenerateHostedSubtitleForVideo(videoURL, item.ID, videoStorageDirForSource(videoURL, item.ID), subtitleLanguagesForVideoURL(config, videoURL))
	}
	return nil
}

func downloadHostedVideoFile(videoID string, sourceURL string, sourceGroupURL string) error {
	videoID = strings.TrimSpace(videoID)
	sourceURL = strings.TrimSpace(sourceURL)
	if videoID == "" || sourceURL == "" {
		return nil
	}
	groupURL := firstNonBlank(strings.TrimSpace(sourceGroupURL), sourceURL)
	targetDir := videoStorageDirForSource(groupURL, videoID)
	if targetDir == "" {
		return fmt.Errorf("empty hosted video dir for id %s", videoID)
	}
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return err
	}
	if existing, err := findFirstVideoFile(targetDir); err != nil {
		return err
	} else if existing != "" {
		upsertVideoInfoFromKnownID(videoID, groupURL)
		return nil
	}
	args := []string{
		"--ignore-errors",
		"--no-playlist",
		"--paths", videoStorageRootForSource(groupURL),
		"--output", "%(id)s/%(id)s.%(ext)s",
		"--extractor-args", ytDlpYouTubeExtractorArgs(),
		"--format", ytDlpYouTubeFormat(),
		"--continue",
		"--no-overwrites",
		"--no-write-info-json",
		"--no-write-thumbnail",
		"--no-write-subs",
		"--no-write-auto-subs",
		sourceURL,
	}
	cmd, err := buildYtDlpCommand(args...)
	if err != nil {
		return err
	}
	cmd.Dir = repoRoot
	log.Printf("[YOUTUBE] hosted video download started id=%s url=%s target=%s", videoID, summarizeVideoURLForLog(sourceURL), targetDir)
	ctx, cancel := context.WithTimeout(context.Background(), ytDlpVideoDownloadTimeout())
	defer cancel()
	output, err := runYtDlpCommand(ctx, cmd, "hosted-video:"+sourceURL)
	if err != nil {
		return fmt.Errorf("yt-dlp hosted video download failed id=%s: %w: %s", videoID, err, strings.TrimSpace(string(output)))
	}
	if file, checkErr := findFirstVideoFile(targetDir); checkErr != nil {
		return checkErr
	} else if file == "" {
		return fmt.Errorf("hosted video download finished without video file for id %s", videoID)
	}
	log.Printf("[YOUTUBE] hosted video download completed id=%s output=%s", videoID, summarizeText(string(output), 700))
	upsertVideoInfoFromKnownID(videoID, groupURL)
	return nil
}

func purgeServerDownloadedVideos() error {
	storedDirs, err := listStoredVideoDirs()
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, stored := range storedDirs {
		dir := stored.Dir
		files, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, file := range files {
			if file.IsDir() {
				continue
			}
			ext := strings.ToLower(filepath.Ext(file.Name()))
			switch ext {
			case ".mp4", ".m4v", ".mkv", ".webm", ".mov", ".avi":
				path := filepath.Join(dir, file.Name())
				if removeErr := os.Remove(path); removeErr != nil && !os.IsNotExist(removeErr) {
					return removeErr
				}
			}
		}
	}
	return nil
}

func purgeServerSubtitleFiles() error {
	storedDirs, err := listStoredVideoDirs()
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	subtitleExts := map[string]bool{
		".vtt":   true,
		".srt":   true,
		".ttml":  true,
		".srv1":  true,
		".srv2":  true,
		".srv3":  true,
		".json3": true,
	}
	for _, stored := range storedDirs {
		dir := stored.Dir
		files, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, file := range files {
			if file.IsDir() {
				continue
			}
			if subtitleExts[strings.ToLower(filepath.Ext(file.Name()))] {
				path := filepath.Join(dir, file.Name())
				if removeErr := os.Remove(path); removeErr != nil && !os.IsNotExist(removeErr) {
					return removeErr
				}
			}
		}
	}
	return nil
}

func findInfoFile(dir string) string {
	matches, _ := filepath.Glob(filepath.Join(dir, "*.info.json"))
	if len(matches) == 0 {
		return ""
	}
	sort.Strings(matches)
	return matches[0]
}

func findThumbnailFile(dir string) string {
	patterns := []string{"*.jpg", "*.jpeg", "*.png", "*.webp"}
	for _, pattern := range patterns {
		matches, _ := filepath.Glob(filepath.Join(dir, pattern))
		filtered := make([]string, 0, len(matches))
		for _, match := range matches {
			if strings.HasPrefix(filepath.Base(match), ".") {
				continue
			}
			filtered = append(filtered, match)
		}
		if len(filtered) > 0 {
			sort.Strings(filtered)
			return filtered[0]
		}
	}
	return ""
}

func readSubtitleInfos(dir string) []subtitleInfo {
	return readSubtitleInfosForLanguage(dir, "")
}

func readSubtitleInfosForLanguage(dir string, preferredLanguage string) []subtitleInfo {
	if info, _, ok := readVideoInfoFromDB(dir, filepath.Base(dir)); ok {
		filtered := filterSubtitleInfosByPreferred(info.Subtitles, preferredLanguage)
		if len(filtered) > 0 {
			return filtered
		}
	}
	return []subtitleInfo{}
}

func readHostedSubtitleInfos(r *http.Request, dir string, videoDirName string) []subtitleInfo {
	preferredLanguage := preferredSubtitleLanguageForVideoDir(dir, videoDirName)
	files := findSubtitleFiles(dir)
	result := make([]subtitleInfo, 0, len(files))
	seenLanguages := map[string]bool{}
	for _, file := range files {
		language := normalizeSubtitleLanguage(subtitleLanguage(filepath.Base(file)))
		if preferredLanguage != "" && language != preferredLanguage {
			continue
		}
		if seenLanguages[language] {
			continue
		}
		seenLanguages[language] = true
		mediaPath := joinAListRelative(videoDirName, filepath.Base(file))
		result = append(result, subtitleInfo{
			Language:      firstNonBlank(language, "und"),
			Label:         subtitleLabel(firstNonBlank(language, "und")),
			URL:           mediaPath,
			URLCandidates: []string{mediaPath},
			Format:        strings.TrimPrefix(strings.ToLower(filepath.Ext(file)), "."),
		})
	}
	if len(result) > 0 {
		return firstSubtitleInfoOnly(mergeSubtitleInfos(result, readSubtitleInfosForLanguage(dir, preferredLanguage)))
	}
	return firstSubtitleInfoOnly(readSubtitleInfosForLanguage(dir, preferredLanguage))
}

func preferredSubtitleLanguageForVideoDir(dir string, videoDirName string) string {
	config, err := loadVideoURLConfig()
	if err != nil {
		info := readVideoInfo(dir, filepath.Base(dir))
		return normalizeSubtitleLanguage(info.SourceLanguage)
	}
	sourceURL := sourceURLForRelativeVideoPath(videoDirName, config.URLs)
	if sourceURL == "" {
		sourceURL = configuredSourceURLForDir(dir, config.URLs)
	}
	if sourceURL == "" {
		sourceIndex, indexErr := loadVideoSourceIndex()
		if indexErr == nil {
			info := readVideoInfo(dir, filepath.Base(dir))
			sourceURL = configuredSourceURLForVideo(firstNonBlank(info.ID, filepath.Base(dir)), sourceIndex, config.URLs)
		}
	}
	if sourceURL == "" {
		sourceURL = firstNonBlank(readVideoSourceRefs(dir)...)
	}
	preferred := normalizeSubtitleLanguage(subtitleLanguagesForVideoURL(config, sourceURL))
	if preferred == "all" {
		preferred = ""
	}
	if preferred != "" {
		return preferred
	}
	info := readVideoInfo(dir, filepath.Base(dir))
	return normalizeSubtitleLanguage(info.SourceLanguage)
}

func firstSubtitleInfoOnly(items []subtitleInfo) []subtitleInfo {
	if len(items) == 0 {
		return []subtitleInfo{}
	}
	return []subtitleInfo{items[0]}
}

func mergeSubtitleInfos(primary []subtitleInfo, fallback []subtitleInfo) []subtitleInfo {
	result := make([]subtitleInfo, 0, len(primary)+len(fallback))
	seenKeys := map[string]bool{}
	appendItems := func(items []subtitleInfo) {
		for _, item := range items {
			language := firstNonBlank(normalizeSubtitleLanguage(item.Language), "und")
			label := strings.TrimSpace(item.Label)
			if label == "" {
				label = subtitleLabel(language)
			}
			key := language + "|" + label
			if seenKeys[key] {
				continue
			}
			seenKeys[key] = true
			item.Language = language
			item.Label = label
			result = append(result, item)
		}
	}
	appendItems(primary)
	appendItems(fallback)
	return result
}

func normalizeSubtitleTrackMap(input map[string][]subtitleTrack) map[string][]subtitleTrack {
	grouped := map[string][]subtitleTrack{}
	for language, tracks := range input {
		language = normalizeSubtitleLanguage(language)
		for _, track := range tracks {
			if strings.TrimSpace(track.URL) == "" {
				continue
			}
			if language != "" {
				grouped[language] = append(grouped[language], track)
			}
		}
	}
	for language, tracks := range grouped {
		sort.SliceStable(tracks, func(i, j int) bool {
			left := subtitleTrackPriority(tracks[i].Ext)
			right := subtitleTrackPriority(tracks[j].Ext)
			if left == right {
				return tracks[i].URL < tracks[j].URL
			}
			return left < right
		})
		grouped[language] = tracks
	}
	return grouped
}

func chooseSubtitleTrack(primary map[string][]subtitleTrack, fallback map[string][]subtitleTrack, preferredLanguages []string) *subtitleTrack {
	for _, language := range preferredLanguages {
		if track := firstSubtitleTrackForLanguage(primary, language); track != nil {
			return track
		}
	}
	for _, language := range preferredLanguages {
		if track := firstSubtitleTrackForLanguage(fallback, language); track != nil {
			return track
		}
	}
	if track := firstAnySubtitleTrack(primary); track != nil {
		return track
	}
	return firstAnySubtitleTrack(fallback)
}

func firstSubtitleTrackForLanguage(grouped map[string][]subtitleTrack, language string) *subtitleTrack {
	language = normalizeSubtitleLanguage(language)
	if language == "" {
		return nil
	}
	tracks := grouped[language]
	if len(tracks) == 0 {
		return nil
	}
	track := tracks[0]
	return &track
}

func firstAnySubtitleTrack(grouped map[string][]subtitleTrack) *subtitleTrack {
	languages := make([]string, 0, len(grouped))
	for language := range grouped {
		languages = append(languages, language)
	}
	sort.Strings(languages)
	for _, language := range languages {
		if track := firstSubtitleTrackForLanguage(grouped, language); track != nil {
			return track
		}
	}
	return nil
}

func firstSubtitleTrackForPreferredLanguages(grouped map[string][]subtitleTrack, preferredLanguages []string) *subtitleTrack {
	for _, language := range preferredLanguages {
		if track := firstSubtitleTrackForLanguage(grouped, language); track != nil {
			return track
		}
	}
	return firstAnySubtitleTrack(grouped)
}

func subtitleTrackCandidates(track subtitleTrack) []string {
	urls := []string{track.URL}
	if parsed, err := url.Parse(track.URL); err == nil {
		query := parsed.Query()
		ext := strings.ToLower(strings.TrimSpace(track.Ext))
		for _, candidateExt := range []string{"vtt", "srt", "ttml", "srv3", "srv2", "srv1", "json3"} {
			if candidateExt == ext {
				continue
			}
			query.Set("fmt", candidateExt)
			candidate := *parsed
			candidate.RawQuery = query.Encode()
			urls = append(urls, candidate.String())
		}
	}
	return uniqueNonBlank(urls)
}

func subtitleTrackPriority(ext string) int {
	switch strings.TrimPrefix(strings.ToLower(strings.TrimSpace(ext)), ".") {
	case "vtt":
		return 0
	case "srt":
		return 1
	case "ttml":
		return 2
	case "srv3":
		return 3
	case "srv2":
		return 4
	case "srv1":
		return 5
	case "json3":
		return 6
	default:
		return 7
	}
}

func normalizeSubtitleLanguage(language string) string {
	language = strings.ToLower(strings.TrimSpace(language))
	switch language {
	case "zh-cn", "zh-hans", "zh-sg":
		return "zh-hans"
	case "zh-tw", "zh-hant", "zh-hk", "zh-mo":
		return "zh-hant"
	case "en", "eng", "english":
		return "en"
	case "ja", "jpn", "jp", "japanese", "ja-orig":
		return "ja"
	case "zh", "zho", "chi", "chinese":
		return "zh"
	case "ko", "kor", "korean":
		return "ko"
	case "it", "ita", "italian":
		return "it"
	case "es", "spa", "spanish":
		return "es"
	case "fr", "fra", "fre", "french":
		return "fr"
	case "de", "deu", "ger", "german":
		return "de"
	case "pt", "por", "portuguese":
		return "pt"
	case "ru", "rus", "russian":
		return "ru"
	case "th", "tha", "thai":
		return "th"
	case "vi", "vie", "vietnamese":
		return "vi"
	case "ar", "ara", "arabic":
		return "ar"
	case "hi", "hin", "hindi":
		return "hi"
	case "id", "ind", "indonesian":
		return "id"
	case "ms", "msa", "malay":
		return "ms"
	case "tl", "tgl", "tagalog", "fil", "filipino":
		return "tl"
	case "und", "unk", "unknown", "mul", "zxx":
		return "und"
	default:
		return language
	}
}

func findSubtitleFile(dir string) string {
	matches := findSubtitleFiles(dir)
	if len(matches) == 0 {
		return ""
	}
	return matches[0]
}

func findSubtitleFiles(dir string) []string {
	matches := make([]string, 0)
	for _, pattern := range []string{"*.en*.adjusted.vtt", "*.adjusted.vtt", "*.en*.clean.vtt", "*.clean.vtt", "*.en*.srt", "*.en*.vtt", "*.srt", "*.vtt"} {
		found, _ := filepath.Glob(filepath.Join(dir, pattern))
		for _, file := range found {
			if isIntermediateSubtitleFile(filepath.Base(file)) {
				continue
			}
			matches = append(matches, file)
		}
	}
	if len(matches) == 0 {
		return []string{}
	}
	sort.SliceStable(matches, func(i, j int) bool {
		left := subtitleFilePriority(filepath.Base(matches[i]))
		right := subtitleFilePriority(filepath.Base(matches[j]))
		if left == right {
			return matches[i] < matches[j]
		}
		return left < right
	})
	cleaned := make([]string, 0, len(matches))
	seenLanguages := map[string]bool{}
	for _, match := range matches {
		selected := match
		baseName := filepath.Base(match)
		if strings.EqualFold(filepath.Ext(match), ".vtt") &&
			!strings.Contains(baseName, ".clean.") &&
			!strings.Contains(baseName, ".adjusted.") {
			if cleanPath, err := ensureCleanVTT(match); err == nil && cleanPath != "" {
				selected = cleanPath
			}
		}
		language := subtitleLanguage(filepath.Base(selected))
		if !seenLanguages[language] {
			seenLanguages[language] = true
			cleaned = append(cleaned, selected)
		}
	}
	return cleaned
}

func isIntermediateSubtitleFile(filename string) bool {
	lower := strings.ToLower(strings.TrimSpace(filename))
	return strings.Contains(lower, ".raw.") ||
		strings.Contains(lower, ".raw-") ||
		strings.Contains(lower, "-raw.") ||
		strings.Contains(lower, ".tmp.") ||
		strings.Contains(lower, ".partial.")
}

func subtitleFilePriority(filename string) int {
	lower := strings.ToLower(filename)
	switch {
	case strings.Contains(lower, ".adjusted."):
		return 0
	case strings.Contains(lower, ".clean."):
		return 1
	default:
		return 2
	}
}

func subtitleLanguage(filename string) string {
	parts := strings.Split(filename, ".")
	for i := len(parts) - 2; i >= 0; i-- {
		part := strings.ToLower(strings.TrimSpace(parts[i]))
		if part == "" || part == "info" || part == "clean" || part == "adjusted" {
			continue
		}
		if part == "srt" || part == "vtt" || part == "mp4" {
			continue
		}
		return part
	}
	return "und"
}

func findVideoDirByID(id string) (string, error) {
	stored, err := findStoredVideoDirByID(id)
	if err != nil {
		return "", fmt.Errorf("video %s not found", id)
	}
	return stored.Dir, nil
}

func findSubtitleFileByLanguage(dir string, language string) string {
	language = strings.ToLower(strings.TrimSpace(language))
	subtitles := findSubtitleFiles(dir)
	if len(subtitles) == 0 {
		return ""
	}
	if language == "" || language == "und" {
		return subtitles[0]
	}
	for _, subtitle := range subtitles {
		if strings.EqualFold(subtitleLanguage(filepath.Base(subtitle)), language) {
			return subtitle
		}
	}
	return ""
}

func applySubtitleOffset(source string, offsetMs int64) (string, error) {
	data, err := os.ReadFile(source)
	if err != nil {
		return "", err
	}
	ext := strings.ToLower(filepath.Ext(source))
	var shifted string
	switch ext {
	case ".srt":
		shifted = shiftSubtitleText(string(data), offsetMs, ",")
	default:
		shifted = shiftSubtitleText(string(data), offsetMs, ".")
		ext = ".vtt"
	}
	if strings.TrimSpace(shifted) == strings.TrimSpace(string(data)) && offsetMs != 0 {
		return "", fmt.Errorf("no subtitle timestamps found in %s", filepath.Base(source))
	}
	base := strings.TrimSuffix(source, filepath.Ext(source))
	for {
		next := strings.TrimSuffix(base, ".adjusted")
		if next == base {
			break
		}
		base = next
	}
	target := base + ".adjusted" + ext
	if err := os.WriteFile(target, []byte(shifted), 0o644); err != nil {
		return "", err
	}
	return target, nil
}

func shiftSubtitleText(text string, offsetMs int64, separator string) string {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for i, line := range lines {
		if !strings.Contains(line, "-->") {
			continue
		}
		parts := strings.SplitN(line, "-->", 2)
		if len(parts) != 2 {
			continue
		}
		start := strings.TrimSpace(strings.Fields(parts[0])[0])
		endFields := strings.Fields(strings.TrimSpace(parts[1]))
		if len(endFields) == 0 {
			continue
		}
		end := endFields[0]
		startMs, startOk := parseSubtitleTimeMs(start)
		endMs, endOk := parseSubtitleTimeMs(end)
		if !startOk || !endOk {
			continue
		}
		shiftedStart := formatSubtitleTimeMs(maxInt64(0, startMs+offsetMs), separator)
		shiftedEnd := formatSubtitleTimeMs(maxInt64(0, endMs+offsetMs), separator)
		suffix := strings.TrimPrefix(strings.TrimSpace(parts[1]), end)
		lines[i] = shiftedStart + " --> " + shiftedEnd + suffix
	}
	return strings.Join(lines, "\n")
}

func parseSubtitleTimeMs(raw string) (int64, bool) {
	raw = strings.TrimSpace(strings.ReplaceAll(raw, ",", "."))
	parts := strings.Split(raw, ":")
	if len(parts) != 3 {
		return 0, false
	}
	hours, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return 0, false
	}
	minutes, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return 0, false
	}
	secondParts := strings.SplitN(parts[2], ".", 2)
	seconds, err := strconv.ParseInt(secondParts[0], 10, 64)
	if err != nil {
		return 0, false
	}
	millisText := ""
	if len(secondParts) > 1 {
		millisText = secondParts[1]
	}
	millisText = (millisText + "000")[:3]
	millis, err := strconv.ParseInt(millisText, 10, 64)
	if err != nil {
		return 0, false
	}
	return (((hours*60)+minutes)*60+seconds)*1000 + millis, true
}

func formatSubtitleTimeMs(ms int64, separator string) string {
	hours := ms / 3_600_000
	minutes := (ms % 3_600_000) / 60_000
	seconds := (ms % 60_000) / 1000
	millis := ms % 1000
	return fmt.Sprintf("%02d:%02d:%02d%s%03d", hours, minutes, seconds, separator, millis)
}

func maxInt64(left int64, right int64) int64 {
	if left > right {
		return left
	}
	return right
}

type vttCue struct {
	Timing string
	Lines  []string
}

func ensureCleanVTT(path string) (string, error) {
	cleanPath := strings.TrimSuffix(path, filepath.Ext(path)) + ".clean.vtt"
	sourceInfo, statErr := os.Stat(path)
	cleanInfo, cleanStatErr := os.Stat(cleanPath)
	if statErr == nil && cleanStatErr == nil && !cleanInfo.ModTime().Before(sourceInfo.ModTime()) {
		return cleanPath, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	cues := make([]vttCue, 0)
	var current *vttCue
	flush := func() {
		if current == nil {
			return
		}
		trimmed := make([]string, 0, len(current.Lines))
		for _, line := range current.Lines {
			if strings.TrimSpace(line) != "" {
				trimmed = append(trimmed, line)
			}
		}
		if strings.TrimSpace(current.Timing) != "" && len(trimmed) > 0 {
			current.Lines = trimmed
			cues = append(cues, *current)
		}
		current = nil
	}
	for _, rawLine := range lines {
		line := strings.TrimRight(rawLine, "\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.EqualFold(trimmed, "WEBVTT") {
			continue
		}
		if strings.Contains(trimmed, "-->") {
			flush()
			current = &vttCue{Timing: trimmed}
			continue
		}
		if current == nil {
			continue
		}
		current.Lines = append(current.Lines, line)
	}
	flush()

	seen := map[string]bool{}
	output := []string{"WEBVTT", ""}
	for _, cue := range cues {
		text := strings.TrimSpace(strings.Join(cue.Lines, "\n"))
		key := cue.Timing + "\n" + text
		if seen[key] {
			continue
		}
		seen[key] = true
		output = append(output, cue.Timing)
		output = append(output, cue.Lines...)
		output = append(output, "")
	}
	if err := os.WriteFile(cleanPath, []byte(strings.Join(output, "\n")), 0o644); err != nil {
		return "", err
	}
	return cleanPath, nil
}

func subtitleLabel(language string) string {
	switch strings.ToLower(language) {
	case "en", "eng":
		return "English"
	case "zh", "zh-cn", "zh-hans":
		return "简体中文"
	case "zh-tw", "zh-hant":
		return "繁体中文"
	case "ja", "ja-orig":
		return "日文"
	case "und":
		return "字幕"
	default:
		return language
	}
}

func firstNonBlank(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func uniqueNonBlank(values []string) []string {
	seen := map[string]bool{}
	result := []string{}
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		result = append(result, value)
	}
	return result
}

func hasNonBlank(values []string) bool {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return true
		}
	}
	return false
}

func removeString(values []string, target string) []string {
	result := []string{}
	for _, value := range values {
		if value != target {
			result = append(result, value)
		}
	}
	return result
}

func summarizeText(text string, max int) string {
	text = strings.TrimSpace(strings.Join(strings.Fields(text), " "))
	if len(text) <= max {
		return text
	}
	if max <= 3 {
		return text[:max]
	}
	return text[:max-3] + "..."
}
