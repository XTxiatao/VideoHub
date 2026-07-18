package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestMergeVideoURLsKeepsHistoricalValues(t *testing.T) {
	got := mergeVideoURLs(
		[]string{"https://example.com/a", "https://example.com/b"},
		[]string{"https://example.com/b", "https://example.com/c"},
	)
	want := []string{"https://example.com/a", "https://example.com/b", "https://example.com/c"}
	if len(got) != len(want) {
		t.Fatalf("len(got)=%d want=%d values=%v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got=%v want=%v", got, want)
		}
	}
}

func TestSanitizeVideoURLsSplitsConcatenatedAndDelimitedURLs(t *testing.T) {
	got := sanitizeVideoURLs([]string{
		"https://youtube.com/@lexfridmanhttps://youtube.com/@speakenglishwithvanessa",
		"https://youtube.com/@tedx,https://youtube.com/@jeffsu",
	})
	want := []string{
		"https://youtube.com/@lexfridman",
		"https://youtube.com/@speakenglishwithvanessa",
		"https://youtube.com/@tedx",
		"https://youtube.com/@jeffsu",
	}
	if len(got) != len(want) {
		t.Fatalf("len(got)=%d want=%d values=%v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got=%v want=%v", got, want)
		}
	}
}

func TestLoadVideoURLConfigIncludesBuiltInServerSources(t *testing.T) {
	originalRuntimeDir := runtimeDir
	t.Cleanup(func() {
		runtimeDir = originalRuntimeDir
	})

	runtimeDir = t.TempDir()
	cfg, err := loadVideoURLConfig()
	if err != nil {
		t.Fatalf("load missing config: %v", err)
	}
	if len(cfg.URLs) != 1 || cfg.URLs[0] != "https://youtube.com/@lexfridman" {
		t.Fatalf("default urls=%v want lex fridman source", cfg.URLs)
	}

	if err := saveVideoURLConfig(videoURLConfig{
		URLs:       []string{"https://youtube.com/@ferumi"},
		RecentDays: 7,
	}); err != nil {
		t.Fatalf("save config: %v", err)
	}
	cfg, err = loadVideoURLConfig()
	if err != nil {
		t.Fatalf("load saved config: %v", err)
	}
	want := []string{"https://youtube.com/@ferumi", "https://youtube.com/@lexfridman"}
	if !reflect.DeepEqual(cfg.URLs, want) {
		t.Fatalf("urls=%v want %v", cfg.URLs, want)
	}
}

func TestNormalizeVideoMetadataLimitsMatchesEquivalentSources(t *testing.T) {
	configured := []string{"https://www.youtube.com/@example/videos", "https://www.youtube.com/playlist?list=PL123"}
	limits := map[string]int{
		"https://youtube.com/@example/videos?si=share": 50,
		"https://www.youtube.com/playlist?list=PL123":  200,
		"https://www.youtube.com/@removed/videos":      10,
		"https://www.youtube.com/@ignored/videos":      0,
	}
	got := normalizeVideoMetadataLimits(limits, configured)
	if got[configured[0]] != 50 {
		t.Fatalf("channel limit=%d want=50 map=%v", got[configured[0]], got)
	}
	if got[configured[1]] != 200 {
		t.Fatalf("playlist limit=%d want=200 map=%v", got[configured[1]], got)
	}
	if len(got) != 2 {
		t.Fatalf("limits=%v want exactly 2 retained entries", got)
	}
}

func TestSameVideoSourceURLTreatsYouTubeChannelVideosAsSameSource(t *testing.T) {
	pairs := [][2]string{
		{"https://youtube.com/@example", "https://youtube.com/@example/videos"},
		{"https://www.youtube.com/channel/UC123", "https://youtube.com/channel/UC123/videos"},
	}
	for _, pair := range pairs {
		if !sameVideoSourceURL(pair[0], pair[1]) {
			t.Fatalf("expected %q and %q to be the same source", pair[0], pair[1])
		}
	}
}

func TestLimitPlaylistEntries(t *testing.T) {
	entries := []playlistVideoEntry{{ID: "a"}, {ID: "b"}, {ID: "c"}}
	if got := limitPlaylistEntries(entries, 0); len(got) != 3 {
		t.Fatalf("unlimited len=%d want=3", len(got))
	}
	got := limitPlaylistEntries(entries, 2)
	if len(got) != 2 || got[0].ID != "a" || got[1].ID != "b" {
		t.Fatalf("limited entries=%v want first two", got)
	}
}

func TestDeleteVideosForRemovedURLsKeepsSharedVideos(t *testing.T) {
	originalRuntimeDir := runtimeDir
	originalYoutubeMediaDir := youtubeMediaDir
	originalHostedDir := youtubeHostedMediaDir
	t.Cleanup(func() {
		runtimeDir = originalRuntimeDir
		youtubeMediaDir = originalYoutubeMediaDir
		youtubeHostedMediaDir = originalHostedDir
	})

	tempDir := t.TempDir()
	runtimeDir = tempDir
	youtubeMediaDir = filepath.Join(tempDir, "youtube")
	youtubeHostedMediaDir = filepath.Join(tempDir, "hosted")

	removedURL := "https://www.youtube.com/playlist?list=removed"
	keptURL := "https://www.youtube.com/playlist?list=kept"
	writeTestVideoInfo(t, "removed-only", removedURL, "")
	writeTestVideoInfo(t, "shared", removedURL, keptURL)
	writeTestVideoInfo(t, "kept-only", keptURL, "")

	if err := saveVideoSourceIndex(videoSourceIndex{
		Sources: map[string][]string{
			removedURL: {"removed-only", "shared"},
			keptURL:    {"shared", "kept-only"},
		},
	}); err != nil {
		t.Fatalf("save source index: %v", err)
	}

	deleted, err := deleteVideosForRemovedURLs([]string{removedURL}, []string{keptURL})
	if err != nil {
		t.Fatalf("delete removed url videos: %v", err)
	}
	if len(deleted) != 1 || deleted[0] != "removed-only" {
		t.Fatalf("deleted = %v, want [removed-only]", deleted)
	}
	if _, err := os.Stat(filepath.Join(youtubeMediaDir, "removed-only")); !os.IsNotExist(err) {
		t.Fatalf("removed-only directory still exists or stat failed unexpectedly: %v", err)
	}
	for _, id := range []string{"shared", "kept-only"} {
		if _, err := os.Stat(filepath.Join(youtubeMediaDir, id)); err != nil {
			t.Fatalf("%s should remain: %v", id, err)
		}
	}
}

func TestDeleteVideosForRemovedURLsUsesStructuredIndexOnly(t *testing.T) {
	originalRuntimeDir := runtimeDir
	originalYoutubeMediaDir := youtubeMediaDir
	originalHostedDir := youtubeHostedMediaDir
	t.Cleanup(func() {
		runtimeDir = originalRuntimeDir
		youtubeMediaDir = originalYoutubeMediaDir
		youtubeHostedMediaDir = originalHostedDir
	})

	tempDir := t.TempDir()
	runtimeDir = tempDir
	youtubeMediaDir = filepath.Join(tempDir, "youtube")
	youtubeHostedMediaDir = filepath.Join(tempDir, "hosted")

	removedURL := "https://www.youtube.com/playlist?list=removed"
	writeTestVideoInfo(t, "legacy-info-only", removedURL, "")

	deleted, err := deleteVideosForRemovedURLs([]string{removedURL}, nil)
	if err != nil {
		t.Fatalf("delete removed url videos: %v", err)
	}
	if len(deleted) != 0 {
		t.Fatalf("deleted = %v, want no deletion without structured index membership", deleted)
	}
	if _, err := os.Stat(filepath.Join(youtubeMediaDir, "legacy-info-only")); err != nil {
		t.Fatalf("legacy-info-only should remain without indexed membership: %v", err)
	}
}

func TestVideoSourceIndexMigratesLegacyJSONToSQLite(t *testing.T) {
	originalRuntimeDir := runtimeDir
	originalYoutubeMediaDir := youtubeMediaDir
	originalHostedDir := youtubeHostedMediaDir
	t.Cleanup(func() {
		runtimeDir = originalRuntimeDir
		youtubeMediaDir = originalYoutubeMediaDir
		youtubeHostedMediaDir = originalHostedDir
	})

	tempDir := t.TempDir()
	runtimeDir = tempDir
	youtubeMediaDir = filepath.Join(tempDir, "youtube")
	youtubeHostedMediaDir = filepath.Join(tempDir, "hosted")
	legacy := videoSourceIndex{
		Sources: map[string][]string{
			"https://youtube.com/@example": {"a", "b", "a"},
		},
	}
	data, err := json.Marshal(legacy)
	if err != nil {
		t.Fatalf("marshal legacy index: %v", err)
	}
	if err := os.WriteFile(videoSourceIndexPath(), data, 0o644); err != nil {
		t.Fatalf("write legacy index: %v", err)
	}

	index, err := loadVideoSourceIndex()
	if err != nil {
		t.Fatalf("load migrated index: %v", err)
	}
	got := videoIDsForIndexedSource(index, "https://www.youtube.com/@example/videos?si=share")
	if len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Fatalf("migrated ids=%v want [a b]", got)
	}
}

func TestDirectVideoURLCandidatesFromInfo(t *testing.T) {
	info := []byte(`{
		"url": "https://cdn.example.com/current.mp4",
		"ext": "mp4",
		"format_id": "h264-1200k",
		"formats": [
			{"url":"https://cdn.example.com/audio.m4a","ext":"m4a","format_id":"audio","filesize": 100},
			{"url":"https://cdn.example.com/video-low.mp4","ext":"mp4","format_id":"low","filesize": 1000},
			{"url":"https://cdn.example.com/playlist.m3u8","ext":"mp4","protocol":"m3u8_native","format_id":"hls","filesize": 999999},
			{"url":"https://cdn.example.com/video-high.mp4","ext":"mp4","format_id":"high","filesize": 2000}
		]
	}`)

	got := directVideoURLCandidatesFromInfo(info)
	if len(got) != 3 {
		t.Fatalf("direct candidates len=%d values=%v, want 3", len(got), got)
	}
	if got[0] != "https://cdn.example.com/current.mp4" {
		t.Fatalf("first candidate=%q, want selected top-level url", got[0])
	}
	for _, value := range got {
		if value == "https://cdn.example.com/playlist.m3u8" || value == "https://cdn.example.com/audio.m4a" {
			t.Fatalf("unexpected non-file video candidate %q in %v", value, got)
		}
	}
}

func TestPlaylistEntryRecencySortsNewerFirst(t *testing.T) {
	entries := []playlistVideoEntry{
		{ID: "old", UploadDate: "20200101", Index: 2},
		{ID: "newer", Timestamp: 1_700_000_000, Index: 1},
		{ID: "newest", ReleaseTS: 1_800_000_000, Index: 0},
		{ID: "no-date-a", Index: 3},
		{ID: "no-date-b", Index: 4},
	}

	sort.SliceStable(entries, func(i, j int) bool {
		return playlistEntryRecency(entries[i]) > playlistEntryRecency(entries[j])
	})

	got := []string{entries[0].ID, entries[1].ID, entries[2].ID, entries[3].ID, entries[4].ID}
	want := []string{"newest", "newer", "old", "no-date-a", "no-date-b"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("sorted ids = %v, want %v", got, want)
		}
	}
}

func TestFilterRecentPlaylistEntriesUsesRecentWindow(t *testing.T) {
	now := time.Now()
	entries := []playlistVideoEntry{
		{ID: "new", Timestamp: now.Add(-24 * time.Hour).Unix(), Index: 0},
		{ID: "old", Timestamp: now.AddDate(0, 0, -30).Unix(), Index: 1},
	}

	got := filterRecentPlaylistEntries(entries, 7)
	if len(got) != 1 || got[0].ID != "new" {
		t.Fatalf("filtered entries = %#v, want only new", got)
	}
}

func TestFilterRecentPlaylistEntriesUsesHydratedMetadataForUnknownDates(t *testing.T) {
	originalRuntimeDir := runtimeDir
	originalYoutubeMediaDir := youtubeMediaDir
	t.Cleanup(func() {
		runtimeDir = originalRuntimeDir
		youtubeMediaDir = originalYoutubeMediaDir
	})

	tempDir := t.TempDir()
	runtimeDir = tempDir
	youtubeMediaDir = filepath.Join(tempDir, "youtube")

	writeFilteredVideoInfo(t, "old", "https://example.com/old", "https://cdn.example.com/old.mp4")
	if err := os.WriteFile(filepath.Join(youtubeMediaDir, "old", "old.info.json"), []byte(`{"id":"old","title":"old","upload_date":"20260620","url":"https://cdn.example.com/old.mp4","ext":"mp4"}`), 0o644); err != nil {
		t.Fatalf("rewrite info: %v", err)
	}

	got := filterRecentPlaylistEntries([]playlistVideoEntry{
		{ID: "old", Index: 0},
		{ID: "new", Index: 1},
	}, 1)
	if len(got) != 1 || got[0].ID != "new" {
		t.Fatalf("filtered entries = %#v, want unresolved new only", got)
	}
}

func TestIncompletePlaylistScanDetection(t *testing.T) {
	if !isIncompletePlaylistScan(795, 101) {
		t.Fatalf("795 reported and 101 enumerated should be incomplete")
	}
	if isIncompletePlaylistScan(101, 101) {
		t.Fatalf("matching reported and enumerated entries should be complete")
	}
	if isIncompletePlaylistScan(0, 101) {
		t.Fatalf("missing reported count should not be treated as incomplete")
	}
}

func TestShouldAcceptNearCompletePlaylistScan(t *testing.T) {
	if !shouldAcceptNearCompletePlaylistScan(795, 788) {
		t.Fatalf("expected 788/795 to be accepted as near-complete")
	}
	if shouldAcceptNearCompletePlaylistScan(795, 700) {
		t.Fatalf("700/795 should not be accepted as near-complete")
	}
}

func TestAppendUniquePlaylistEntries(t *testing.T) {
	entries := []playlistVideoEntry{
		{ID: "a", Index: 0},
		{ID: "b", Index: 1},
	}
	seen := playlistEntryKeySet(entries)
	added := appendUniquePlaylistEntries(&entries, seen, []playlistVideoEntry{
		{ID: "b", Index: 1},
		{ID: "c", Index: 2},
		{WebpageURL: "https://example.com/d", Index: 3},
		{},
	})
	if added != 2 {
		t.Fatalf("added=%d want 2 entries=%#v", added, entries)
	}
	if len(entries) != 4 {
		t.Fatalf("len(entries)=%d want 4 entries=%#v", len(entries), entries)
	}
	if entries[2].ID != "c" || entries[3].WebpageURL == "" {
		t.Fatalf("unexpected merged entries=%#v", entries)
	}
}

func TestPlaylistFallbackChannelURLs(t *testing.T) {
	got := playlistFallbackChannelURLs(
		"https://www.youtube.com/channel/UC123?si=share",
		"https://www.youtube.com/@ferumi",
	)
	want := []string{
		"https://www.youtube.com/@ferumi/videos",
		"https://www.youtube.com/channel/UC123/videos",
	}
	if len(got) != len(want) {
		t.Fatalf("fallback urls=%v want=%v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("fallback urls=%v want=%v", got, want)
		}
	}
}

func TestNormalizeVideoListURLForEnumeration(t *testing.T) {
	got := normalizeVideoListURLForEnumeration("https://youtube.com/@lingdujieshuo?si=share")
	want := "https://youtube.com/@lingdujieshuo/videos"
	if got != want {
		t.Fatalf("normalized channel url=%q want %q", got, want)
	}

	playlist := "https://youtube.com/playlist?list=PL123&si=share"
	if got := normalizeVideoListURLForEnumeration(playlist); got != playlist {
		t.Fatalf("playlist url should keep query: got=%q want=%q", got, playlist)
	}
}

func TestCanonicalPlaylistEntryVideoURLRejectsChannelContainer(t *testing.T) {
	channel := playlistVideoEntry{
		ID:         "UCvijahEyGtvMpmMHBu4FS2w",
		WebpageURL: "https://www.youtube.com/@lingdujieshuo/videos",
		URL:        "https://www.youtube.com/@lingdujieshuo/videos",
	}
	if got := canonicalPlaylistEntryVideoURL(channel); got != "" {
		t.Fatalf("channel container should not be treated as video: %q", got)
	}

	video := playlistVideoEntry{ID: "7OmzmRlJdv8"}
	if got := canonicalPlaylistEntryVideoURL(video); got != "https://www.youtube.com/watch?v=7OmzmRlJdv8" {
		t.Fatalf("video id canonical url=%q", got)
	}
}

func TestFullSyncCompletionTracksConfiguredURLs(t *testing.T) {
	url := "https://www.youtube.com/@channel"
	config := videoURLConfig{
		URLs:                []string{url},
		FullSyncCompletedAt: map[string]string{},
	}
	if isVideoURLFullSyncCompleted(config, url) {
		t.Fatalf("new URL should require first full sync")
	}
	config.FullSyncCompletedAt[url] = "2026-06-23T10:00:00Z"
	if !isVideoURLFullSyncCompleted(config, url) {
		t.Fatalf("completed URL should not require first full sync")
	}
}

func TestRetainFullSyncCompletionRemovesDeletedURLs(t *testing.T) {
	kept := "https://www.youtube.com/@kept"
	removed := "https://www.youtube.com/@removed"
	got := retainFullSyncCompletion(
		map[string]string{
			kept:    "2026-06-23T10:00:00Z",
			removed: "2026-06-23T11:00:00Z",
		},
		[]string{kept},
	)
	if len(got) != 1 || got[kept] == "" {
		t.Fatalf("completion map = %#v, want only kept URL", got)
	}
	if got[removed] != "" {
		t.Fatalf("removed URL completion should not be retained: %#v", got)
	}
}

func TestOrderVideoURLsForSyncPrioritizesSourcesWithoutMetadata(t *testing.T) {
	originalRuntimeDir := runtimeDir
	originalYoutubeMediaDir := youtubeMediaDir
	originalHostedDir := youtubeHostedMediaDir
	t.Cleanup(func() {
		runtimeDir = originalRuntimeDir
		youtubeMediaDir = originalYoutubeMediaDir
		youtubeHostedMediaDir = originalHostedDir
	})

	tempDir := t.TempDir()
	runtimeDir = tempDir
	youtubeMediaDir = filepath.Join(tempDir, "youtube")
	youtubeHostedMediaDir = filepath.Join(tempDir, "hosted")

	existing := "https://youtube.com/@existing"
	fresh := "https://youtube.com/@fresh"
	if err := saveVideoSourceIndex(videoSourceIndex{
		Sources: map[string][]string{
			existing: {"existing-video"},
		},
	}); err != nil {
		t.Fatalf("save source index: %v", err)
	}

	got := orderVideoURLsForSync([]string{existing, fresh})
	if len(got) != 2 || got[0] != fresh || got[1] != existing {
		t.Fatalf("ordered urls=%v, want fresh URL first", got)
	}
}

func TestFilterRecentPlaylistEntriesFallsBackToWindowWhenNoDates(t *testing.T) {
	entries := []playlistVideoEntry{
		{ID: "a", Index: 0},
		{ID: "b", Index: 1},
		{ID: "c", Index: 2},
	}

	got := filterRecentPlaylistEntries(entries, 7)
	if len(got) != len(entries) {
		t.Fatalf("filtered entries len=%d, want %d", len(got), len(entries))
	}
}

func TestFilterNewPlaylistEntriesSkipsBaselineOnly(t *testing.T) {
	entries := []playlistVideoEntry{
		{ID: "old-a", Index: 0},
		{ID: "old-b", Index: 1},
	}

	got := filterNewPlaylistEntries(entries, map[string]bool{}, time.Now(), false, false)
	if len(got) != 0 {
		t.Fatalf("baseline entries len=%d want 0: %#v", len(got), got)
	}
}

func TestFilterNewPlaylistEntriesKeepsLatestWhenSourceIsEmpty(t *testing.T) {
	now := time.Now()
	entries := []playlistVideoEntry{
		{ID: "latest", Timestamp: now.Unix(), Index: 0},
		{ID: "older", Timestamp: now.Add(-time.Hour).Unix(), Index: 1},
	}

	got := filterNewPlaylistEntries(entries, map[string]bool{"latest": true, "older": true}, now, true, true)
	if len(got) != 1 || got[0].ID != "latest" {
		t.Fatalf("kept latest entries = %#v, want latest only", got)
	}
}

func TestFilterNewPlaylistEntriesUsesLastSyncAndKnownIDs(t *testing.T) {
	lastSync := time.Now().Add(-2 * time.Hour)
	entries := []playlistVideoEntry{
		{ID: "known-new", Timestamp: lastSync.Add(time.Hour).Unix(), Index: 0},
		{ID: "new-after-sync", Timestamp: lastSync.Add(time.Hour).Unix(), Index: 1},
		{ID: "old-before-sync", Timestamp: lastSync.Add(-time.Hour).Unix(), Index: 2},
		{ID: "unknown-date", Index: 3},
	}

	got := filterNewPlaylistEntries(entries, map[string]bool{"known-new": true}, lastSync, true, false)
	gotIDs := []string{}
	for _, entry := range got {
		gotIDs = append(gotIDs, entry.ID)
	}
	want := []string{"new-after-sync", "unknown-date"}
	if !reflect.DeepEqual(gotIDs, want) {
		t.Fatalf("new entry ids=%v want %v", gotIDs, want)
	}
}

func TestListDownloadedVideosReturnsAllDownloadedItems(t *testing.T) {
	originalRuntimeDir := runtimeDir
	originalYoutubeMediaDir := youtubeMediaDir
	originalHostedDir := youtubeHostedMediaDir
	t.Cleanup(func() {
		runtimeDir = originalRuntimeDir
		youtubeMediaDir = originalYoutubeMediaDir
		youtubeHostedMediaDir = originalHostedDir
	})

	tempDir := t.TempDir()
	runtimeDir = tempDir
	youtubeMediaDir = filepath.Join(tempDir, "youtube")
	youtubeHostedMediaDir = filepath.Join(tempDir, "hosted")

	writeFilteredVideoInfo(t, "keep", "https://example.com/keep", "https://cdn.example.com/keep.mp4")
	writeFilteredVideoInfo(t, "drop", "https://example.com/drop", "https://cdn.example.com/drop.mp4")

	req := httptest.NewRequest("GET", "http://example.com/api/videos", nil)
	videos, err := listDownloadedVideos(req)
	if err != nil {
		t.Fatalf("list videos: %v", err)
	}
	if len(videos) != 2 {
		t.Fatalf("videos len=%d want 2", len(videos))
	}
}

func TestVideoInfoSortKeyPrefersPublishedAt(t *testing.T) {
	if got := videoInfoSortKey(videoInfo{PublishedAt: "2026-06-23T09:00:00Z", UpdatedAt: "2026-06-22T09:00:00Z"}); got == 0 {
		t.Fatalf("expected publishedAt sort key to be used")
	}
	left := videoInfoSortKey(videoInfo{PublishedAt: "2026-06-22T09:00:00Z", UpdatedAt: "2026-06-24T09:00:00Z"})
	right := videoInfoSortKey(videoInfo{PublishedAt: "2026-06-23T09:00:00Z", UpdatedAt: "2026-06-22T09:00:00Z"})
	if left >= right {
		t.Fatalf("publishedAt should sort before updatedAt: left=%d right=%d", left, right)
	}
}

func TestFilterVideosUpdatedSince(t *testing.T) {
	since := time.Date(2026, 6, 23, 9, 30, 0, 0, time.UTC)
	videos := []videoInfo{
		{ID: "old", UpdatedAt: "2026-06-23T09:00:00Z"},
		{ID: "new", UpdatedAt: "2026-06-23T10:00:00Z"},
	}
	got := filterVideosUpdatedSince(videos, since)
	if len(got) != 1 || got[0].ID != "new" {
		t.Fatalf("filtered videos = %#v, want only new", got)
	}
}

func TestHandleVideoDownloadRequestPreservesExistingRecentDaysWhenMissing(t *testing.T) {
	originalRuntimeDir := runtimeDir
	originalHostedDir := youtubeHostedMediaDir
	t.Cleanup(func() {
		runtimeDir = originalRuntimeDir
		youtubeHostedMediaDir = originalHostedDir
	})

	tempDir := t.TempDir()
	runtimeDir = tempDir
	youtubeHostedMediaDir = filepath.Join(tempDir, "hosted")
	if err := saveVideoURLConfig(videoURLConfig{
		URLs:       []string{"https://youtube.com/@ferumi"},
		RecentDays: 3650,
	}); err != nil {
		t.Fatalf("save config: %v", err)
	}

	body, err := json.Marshal(map[string]any{
		"urls": []string{"https://youtube.com/@ferumi"},
		"metadataLimits": map[string]int{
			"https://youtube.com/@ferumi": 1,
		},
	})
	if err != nil {
		t.Fatalf("marshal body: %v", err)
	}
	req := httptest.NewRequest("POST", "http://example.com/api/videos/download", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	handleVideoDownloadRequest(rec, req)
	if rec.Code != 202 {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}

	cfg, err := loadVideoURLConfig()
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if cfg.RecentDays != 3650 {
		t.Fatalf("recentDays=%d want 3650", cfg.RecentDays)
	}
}

func TestHandleVideoDownloadRequestKeepsBuiltInSourcesForEmptySubmit(t *testing.T) {
	originalRuntimeDir := runtimeDir
	originalHostedDir := youtubeHostedMediaDir
	t.Cleanup(func() {
		runtimeDir = originalRuntimeDir
		youtubeHostedMediaDir = originalHostedDir
	})

	tempDir := t.TempDir()
	runtimeDir = tempDir
	youtubeHostedMediaDir = filepath.Join(tempDir, "hosted")

	body, err := json.Marshal(map[string]any{
		"urls":       []string{},
		"recentDays": 1,
	})
	if err != nil {
		t.Fatalf("marshal body: %v", err)
	}
	req := httptest.NewRequest("POST", "http://example.com/api/videos/download", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	handleVideoDownloadRequest(rec, req)
	if rec.Code != 202 {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}

	cfg, err := loadVideoURLConfig()
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if len(cfg.URLs) != 1 || cfg.URLs[0] != "https://youtube.com/@lexfridman" {
		t.Fatalf("urls=%v want only built-in lex source", cfg.URLs)
	}
}

func TestDirectVideoURLExpiry(t *testing.T) {
	got := directVideoURLExpiry("https://rr.example.com/video.mp4?expire=1782202999&x=1")
	if got.IsZero() {
		t.Fatalf("expected expire query to parse")
	}
	if got.Unix() != 1782202999 {
		t.Fatalf("expiry unix=%d want 1782202999", got.Unix())
	}
	if !directVideoURLExpiry("https://rr.example.com/video.mp4").IsZero() {
		t.Fatalf("url without expire should not have expiry")
	}
}

func TestYtDlpMetadataHydrateConcurrencyDefaultAndClamp(t *testing.T) {
	original := os.Getenv("FOCUSLEARNING_YTDLP_METADATA_CONCURRENCY")
	t.Cleanup(func() {
		if original == "" {
			_ = os.Unsetenv("FOCUSLEARNING_YTDLP_METADATA_CONCURRENCY")
			return
		}
		_ = os.Setenv("FOCUSLEARNING_YTDLP_METADATA_CONCURRENCY", original)
	})

	_ = os.Unsetenv("FOCUSLEARNING_YTDLP_METADATA_CONCURRENCY")
	if got := ytDlpMetadataHydrateConcurrency(); got != 1 {
		t.Fatalf("default concurrency=%d want 1", got)
	}

	if err := os.Setenv("FOCUSLEARNING_YTDLP_METADATA_CONCURRENCY", "16"); err != nil {
		t.Fatalf("set env: %v", err)
	}
	if got := ytDlpMetadataHydrateConcurrency(); got != 8 {
		t.Fatalf("clamped concurrency=%d want 8", got)
	}

	if err := os.Setenv("FOCUSLEARNING_YTDLP_METADATA_CONCURRENCY", "2"); err != nil {
		t.Fatalf("set env: %v", err)
	}
	if got := ytDlpMetadataHydrateConcurrency(); got != 2 {
		t.Fatalf("configured concurrency=%d want 2", got)
	}
}

func TestYtDlpPlaylistScanTimeoutDefaultAndOverride(t *testing.T) {
	original := os.Getenv("FOCUSLEARNING_YTDLP_PLAYLIST_TIMEOUT")
	t.Cleanup(func() {
		if original == "" {
			_ = os.Unsetenv("FOCUSLEARNING_YTDLP_PLAYLIST_TIMEOUT")
			return
		}
		_ = os.Setenv("FOCUSLEARNING_YTDLP_PLAYLIST_TIMEOUT", original)
	})

	_ = os.Unsetenv("FOCUSLEARNING_YTDLP_PLAYLIST_TIMEOUT")
	if got := ytDlpPlaylistScanTimeout(); got != 90*time.Second {
		t.Fatalf("default playlist timeout=%s want 90s", got)
	}
	if err := os.Setenv("FOCUSLEARNING_YTDLP_PLAYLIST_TIMEOUT", "2m"); err != nil {
		t.Fatalf("set env: %v", err)
	}
	if got := ytDlpPlaylistScanTimeout(); got != 2*time.Minute {
		t.Fatalf("configured playlist timeout=%s want 2m", got)
	}
}

func TestPlaylistRefreshScanWindowDefaultsToLatestOnly(t *testing.T) {
	if got := playlistRefreshScanWindow(0); got != 1 {
		t.Fatalf("default refresh scan window=%d want 1", got)
	}
	if got := playlistRefreshScanWindow(3); got != 3 {
		t.Fatalf("configured refresh scan window=%d want 3", got)
	}
}

func TestYtDlpPlaylistScanConcurrencyDefaultAndClamp(t *testing.T) {
	original := os.Getenv("FOCUSLEARNING_YTDLP_SCAN_CONCURRENCY")
	t.Cleanup(func() {
		if original == "" {
			_ = os.Unsetenv("FOCUSLEARNING_YTDLP_SCAN_CONCURRENCY")
			return
		}
		_ = os.Setenv("FOCUSLEARNING_YTDLP_SCAN_CONCURRENCY", original)
	})

	_ = os.Unsetenv("FOCUSLEARNING_YTDLP_SCAN_CONCURRENCY")
	if got := ytDlpPlaylistScanConcurrency(); got != 4 {
		t.Fatalf("default playlist scan concurrency=%d want 4", got)
	}

	if err := os.Setenv("FOCUSLEARNING_YTDLP_SCAN_CONCURRENCY", "16"); err != nil {
		t.Fatalf("set env: %v", err)
	}
	if got := ytDlpPlaylistScanConcurrency(); got != 8 {
		t.Fatalf("clamped playlist scan concurrency=%d want 8", got)
	}

	if err := os.Setenv("FOCUSLEARNING_YTDLP_SCAN_CONCURRENCY", "2"); err != nil {
		t.Fatalf("set env: %v", err)
	}
	if got := ytDlpPlaylistScanConcurrency(); got != 2 {
		t.Fatalf("configured playlist scan concurrency=%d want 2", got)
	}
}

func TestHasHydratedVideoMetadata(t *testing.T) {
	originalRuntimeDir := runtimeDir
	originalYoutubeMediaDir := youtubeMediaDir
	originalHostedDir := youtubeHostedMediaDir
	t.Cleanup(func() {
		runtimeDir = originalRuntimeDir
		youtubeMediaDir = originalYoutubeMediaDir
		youtubeHostedMediaDir = originalHostedDir
	})

	tempDir := t.TempDir()
	runtimeDir = tempDir
	youtubeMediaDir = filepath.Join(tempDir, "youtube")
	youtubeHostedMediaDir = filepath.Join(tempDir, "hosted")

	writeFilteredVideoInfo(t, "keep", "https://example.com/keep", "https://cdn.example.com/keep.mp4")
	if !hasHydratedVideoMetadata("keep") {
		t.Fatalf("expected keep to be treated as hydrated")
	}
	if hasHydratedVideoMetadata("missing") {
		t.Fatalf("missing id should not be treated as hydrated")
	}
}

func TestIsVideoDownloadedInDBRequiresReadyResources(t *testing.T) {
	originalRuntimeDir := runtimeDir
	originalYoutubeMediaDir := youtubeMediaDir
	originalHostedDir := youtubeHostedMediaDir
	t.Cleanup(func() {
		runtimeDir = originalRuntimeDir
		youtubeMediaDir = originalYoutubeMediaDir
		youtubeHostedMediaDir = originalHostedDir
	})

	tempDir := t.TempDir()
	runtimeDir = tempDir
	youtubeMediaDir = filepath.Join(tempDir, "youtube")
	youtubeHostedMediaDir = filepath.Join(tempDir, "hosted")

	writeFilteredVideoInfo(t, "ready", "https://example.com/ready", "https://cdn.example.com/ready.mp4")
	got, err := isVideoDownloadedInDB("ready")
	if err != nil {
		t.Fatalf("check ready row: %v", err)
	}
	if !got {
		t.Fatalf("ready row should be treated as downloaded")
	}

	writeFilteredVideoInfo(t, "missing-subtitle", "https://example.com/missing-subtitle", "https://cdn.example.com/missing-subtitle.mp4")
	writeFilteredVideoInfo(t, "subtitle-missing", "https://example.com/subtitle-missing", "https://cdn.example.com/subtitle-missing.mp4")
	writeFilteredVideoInfo(t, "deleted", "https://example.com/deleted", "https://cdn.example.com/deleted.mp4")
	db, err := openVideoSourceDB()
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()
	if _, err := db.Exec(`UPDATE videos SET has_subtitle = 0 WHERE video_id = 'missing-subtitle'`); err != nil {
		t.Fatalf("mark missing subtitle: %v", err)
	}
	if _, err := db.Exec(`UPDATE videos SET ready_state = 'subtitle_missing' WHERE video_id = 'subtitle-missing'`); err != nil {
		t.Fatalf("mark subtitle missing: %v", err)
	}
	if _, err := db.Exec(`UPDATE videos SET deleted_at = ? WHERE video_id = 'deleted'`, time.Now().Format(time.RFC3339)); err != nil {
		t.Fatalf("mark deleted: %v", err)
	}

	for _, id := range []string{"missing-subtitle", "subtitle-missing", "deleted", "missing"} {
		got, err := isVideoDownloadedInDB(id)
		if err != nil {
			t.Fatalf("check %s: %v", id, err)
		}
		if got {
			t.Fatalf("%s should not be treated as downloaded", id)
		}
	}
}

func TestFilterPlaylistEntriesNeedingDatabaseRefreshUsesServerDB(t *testing.T) {
	originalRuntimeDir := runtimeDir
	originalYoutubeMediaDir := youtubeMediaDir
	originalHostedDir := youtubeHostedMediaDir
	t.Cleanup(func() {
		runtimeDir = originalRuntimeDir
		youtubeMediaDir = originalYoutubeMediaDir
		youtubeHostedMediaDir = originalHostedDir
	})

	tempDir := t.TempDir()
	runtimeDir = tempDir
	youtubeMediaDir = filepath.Join(tempDir, "youtube")
	youtubeHostedMediaDir = filepath.Join(tempDir, "hosted")

	writeFilteredVideoInfo(t, "ready", "https://youtube.com/watch?v=ready", "https://cdn.example.com/ready.mp4")
	writeFilteredVideoInfo(t, "missing-subtitle", "https://youtube.com/watch?v=missing-subtitle", "https://cdn.example.com/missing-subtitle.mp4")
	writeFilteredVideoInfo(t, "deleted", "https://youtube.com/watch?v=deleted", "https://cdn.example.com/deleted.mp4")
	db, err := openVideoSourceDB()
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()
	if _, err := db.Exec(`UPDATE videos SET has_subtitle = 0 WHERE video_id = 'missing-subtitle'`); err != nil {
		t.Fatalf("mark missing subtitle: %v", err)
	}
	if _, err := db.Exec(`UPDATE videos SET deleted_at = ? WHERE video_id = 'deleted'`, time.Now().Format(time.RFC3339)); err != nil {
		t.Fatalf("mark deleted: %v", err)
	}

	filtered := filterPlaylistEntriesNeedingDatabaseRefresh("https://youtube.com/@example/videos", []playlistVideoEntry{
		{ID: "ready", URL: "https://www.youtube.com/watch?v=ready"},
		{ID: "missing-subtitle", URL: "https://www.youtube.com/watch?v=missing-subtitle"},
		{ID: "deleted", URL: "https://www.youtube.com/watch?v=deleted"},
		{ID: "absent", URL: "https://www.youtube.com/watch?v=absent"},
	})

	if filtered.dbReadySkipped != 1 {
		t.Fatalf("dbReadySkipped=%d want 1", filtered.dbReadySkipped)
	}
	if filtered.dbMissingIncomplete != 3 {
		t.Fatalf("dbMissingIncomplete=%d want 3", filtered.dbMissingIncomplete)
	}
	gotIDs := make([]string, 0, len(filtered.entries))
	for _, entry := range filtered.entries {
		gotIDs = append(gotIDs, entry.ID)
	}
	wantIDs := []string{"missing-subtitle", "deleted", "absent"}
	if !reflect.DeepEqual(gotIDs, wantIDs) {
		t.Fatalf("filtered ids=%v want %v", gotIDs, wantIDs)
	}
}

func TestPlaylistEntriesForDatabaseRefreshDefaultsToLatestOnly(t *testing.T) {
	entries := []playlistVideoEntry{
		{ID: "latest"},
		{ID: "older"},
		{ID: "oldest"},
	}
	got := playlistEntriesForDatabaseRefresh(entries, 0)
	if len(got) != 1 || got[0].ID != "latest" {
		t.Fatalf("default refresh entries=%v want latest only", got)
	}

	got = playlistEntriesForDatabaseRefresh(entries, 2)
	gotIDs := []string{}
	for _, entry := range got {
		gotIDs = append(gotIDs, entry.ID)
	}
	wantIDs := []string{"latest", "older"}
	if !reflect.DeepEqual(gotIDs, wantIDs) {
		t.Fatalf("limited refresh ids=%v want %v", gotIDs, wantIDs)
	}
}

func TestSupplementPlaylistEntriesFromSourceIndex(t *testing.T) {
	originalRuntimeDir := runtimeDir
	originalHostedDir := youtubeHostedMediaDir
	t.Cleanup(func() {
		runtimeDir = originalRuntimeDir
		youtubeHostedMediaDir = originalHostedDir
	})

	tempDir := t.TempDir()
	runtimeDir = tempDir
	youtubeHostedMediaDir = filepath.Join(tempDir, "hosted")
	sourceURL := "https://youtube.com/playlist?list=test"
	if err := saveVideoSourceIndex(videoSourceIndex{
		Sources: map[string][]string{
			sourceURL: {"a", "b", "c"},
		},
	}); err != nil {
		t.Fatalf("save source index: %v", err)
	}

	entries := []playlistVideoEntry{
		{ID: "a", WebpageURL: "https://www.youtube.com/watch?v=a", Index: 0},
	}
	got, added, indexedTotal := supplementPlaylistEntriesFromSourceIndex(sourceURL, entries)
	if added != 2 {
		t.Fatalf("added=%d want 2", added)
	}
	if indexedTotal != 3 {
		t.Fatalf("indexedTotal=%d want 3", indexedTotal)
	}
	if len(got) != 3 {
		t.Fatalf("len(got)=%d want 3 entries=%#v", len(got), got)
	}
	seen := map[string]bool{}
	for _, entry := range got {
		seen[entry.ID] = true
	}
	for _, id := range []string{"a", "b", "c"} {
		if !seen[id] {
			t.Fatalf("missing supplemented id %s in %#v", id, got)
		}
	}
}

func TestListDownloadedVideosPreservesDBVideoURL(t *testing.T) {
	originalRuntimeDir := runtimeDir
	originalYoutubeMediaDir := youtubeMediaDir
	originalHostedDir := youtubeHostedMediaDir
	originalPublicBaseURL := publicBaseURL
	originalLanBaseURL := lanBaseURL
	t.Cleanup(func() {
		runtimeDir = originalRuntimeDir
		youtubeMediaDir = originalYoutubeMediaDir
		youtubeHostedMediaDir = originalHostedDir
		publicBaseURL = originalPublicBaseURL
		lanBaseURL = originalLanBaseURL
	})

	tempDir := t.TempDir()
	runtimeDir = tempDir
	youtubeMediaDir = filepath.Join(tempDir, "youtube")
	youtubeHostedMediaDir = filepath.Join(tempDir, "hosted")
	publicBaseURL = "http://public.example.com"
	lanBaseURL = "http://192.168.1.2:8902"

	writeFilteredVideoInfo(t, "keep", "https://example.com/keep", "https://cdn.example.com/keep.mp4")
	writeHostedVideoFile(t, "keep", "keep.mp4")

	videos, err := listDownloadedVideos(nil)
	if err != nil {
		t.Fatalf("list videos: %v", err)
	}
	if len(videos) != 1 {
		t.Fatalf("videos len=%d want 1", len(videos))
	}
	got := videos[0]
	want := "https://cdn.example.com/keep.mp4"
	if got.VideoURL != want {
		t.Fatalf("videoUrl=%q want %q", got.VideoURL, want)
	}
	if len(got.VideoURLCandidates) != 0 {
		t.Fatalf("videoUrlCandidates=%v want no generated filesystem candidates", got.VideoURLCandidates)
	}
	if len(got.DirectVideoURLCandidates) != 0 {
		t.Fatalf("direct candidates=%v want no upstream direct urls exposed", got.DirectVideoURLCandidates)
	}
}

func TestHandleYouTubeMediaServesHostedVideoFile(t *testing.T) {
	originalHostedDir := youtubeHostedMediaDir
	originalYoutubeMediaDir := youtubeMediaDir
	t.Cleanup(func() {
		youtubeHostedMediaDir = originalHostedDir
		youtubeMediaDir = originalYoutubeMediaDir
	})

	tempDir := t.TempDir()
	youtubeMediaDir = filepath.Join(tempDir, "youtube")
	youtubeHostedMediaDir = filepath.Join(tempDir, "hosted")
	relative := "video/library/youtube/keep/keep.mp4"
	writeHostedVideoFile(t, filepath.ToSlash(filepath.Dir(relative)), filepath.Base(relative))

	req := httptest.NewRequest("GET", "http://example.com/media/video/"+relative, nil)
	rec := httptest.NewRecorder()
	handleYouTubeMedia(rec, req)
	if rec.Code != 200 {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if body := rec.Body.String(); body != "video-data" {
		t.Fatalf("body=%q want video-data", body)
	}
}

func TestHandleYouTubeMediaChunksLargeVideoWithoutRange(t *testing.T) {
	originalHostedDir := youtubeHostedMediaDir
	originalYoutubeMediaDir := youtubeMediaDir
	t.Cleanup(func() {
		youtubeHostedMediaDir = originalHostedDir
		youtubeMediaDir = originalYoutubeMediaDir
	})

	tempDir := t.TempDir()
	youtubeMediaDir = filepath.Join(tempDir, "youtube")
	youtubeHostedMediaDir = youtubeMediaDir
	relative := "video/library/youtube/large/large.mkv"
	videoPath := filepath.Join(youtubeMediaDir, filepath.FromSlash(relative))
	if err := os.MkdirAll(filepath.Dir(videoPath), 0o755); err != nil {
		t.Fatalf("mkdir video dir: %v", err)
	}
	size := youtubeMediaLargeFileThresholdBytes + 1024
	if err := os.WriteFile(videoPath, []byte{1, 2, 3, 4}, 0o644); err != nil {
		t.Fatalf("write video: %v", err)
	}
	if err := os.Truncate(videoPath, size); err != nil {
		t.Fatalf("truncate video: %v", err)
	}

	req := httptest.NewRequest("GET", "http://example.com/media/video/"+relative, nil)
	rec := httptest.NewRecorder()
	handleYouTubeMedia(rec, req)
	if rec.Code != 206 {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if got, want := rec.Header().Get("Content-Range"), "bytes 0-4194303/16778240"; got != want {
		t.Fatalf("content-range=%q want %q", got, want)
	}
	if got, want := rec.Body.Len(), int(youtubeMediaStreamChunkBytes); got != want {
		t.Fatalf("body len=%d want %d", got, want)
	}
}

func TestHandleYouTubeMediaClampsOpenEndedRangeForLargeVideo(t *testing.T) {
	originalHostedDir := youtubeHostedMediaDir
	originalYoutubeMediaDir := youtubeMediaDir
	t.Cleanup(func() {
		youtubeHostedMediaDir = originalHostedDir
		youtubeMediaDir = originalYoutubeMediaDir
	})

	tempDir := t.TempDir()
	youtubeMediaDir = filepath.Join(tempDir, "youtube")
	youtubeHostedMediaDir = youtubeMediaDir
	relative := "video/library/youtube/large/large.mp4"
	videoPath := filepath.Join(youtubeMediaDir, filepath.FromSlash(relative))
	if err := os.MkdirAll(filepath.Dir(videoPath), 0o755); err != nil {
		t.Fatalf("mkdir video dir: %v", err)
	}
	size := youtubeMediaLargeFileThresholdBytes + youtubeMediaStreamChunkBytes
	if err := os.WriteFile(videoPath, []byte{1, 2, 3, 4}, 0o644); err != nil {
		t.Fatalf("write video: %v", err)
	}
	if err := os.Truncate(videoPath, size); err != nil {
		t.Fatalf("truncate video: %v", err)
	}

	req := httptest.NewRequest("GET", "http://example.com/media/video/"+relative, nil)
	req.Header.Set("Range", "bytes=11260-")
	rec := httptest.NewRecorder()
	handleYouTubeMedia(rec, req)
	if rec.Code != 206 {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if got, want := rec.Header().Get("Content-Range"), "bytes 11260-4205563/20971520"; got != want {
		t.Fatalf("content-range=%q want %q", got, want)
	}
	if got, want := rec.Body.Len(), int(youtubeMediaStreamChunkBytes); got != want {
		t.Fatalf("body len=%d want %d", got, want)
	}
}

func TestListDownloadedVideosSupportsNestedSourceDirectories(t *testing.T) {
	originalYoutubeMediaDir := youtubeMediaDir
	originalHostedDir := youtubeHostedMediaDir
	originalRuntimeDir := runtimeDir
	originalLanBaseURL := lanBaseURL
	t.Cleanup(func() {
		youtubeMediaDir = originalYoutubeMediaDir
		youtubeHostedMediaDir = originalHostedDir
		runtimeDir = originalRuntimeDir
		lanBaseURL = originalLanBaseURL
	})

	tempDir := t.TempDir()
	runtimeDir = tempDir
	youtubeMediaDir = filepath.Join(tempDir, "youtube")
	youtubeHostedMediaDir = youtubeMediaDir
	lanBaseURL = "http://192.168.1.2:8902"

	nestedDir := filepath.Join(youtubeMediaDir, "youtube-com-example-12345678", "keep")
	if err := os.MkdirAll(nestedDir, 0o755); err != nil {
		t.Fatalf("mkdir nested dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(nestedDir, "keep.mp4"), []byte("video-data"), 0o644); err != nil {
		t.Fatalf("write video: %v", err)
	}
	relative, err := relativeMediaPath(nestedDir)
	if err != nil {
		t.Fatalf("relative media path: %v", err)
	}
	info := videoInfo{
		ID:             "keep",
		Title:          "keep",
		SourceURL:      "https://example.com/keep",
		VideoURL:       "https://cdn.example.com/keep.mp4",
		ThumbnailURL:   "https://cdn.example.com/keep.jpg",
		Subtitles:      []subtitleInfo{testSubtitleInfo("https://cdn.example.com/keep.en.srt")},
		UpdatedAt:      "2026-06-20T00:00:00Z",
		DownloadedAt:   "2026-06-20T00:00:00Z",
		SourceTitle:    "Example",
		SourceLanguage: "en",
	}
	if err := upsertVideoInfoRecord(info, relative, []string{"https://example.com/keep"}, "ready"); err != nil {
		t.Fatalf("upsert video info: %v", err)
	}

	videos, err := listDownloadedVideos(nil)
	if err != nil {
		t.Fatalf("list videos: %v", err)
	}
	if len(videos) != 1 {
		t.Fatalf("videos len=%d want 1", len(videos))
	}
	want := "https://cdn.example.com/keep.mp4"
	if videos[0].VideoURL != want {
		t.Fatalf("videoUrl=%q want %q", videos[0].VideoURL, want)
	}
}

func TestListDownloadedVideosReturnsAllIndexedSourceItems(t *testing.T) {
	originalRuntimeDir := runtimeDir
	originalYoutubeMediaDir := youtubeMediaDir
	originalHostedDir := youtubeHostedMediaDir
	t.Cleanup(func() {
		runtimeDir = originalRuntimeDir
		youtubeMediaDir = originalYoutubeMediaDir
		youtubeHostedMediaDir = originalHostedDir
	})

	tempDir := t.TempDir()
	runtimeDir = tempDir
	youtubeMediaDir = filepath.Join(tempDir, "youtube")
	youtubeHostedMediaDir = youtubeMediaDir

	sourceURL := "https://youtube.com/@example/videos"
	writeBucketVideoInfo(t, sourceURL, "old", "20260601")
	writeBucketVideoInfo(t, sourceURL, "latest", "20260620")
	if err := saveVideoSourceIndex(videoSourceIndex{
		Sources: map[string][]string{sourceURL: {"old", "latest"}},
	}); err != nil {
		t.Fatalf("save index: %v", err)
	}

	videos, err := listDownloadedVideos(nil)
	if err != nil {
		t.Fatalf("list videos: %v", err)
	}
	if len(videos) != 2 {
		t.Fatalf("videos=%#v want both source videos", videos)
	}
	gotIDs := []string{videos[0].ID, videos[1].ID}
	wantIDs := []string{"latest", "old"}
	if !reflect.DeepEqual(gotIDs, wantIDs) {
		t.Fatalf("video ids=%v want %v", gotIDs, wantIDs)
	}
}

func TestVideoInfoFromDirForEventDelaysYouTubeSubscriptionUntilResourcesReady(t *testing.T) {
	originalRuntimeDir := runtimeDir
	originalYoutubeMediaDir := youtubeMediaDir
	originalHostedDir := youtubeHostedMediaDir
	t.Cleanup(func() {
		runtimeDir = originalRuntimeDir
		youtubeMediaDir = originalYoutubeMediaDir
		youtubeHostedMediaDir = originalHostedDir
	})

	tempDir := t.TempDir()
	runtimeDir = tempDir
	youtubeMediaDir = filepath.Join(tempDir, "youtube")
	youtubeHostedMediaDir = youtubeMediaDir

	sourceURL := "https://youtube.com/@lingdujieshuo/videos"
	videoID := "A26xy-RyAfs"
	dir := videoStorageDirForSource(sourceURL, videoID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir video dir: %v", err)
	}
	info := `{"id":"` + videoID + `","title":"` + videoID + `","webpage_url":"https://www.youtube.com/watch?v=` + videoID + `","playlist_webpage_url":"` + sourceURL + `","url":"https://cdn.example.com/` + videoID + `.mp4","ext":"mp4"}`
	if err := os.WriteFile(filepath.Join(dir, videoID+".info.json"), []byte(info), 0o644); err != nil {
		t.Fatalf("write info: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, videoID+".mp4"), []byte("video"), 0o644); err != nil {
		t.Fatalf("write video: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, videoID+".jpg"), []byte("thumb"), 0o644); err != nil {
		t.Fatalf("write thumbnail: %v", err)
	}
	relative, err := relativeMediaPath(dir)
	if err != nil {
		t.Fatalf("relative media path: %v", err)
	}
	infoRecord := videoInfo{
		ID:           videoID,
		Title:        videoID,
		SourceURL:    sourceURL,
		VideoURL:     "/media/video/" + filepath.ToSlash(filepath.Join(relative, videoID+".mp4")),
		ThumbnailURL: "/media/video/" + filepath.ToSlash(filepath.Join(relative, videoID+".jpg")),
		UpdatedAt:    time.Now().Format(time.RFC3339),
		DownloadedAt: time.Now().Format(time.RFC3339),
	}
	if err := upsertVideoInfoRecord(infoRecord, relative, []string{sourceURL}, "metadata_ready"); err != nil {
		t.Fatalf("upsert video info: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, videoID+".codex.zh-Hans.large-v3-turbo.raw.vtt"), []byte("WEBVTT\n\n00:00:00.000 --> 00:00:01.000\nraw\n"), 0o644); err != nil {
		t.Fatalf("write raw subtitle: %v", err)
	}

	if _, ok := videoInfoFromDirForEvent(videoID, dir, sourceURL); ok {
		t.Fatal("raw subtitle should not make video event publishable")
	}

	if err := os.WriteFile(filepath.Join(dir, videoID+".codex.zh-Hans.clean.vtt"), []byte("WEBVTT\n\n00:00:00.000 --> 00:00:01.000\nready\n"), 0o644); err != nil {
		t.Fatalf("write final subtitle: %v", err)
	}
	video, ok := videoInfoFromDirForEvent(videoID, dir, sourceURL)
	if !ok || video.ID != videoID {
		t.Fatalf("ready video=%#v ok=%v want %s", video, ok, videoID)
	}
}

func TestVideoInfoFromDirForEventUsesPlaylistMetadataWithoutDBInfo(t *testing.T) {
	originalRuntimeDir := runtimeDir
	originalYoutubeMediaDir := youtubeMediaDir
	originalHostedDir := youtubeHostedMediaDir
	t.Cleanup(func() {
		runtimeDir = originalRuntimeDir
		youtubeMediaDir = originalYoutubeMediaDir
		youtubeHostedMediaDir = originalHostedDir
	})

	tempDir := t.TempDir()
	runtimeDir = tempDir
	youtubeMediaDir = filepath.Join(tempDir, "youtube")
	youtubeHostedMediaDir = youtubeMediaDir

	sourceURL := "https://youtube.com/@example/videos"
	videoID := "abc123def45"
	if err := saveVideoURLConfig(videoURLConfig{
		URLs:              []string{sourceURL},
		RecentDays:        1,
		SubtitleLanguages: map[string]string{sourceURL: "en"},
	}); err != nil {
		t.Fatalf("save config: %v", err)
	}
	if err := saveVideoSourceProfile(sourceURL, videoSourceProfile{
		SourceURL: sourceURL,
		Title:     "Example Channel",
	}); err != nil {
		t.Fatalf("save source profile: %v", err)
	}

	dir := videoStorageDirForSource(sourceURL, videoID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir video dir: %v", err)
	}
	for name, body := range map[string]string{
		videoID + ".mp4":          "video",
		videoID + ".webp":         "thumb",
		videoID + ".en.clean.vtt": "WEBVTT\n\n00:00:00.000 --> 00:00:01.000\nready\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	entry := playlistVideoEntry{
		ID:         videoID,
		Title:      "Scanned Title",
		Uploader:   "Scanned Uploader",
		Duration:   12.4,
		UploadDate: "20260628",
		WebpageURL: "https://www.youtube.com/watch?v=" + videoID,
	}
	video, ok := videoInfoFromDirForEventWithFallback(videoID, dir, sourceURL, videoInfoFromPlaylistEntry(entry, sourceURL))
	if !ok {
		t.Fatalf("video should be ready without db/info metadata")
	}
	if video.Title != "Scanned Title" {
		t.Fatalf("title=%q want playlist metadata", video.Title)
	}
	if video.Uploader != "Scanned Uploader" {
		t.Fatalf("uploader=%q want playlist metadata", video.Uploader)
	}
	if video.Duration != 12 {
		t.Fatalf("duration=%d want rounded playlist duration", video.Duration)
	}
	if video.InfoURL != "" || len(video.InfoURLCandidates) != 0 {
		t.Fatalf("info resource should not be required or populated: %#v", video)
	}
	if len(video.VideoURLCandidates) == 0 || len(video.ThumbnailURLCandidates) == 0 || len(video.Subtitles) == 0 {
		t.Fatalf("video resources missing from ready info: %#v", video)
	}
}

func TestVideoInfoFromDirForEventEnrichesWeakPlaylistMetadataWithoutDBInfo(t *testing.T) {
	originalRuntimeDir := runtimeDir
	originalYoutubeMediaDir := youtubeMediaDir
	originalHostedDir := youtubeHostedMediaDir
	t.Cleanup(func() {
		runtimeDir = originalRuntimeDir
		youtubeMediaDir = originalYoutubeMediaDir
		youtubeHostedMediaDir = originalHostedDir
	})

	tempDir := t.TempDir()
	runtimeDir = tempDir
	youtubeMediaDir = filepath.Join(tempDir, "youtube")
	youtubeHostedMediaDir = youtubeMediaDir

	sourceURL := "https://youtube.com/@example/videos"
	videoID := "weakmeta123"
	installTestYtDlpMetadataScript(t, map[string]any{
		"id":          videoID,
		"title":       "Readable YouTube Title",
		"uploader":    "Readable Uploader",
		"channel":     "Readable Channel",
		"duration":    87.6,
		"upload_date": "20260627",
		"timestamp":   int64(1782518400),
		"description": "Readable description",
	})
	if err := saveVideoSourceProfile(sourceURL, videoSourceProfile{
		SourceURL: sourceURL,
		Title:     "Example Channel",
	}); err != nil {
		t.Fatalf("save source profile: %v", err)
	}

	dir := videoStorageDirForSource(sourceURL, videoID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir video dir: %v", err)
	}
	for name, body := range map[string]string{
		videoID + ".mp4":          "video",
		videoID + ".webp":         "thumb",
		videoID + ".en.clean.vtt": "WEBVTT\n\n00:00:00.000 --> 00:00:01.000\nready\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	entry := playlistVideoEntry{
		ID:         videoID,
		Title:      videoID,
		WebpageURL: "https://www.youtube.com/watch?v=" + videoID,
	}
	video, ok := videoInfoFromDirForEventWithFallback(videoID, dir, sourceURL, videoInfoFromPlaylistEntry(entry, sourceURL))
	if !ok {
		t.Fatalf("video should be ready without db/info metadata")
	}
	if video.Title != "Readable YouTube Title" {
		t.Fatalf("title=%q want enriched metadata title", video.Title)
	}
	if video.Uploader != "Readable Uploader" {
		t.Fatalf("uploader=%q want enriched metadata uploader", video.Uploader)
	}
	if video.Duration != 88 {
		t.Fatalf("duration=%d want rounded enriched duration", video.Duration)
	}
	if video.UploadDate != "20260627" || video.PublishedAt == "" {
		t.Fatalf("uploadDate=%q publishedAt=%q want enriched dates", video.UploadDate, video.PublishedAt)
	}
	if video.InfoURL != "" || len(video.InfoURLCandidates) != 0 {
		t.Fatalf("info resource should not be required or populated: %#v", video)
	}
}

func TestVideoInfoFromDirForEventRequiresLocalVideoForAListPublish(t *testing.T) {
	originalRuntimeDir := runtimeDir
	originalYoutubeMediaDir := youtubeMediaDir
	originalHostedDir := youtubeHostedMediaDir
	t.Cleanup(func() {
		runtimeDir = originalRuntimeDir
		youtubeMediaDir = originalYoutubeMediaDir
		youtubeHostedMediaDir = originalHostedDir
	})

	tempDir := t.TempDir()
	runtimeDir = tempDir
	youtubeMediaDir = filepath.Join(tempDir, "youtube")
	youtubeHostedMediaDir = youtubeMediaDir

	sourceURL := "https://youtube.com/@example/videos"
	videoID := "direct-only"
	dir := videoStorageDirForSource(sourceURL, videoID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir video dir: %v", err)
	}
	legacyVideoRelative := filepath.ToSlash(filepath.Join(videoYoutubeLibraryRootRelative, "orphan-source", videoID, videoID+".mp4"))
	relative, err := relativeMediaPath(dir)
	if err != nil {
		t.Fatalf("relative media path: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, videoID+".jpg"), []byte("thumb"), 0o644); err != nil {
		t.Fatalf("write thumbnail: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, videoID+".en.clean.vtt"), []byte("WEBVTT\n\n00:00:00.000 --> 00:00:01.000\nready\n"), 0o644); err != nil {
		t.Fatalf("write subtitle: %v", err)
	}
	infoRecord := videoInfo{
		ID:                       videoID,
		Title:                    videoID,
		SourceURL:                sourceURL,
		VideoURL:                 filepath.ToSlash(legacyVideoRelative),
		VideoURLCandidates:       []string{filepath.ToSlash(legacyVideoRelative), "https://temporary.example.invalid/" + videoID + ".mp4"},
		DirectVideoURLCandidates: []string{"https://temporary.example.invalid/" + videoID + ".mp4"},
		ThumbnailURL:             filepath.ToSlash(filepath.Join(relative, videoID+".jpg")),
		Subtitles:                []subtitleInfo{testSubtitleInfo(filepath.ToSlash(filepath.Join(relative, videoID+".en.clean.vtt")))},
		UpdatedAt:                time.Now().Format(time.RFC3339),
		DownloadedAt:             time.Now().Format(time.RFC3339),
	}
	if err := upsertVideoInfoRecord(infoRecord, legacyVideoRelative, []string{sourceURL}, "metadata_ready"); err != nil {
		t.Fatalf("upsert direct-only info: %v", err)
	}

	if video, ok := videoInfoFromDirForEvent(videoID, dir, sourceURL); ok {
		t.Fatalf("direct URL without local video must not be publishable: %#v", video)
	}
}

func TestPublishPlaylistVideoRegistersReadyFromAListAndDeletesLocalDir(t *testing.T) {
	originalRuntimeDir := runtimeDir
	originalYoutubeMediaDir := youtubeMediaDir
	originalHostedDir := youtubeHostedMediaDir
	t.Cleanup(func() {
		runtimeDir = originalRuntimeDir
		youtubeMediaDir = originalYoutubeMediaDir
		youtubeHostedMediaDir = originalHostedDir
	})

	fake := startVideoTestAList(t)
	tempDir := t.TempDir()
	runtimeDir = tempDir
	youtubeMediaDir = filepath.Join(tempDir, "youtube")
	youtubeHostedMediaDir = youtubeMediaDir

	sourceURL := "https://youtube.com/@example/videos"
	videoID := "abc123def45"
	if err := saveVideoURLConfig(videoURLConfig{
		URLs:              []string{sourceURL},
		SubtitleLanguages: map[string]string{sourceURL: "en"},
	}); err != nil {
		t.Fatalf("save config: %v", err)
	}
	dir := videoStorageDirForSource(sourceURL, videoID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir video dir: %v", err)
	}
	for name, body := range map[string]string{
		videoID + ".mp4":                           "video",
		videoID + ".jpg":                           "thumb",
		videoID + ".codex.en.clean.vtt":            "WEBVTT\n\n00:00:00.000 --> 00:00:01.000\nready\n",
		videoID + ".codex.en.large.raw.vtt":        "WEBVTT\n\n00:00:00.000 --> 00:00:01.000\nraw\n",
		videoID + ".temporary-unused-preview.webp": "unused",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	publishPlaylistVideoMetadataEventFromDir(playlistVideoEntry{
		ID:         videoID,
		Title:      "Scanned Title",
		Uploader:   "Example Channel",
		Duration:   61,
		UploadDate: "20260628",
		WebpageURL: "https://www.youtube.com/watch?v=" + videoID,
	}, dir, sourceURL)

	uploaded := fake.uploadedRelatives()
	relativeDir := filepath.ToSlash(filepath.Join(videoYoutubeLibraryRootRelative, "Example Channel", "Scanned Title"))
	wantUploaded := []string{
		relativeDir + "/Scanned Title.jpg",
		relativeDir + "/Scanned Title.mp4",
		relativeDir + "/Scanned Title.vtt",
	}
	if !reflect.DeepEqual(uploaded, wantUploaded) {
		t.Fatalf("uploaded=%v want only published assets %v", uploaded, wantUploaded)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("local published dir should be deleted after ready, err=%v", err)
	}
	db, err := openVideoSourceDB()
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()
	var relativePath, readyState string
	var hasVideo, hasThumbnail, hasSubtitle, hasInfo int
	if err := db.QueryRow(`SELECT relative_path, ready_state, has_video, has_thumbnail, has_subtitle, has_info FROM videos WHERE video_id = ?`, videoID).
		Scan(&relativePath, &readyState, &hasVideo, &hasThumbnail, &hasSubtitle, &hasInfo); err != nil {
		t.Fatalf("query published row: %v", err)
	}
	if relativePath != relativeDir+"/Scanned Title.mp4" || readyState != "ready" || hasVideo != 1 || hasThumbnail != 1 || hasSubtitle != 1 || hasInfo != 0 {
		t.Fatalf("published row path=%q state=%q flags=%d/%d/%d/%d", relativePath, readyState, hasVideo, hasThumbnail, hasSubtitle, hasInfo)
	}
}

func TestVideoResourceURLsUseAListAfterLocalDirDeleted(t *testing.T) {
	originalRuntimeDir := runtimeDir
	originalYoutubeMediaDir := youtubeMediaDir
	originalHostedDir := youtubeHostedMediaDir
	t.Cleanup(func() {
		runtimeDir = originalRuntimeDir
		youtubeMediaDir = originalYoutubeMediaDir
		youtubeHostedMediaDir = originalHostedDir
	})

	fake := startVideoTestAList(t)
	tempDir := t.TempDir()
	runtimeDir = tempDir
	youtubeMediaDir = filepath.Join(tempDir, "youtube")
	youtubeHostedMediaDir = youtubeMediaDir

	videoID := "alist-only-video"
	relativeDir := filepath.ToSlash(filepath.Join(videoYoutubeLibraryRootRelative, "youtube-com-example-12345678", videoID))
	videoRelative := relativeDir + "/" + videoID + ".mp4"
	thumbnailRelative := relativeDir + "/" + videoID + ".jpg"
	subtitleRelative := relativeDir + "/" + videoID + ".en.vtt"
	fake.preloadRelative(videoRelative, 100)
	fake.preloadRelative(thumbnailRelative, 10)
	fake.preloadRelative(subtitleRelative, 20)
	info := videoInfo{
		ID:           videoID,
		Title:        "AList Only",
		SourceURL:    "https://youtube.com/@example/videos",
		VideoURL:     videoRelative,
		ThumbnailURL: thumbnailRelative,
		Subtitles:    []subtitleInfo{{Language: "en", Label: "English", URL: subtitleRelative, URLCandidates: []string{subtitleRelative}, Format: "vtt"}},
		UpdatedAt:    time.Now().Format(time.RFC3339),
		DownloadedAt: time.Now().Format(time.RFC3339),
	}
	if err := upsertVideoInfoRecord(info, videoRelative, []string{info.SourceURL}, "ready"); err != nil {
		t.Fatalf("upsert video info: %v", err)
	}

	req := httptest.NewRequest("GET", "/api/videos/"+videoID+"/resource-urls?types=thumbnail,subtitle", nil)
	rr := httptest.NewRecorder()
	handleVideoResourceURLs(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rr.Code, rr.Body.String())
	}
	if strings.Contains(rr.Body.String(), "local directory missing") {
		t.Fatalf("resource response should not depend on local directory: %s", rr.Body.String())
	}
	if !strings.Contains(rr.Body.String(), "/raw/"+thumbnailRelative) || !strings.Contains(rr.Body.String(), "/raw/"+subtitleRelative) {
		t.Fatalf("resource response missing AList raw urls: %s", rr.Body.String())
	}
}

func TestPlaybackFailureTranscodesAndResourceURLsPreferPlayable(t *testing.T) {
	originalRuntimeDir := runtimeDir
	t.Cleanup(func() {
		runtimeDir = originalRuntimeDir
	})

	fake := startVideoTestAList(t)
	runtimeDir = t.TempDir()
	videoID := "needs-compatible-playback"
	relativeDir := filepath.ToSlash(filepath.Join(videoArchive115RootRelative, "series", videoID))
	originalRelative := relativeDir + "/video.mkv"
	fake.preloadRelative(originalRelative, 100)
	info := videoInfo{
		ID:           videoID,
		Title:        "Needs Compatible Playback",
		SourceURL:    "local.focuslock/library/series",
		VideoURL:     originalRelative,
		UpdatedAt:    time.Now().Format(time.RFC3339),
		DownloadedAt: time.Now().Format(time.RFC3339),
	}
	if err := upsertVideoInfoRecord(info, originalRelative, []string{info.SourceURL}, "ready"); err != nil {
		t.Fatalf("upsert video info: %v", err)
	}

	started := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	originalRunner := videoTranscodeRunner
	videoTranscodeRunner = func(ctx context.Context, req videoTranscodeRequest, progress func(videoTranscodeProgress)) error {
		close(started)
		progress(videoTranscodeProgress{Percent: 18, EncodedSeconds: 18, Speed: 1})
		select {
		case <-release:
		case <-ctx.Done():
			return ctx.Err()
		}
		return os.WriteFile(req.OutputPath, []byte("playable-video"), 0o644)
	}
	t.Cleanup(func() {
		releaseOnce.Do(func() { close(release) })
		videoTranscodeRunner = originalRunner
		resetVideoTranscodeQueueForTest()
	})

	body := strings.NewReader(`{"context":"play","failedAssetKind":"original","errorCode":"ERROR_CODE_DECODING_FORMAT_UNSUPPORTED","targetProfile":"mp4_h264_aac_1080p"}`)
	req := httptest.NewRequest("POST", "/api/videos/"+videoID+"/playback-failure", body)
	rr := httptest.NewRecorder()
	router(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("playback failure status=%d body=%s", rr.Code, rr.Body.String())
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("transcode runner did not start")
	}

	req = httptest.NewRequest("GET", "/api/videos/"+videoID+"/resource-urls?types=video", nil)
	rr = httptest.NewRecorder()
	router(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("resource urls while transcoding status=%d body=%s", rr.Code, rr.Body.String())
	}
	var during map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &during); err != nil {
		t.Fatalf("decode during response: %v", err)
	}
	if during["playbackStatus"] != "transcoding" {
		t.Fatalf("playbackStatus=%v want transcoding body=%s", during["playbackStatus"], rr.Body.String())
	}
	if videoURL, _ := during["videoUrl"].(string); videoURL != "" {
		t.Fatalf("transcoding response should not return original video url, got %q", videoURL)
	}

	releaseOnce.Do(func() { close(release) })
	waitForCondition(t, 2*time.Second, func() bool {
		info, ok, err := readReadyVideoInfoFromDBByID(videoID)
		return err == nil && ok && info.PlaybackStatus == "playable_ready"
	})

	req = httptest.NewRequest("GET", "/api/videos/"+videoID+"/resource-urls?types=video", nil)
	rr = httptest.NewRecorder()
	router(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("resource urls ready status=%d body=%s", rr.Code, rr.Body.String())
	}
	var ready map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &ready); err != nil {
		t.Fatalf("decode ready response: %v", err)
	}
	if ready["playbackStatus"] != "playable_ready" || ready["assetKind"] != "playable" {
		t.Fatalf("ready response missing playable status: %s", rr.Body.String())
	}
	videoURL, _ := ready["videoUrl"].(string)
	if !strings.Contains(videoURL, "/raw/"+relativeDir+"/h264_aac_1080p.mp4") {
		t.Fatalf("videoUrl=%q should point to playable asset", videoURL)
	}
	if strings.Contains(videoURL, "/raw/"+originalRelative) {
		t.Fatalf("videoUrl=%q should not point to original", videoURL)
	}
}

func TestRegisterReadyAListVideoRejectsMissingSubtitleResource(t *testing.T) {
	originalRuntimeDir := runtimeDir
	t.Cleanup(func() {
		runtimeDir = originalRuntimeDir
	})

	fake := startVideoTestAList(t)
	runtimeDir = t.TempDir()
	videoID := "missing-subtitle-resource"
	relativeDir := filepath.ToSlash(filepath.Join(videoYoutubeLibraryRootRelative, "youtube-com-example-12345678", videoID))
	videoRelative := relativeDir + "/" + videoID + ".mp4"
	thumbnailRelative := relativeDir + "/" + videoID + ".jpg"
	subtitleRelative := relativeDir + "/" + videoID + ".en.vtt"
	fake.preloadRelative(videoRelative, 100)
	fake.preloadRelative(thumbnailRelative, 10)

	_, err := registerReadyAListVideo(context.Background(), videoInfo{ID: videoID, Title: videoID}, publishedAListVideoAssets{
		VideoRelative:     videoRelative,
		ThumbnailRelative: thumbnailRelative,
		SubtitleRelative:  subtitleRelative,
		SubtitleLanguage:  "en",
		SubtitleFormat:    "vtt",
	}, nil)
	if err == nil || !strings.Contains(err.Error(), "published subtitle validation failed") {
		t.Fatalf("err=%v want subtitle validation failure", err)
	}
}

func TestRepairWeakYouTubeReadyMetadataRowsWithoutDBInfo(t *testing.T) {
	originalRuntimeDir := runtimeDir
	originalYoutubeMediaDir := youtubeMediaDir
	originalHostedDir := youtubeHostedMediaDir
	t.Cleanup(func() {
		runtimeDir = originalRuntimeDir
		youtubeMediaDir = originalYoutubeMediaDir
		youtubeHostedMediaDir = originalHostedDir
	})

	tempDir := t.TempDir()
	runtimeDir = tempDir
	youtubeMediaDir = filepath.Join(tempDir, "youtube")
	youtubeHostedMediaDir = youtubeMediaDir

	sourceURL := "https://youtube.com/@example/videos"
	videoID := "repairmeta1"
	installTestYtDlpMetadataScript(t, map[string]any{
		"id":          videoID,
		"title":       "Repaired YouTube Title",
		"uploader":    "Repaired Uploader",
		"duration":    122.2,
		"upload_date": "20260626",
	})
	relativeDir := filepath.ToSlash(filepath.Join(videoYoutubeLibraryRootRelative, videoSourceBucketName(sourceURL), videoID))
	videoRelative := relativeDir + "/" + videoID + ".mp4"
	thumbnailRelative := relativeDir + "/" + videoID + ".jpg"
	subtitleRelative := relativeDir + "/" + videoID + ".en.vtt"
	info := videoInfo{
		ID:           videoID,
		Title:        videoID,
		Duration:     0,
		SourceURL:    sourceURL,
		VideoURL:     videoRelative,
		ThumbnailURL: thumbnailRelative,
		SubtitleURL:  subtitleRelative,
		Subtitles: []subtitleInfo{{
			Language:      "en",
			Label:         "English",
			URL:           subtitleRelative,
			URLCandidates: []string{subtitleRelative},
			Format:        "vtt",
		}},
		UpdatedAt:    time.Now().Format(time.RFC3339),
		DownloadedAt: time.Now().Format(time.RFC3339),
	}
	if err := upsertVideoInfoRecord(info, videoRelative, []string{sourceURL}, "ready"); err != nil {
		t.Fatalf("upsert weak video info: %v", err)
	}

	summary, err := repairWeakYouTubeReadyMetadataRows(context.Background())
	if err != nil {
		t.Fatalf("repair weak metadata: %v", err)
	}
	if summary.Updated != 1 || summary.Failed != 0 {
		t.Fatalf("summary=%+v want one repaired row", summary)
	}
	repaired, _, ok := readVideoInfoFromDB("", videoID)
	if !ok {
		t.Fatalf("read repaired row failed")
	}
	if repaired.Title != "Repaired YouTube Title" || repaired.Uploader != "Repaired Uploader" || repaired.Duration != 122 || repaired.UploadDate != "20260626" {
		t.Fatalf("repaired metadata=%+v", repaired)
	}
	if repaired.RelativePath != videoRelative || repaired.InfoURL != "" || len(repaired.InfoURLCandidates) != 0 {
		t.Fatalf("repair should preserve resources and avoid info json: %+v", repaired)
	}
}

func TestVideoInfoDBSchemaDoesNotUseResourceIndexColumns(t *testing.T) {
	originalRuntimeDir := runtimeDir
	originalYoutubeMediaDir := youtubeMediaDir
	originalHostedDir := youtubeHostedMediaDir
	t.Cleanup(func() {
		runtimeDir = originalRuntimeDir
		youtubeMediaDir = originalYoutubeMediaDir
		youtubeHostedMediaDir = originalHostedDir
	})

	tempDir := t.TempDir()
	runtimeDir = tempDir
	youtubeMediaDir = filepath.Join(tempDir, "youtube")
	youtubeHostedMediaDir = youtubeMediaDir

	videoID := "db-video-01"
	dir := filepath.Join(youtubeMediaDir, "local-source", videoID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir video dir: %v", err)
	}
	info := `{"id":"` + videoID + `","title":"DB Video","uploader":"Tester","webpage_url":"https://example.com/db-video","upload_date":"20260620","url":"https://cdn.example.com/db-video.mp4","ext":"mp4"}`
	if err := os.WriteFile(filepath.Join(dir, videoID+".info.json"), []byte(info), 0o644); err != nil {
		t.Fatalf("write info: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, videoID+".mp4"), []byte("video-data"), 0o644); err != nil {
		t.Fatalf("write video: %v", err)
	}
	thumbnailPath := filepath.Join(dir, videoID+".jpg")
	if err := os.WriteFile(thumbnailPath, []byte("thumb-v1"), 0o644); err != nil {
		t.Fatalf("write thumbnail: %v", err)
	}

	relative, err := relativeMediaPath(filepath.Join(dir, videoID+".mp4"))
	if err != nil {
		t.Fatalf("relative video path: %v", err)
	}
	infoRecord := videoInfo{
		ID:           videoID,
		Title:        "DB Video",
		Uploader:     "Tester",
		SourceURL:    "https://example.com/db-video",
		VideoURL:     "/media/video/" + filepath.ToSlash(relative),
		ThumbnailURL: "/media/video/" + filepath.ToSlash(filepath.Join("local-source", videoID, videoID+".jpg")),
		Subtitles:    []subtitleInfo{testSubtitleInfo("/media/video/" + filepath.ToSlash(filepath.Join("local-source", videoID, videoID+".en.srt")))},
		UpdatedAt:    time.Now().Format(time.RFC3339),
		DownloadedAt: time.Now().Format(time.RFC3339),
	}
	if err := upsertVideoInfoRecord(infoRecord, relative, []string{infoRecord.SourceURL}, "ready"); err != nil {
		t.Fatalf("upsert video info: %v", err)
	}
	items, ok, err := listDownloadedVideosFromDB(nil)
	if err != nil {
		t.Fatalf("list db videos: %v", err)
	}
	if !ok || len(items) != 1 || items[0].ID != videoID {
		t.Fatalf("db items ok=%v items=%#v want %s", ok, items, videoID)
	}
	db, err := openVideoSourceDB()
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	columns, err := sqliteTableColumns(db, "videos")
	if err != nil {
		_ = db.Close()
		t.Fatalf("table columns: %v", err)
	}
	if !hasExactSQLiteColumns(columns, currentVideoTableColumns) {
		_ = db.Close()
		t.Fatalf("video table columns should match current schema: %#v", columns)
	}
	_ = db.Close()

	if err := os.WriteFile(thumbnailPath, []byte("thumb-v2-with-new-content"), 0o644); err != nil {
		t.Fatalf("rewrite thumbnail: %v", err)
	}
	future := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(thumbnailPath, future, future); err != nil {
		t.Fatalf("touch thumbnail: %v", err)
	}
	infoRecord.ThumbnailURL = "/media/video/" + filepath.ToSlash(filepath.Join("local-source", videoID, videoID+".jpg"))
	infoRecord.UpdatedAt = future.Format(time.RFC3339)
	if err := upsertVideoInfoRecord(infoRecord, relative, []string{infoRecord.SourceURL}, "ready"); err != nil {
		t.Fatalf("upsert video info after thumbnail: %v", err)
	}
	items, ok, err = listDownloadedVideosFromDB(nil)
	if err != nil {
		t.Fatalf("list db videos after thumbnail: %v", err)
	}
	if !ok || len(items) != 1 {
		t.Fatalf("db items after thumbnail ok=%v items=%#v", ok, items)
	}
	db, err = openVideoSourceDB()
	if err != nil {
		t.Fatalf("open db after thumbnail: %v", err)
	}
	defer db.Close()
	columns, err = sqliteTableColumns(db, "videos")
	if err != nil {
		t.Fatalf("table columns after thumbnail: %v", err)
	}
	if !hasExactSQLiteColumns(columns, currentVideoTableColumns) {
		t.Fatalf("video table columns should still match current schema: %#v", columns)
	}
}

func TestListDownloadedVideosFromDBPreservesStoredThumbnailPath(t *testing.T) {
	originalRuntimeDir := runtimeDir
	originalYoutubeMediaDir := youtubeMediaDir
	originalHostedDir := youtubeHostedMediaDir
	t.Cleanup(func() {
		runtimeDir = originalRuntimeDir
		youtubeMediaDir = originalYoutubeMediaDir
		youtubeHostedMediaDir = originalHostedDir
	})

	tempDir := t.TempDir()
	runtimeDir = tempDir
	youtubeMediaDir = filepath.Join(tempDir, "youtube")
	youtubeHostedMediaDir = youtubeMediaDir

	videoID := "strict-hidden-thumb"
	relative := filepath.ToSlash(filepath.Join(videoArchive115RootRelative, "series", videoID, videoID+".mkv"))
	hiddenThumbnail := filepath.ToSlash(filepath.Join(videoArchive115RootRelative, "series", videoID, ".cover.jpg"))
	info := videoInfo{
		ID:           videoID,
		Title:        videoID,
		SourceURL:    "https://example.com/hidden-no-file",
		VideoURL:     relative,
		ThumbnailURL: hiddenThumbnail,
		Subtitles:    []subtitleInfo{testSubtitleInfo(filepath.ToSlash(filepath.Join(videoArchive115RootRelative, "series", videoID, videoID+".en.srt")))},
		UpdatedAt:    time.Now().Format(time.RFC3339),
		DownloadedAt: time.Now().Format(time.RFC3339),
	}
	if err := upsertVideoInfoRecord(info, relative, []string{info.SourceURL}, "ready"); err != nil {
		t.Fatalf("upsert video info: %v", err)
	}

	items, ok, err := listDownloadedVideosFromDB(nil)
	if err != nil {
		t.Fatalf("list db videos: %v", err)
	}
	if !ok || len(items) != 1 {
		t.Fatalf("db items ok=%v len=%d", ok, len(items))
	}
	if items[0].ThumbnailURL != "" {
		t.Fatalf("115 response should hide stored thumbnail URL and use assets instead: %q", items[0].ThumbnailURL)
	}
	hasThumbnailAsset := false
	for _, asset := range items[0].Assets {
		if asset.Kind == "thumbnail" && strings.Contains(asset.Path, ".cover.jpg") {
			hasThumbnailAsset = true
		}
	}
	if !hasThumbnailAsset {
		t.Fatalf("stored thumbnail path should be preserved in structured assets: %+v", items[0].Assets)
	}

	db, err := openVideoSourceDB()
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()
	var dbThumbnail string
	if err := db.QueryRow(`SELECT thumbnail_url FROM videos WHERE video_id = ?`, videoID).Scan(&dbThumbnail); err != nil {
		t.Fatalf("query db thumbnail: %v", err)
	}
	if dbThumbnail != hiddenThumbnail {
		t.Fatalf("db thumbnail should remain stored value got=%q want=%q", dbThumbnail, hiddenThumbnail)
	}
}

func TestListDownloadedVideosFromDBRequiresDisplayAssets(t *testing.T) {
	originalRuntimeDir := runtimeDir
	t.Cleanup(func() {
		runtimeDir = originalRuntimeDir
	})
	runtimeDir = t.TempDir()

	complete := videoInfo{
		ID:           "complete-video",
		Title:        "Complete",
		SourceURL:    "https://example.com/complete",
		VideoURL:     "https://cdn.example.com/complete.mp4",
		ThumbnailURL: "https://cdn.example.com/complete.jpg",
		Subtitles:    []subtitleInfo{testSubtitleInfo("https://cdn.example.com/complete.en.srt")},
		UpdatedAt:    time.Now().Format(time.RFC3339),
		DownloadedAt: time.Now().Format(time.RFC3339),
	}
	missingThumbnail := complete
	missingThumbnail.ID = "missing-thumbnail"
	missingThumbnail.VideoURL = "https://cdn.example.com/missing-thumbnail.mp4"
	missingThumbnail.ThumbnailURL = ""
	missingThumbnail.Subtitles = []subtitleInfo{testSubtitleInfo("https://cdn.example.com/missing-thumbnail.en.srt")}
	missingSubtitle := complete
	missingSubtitle.ID = "missing-subtitle"
	missingSubtitle.VideoURL = "https://cdn.example.com/missing-subtitle.mp4"
	missingSubtitle.ThumbnailURL = "https://cdn.example.com/missing-subtitle.jpg"
	missingSubtitle.Subtitles = nil

	for _, info := range []videoInfo{complete, missingThumbnail, missingSubtitle} {
		if err := upsertVideoInfoRecord(info, filepath.ToSlash(filepath.Join("videos", info.ID, info.ID+".mp4")), []string{info.SourceURL}, "ready"); err != nil {
			t.Fatalf("upsert %s: %v", info.ID, err)
		}
	}

	items, ok, err := listDownloadedVideosFromDB(nil)
	if err != nil {
		t.Fatalf("list db videos: %v", err)
	}
	if !ok || len(items) != 1 || items[0].ID != complete.ID {
		t.Fatalf("items ok=%v got=%v want only %s", ok, videoInfoIDs(items), complete.ID)
	}
	if !items[0].HasVideo || !items[0].HasThumbnail || !items[0].HasSubtitle {
		t.Fatalf("display asset flags not populated: %#v", items[0])
	}
}

func TestHandleVideoIndexSyncReturnsMetadataOnly(t *testing.T) {
	originalRuntimeDir := runtimeDir
	originalPublicBaseURL := publicBaseURL
	originalLanBaseURL := lanBaseURL
	t.Cleanup(func() {
		runtimeDir = originalRuntimeDir
		publicBaseURL = originalPublicBaseURL
		lanBaseURL = originalLanBaseURL
	})
	runtimeDir = t.TempDir()
	publicBaseURL = "https://public.example.com:8090"
	lanBaseURL = "http://192.168.1.2:8090"

	info := videoInfo{
		ID:                        "sync-metadata-01",
		Title:                     "Sync Metadata 01",
		Uploader:                  "Tester",
		Description:               "description",
		Duration:                  120,
		UploadDate:                "20260628",
		PublishedAt:               "2026-06-28T00:00:00Z",
		SourceLanguage:            "en",
		UpdatedAt:                 "2026-06-28T01:00:00Z",
		DownloadedAt:              "2026-06-28T01:10:00Z",
		SourceURL:                 "https://example.com/source",
		SourceTitle:               "Source",
		SourceAvatarURL:           "https://cdn.example.com/source.jpg",
		SourceAvatarURLCandidates: []string{"https://cdn.example.com/source.jpg"},
		VideoURL:                  "https://cdn.example.com/sync-metadata-01.mp4",
		VideoURLCandidates:        []string{"https://cdn.example.com/sync-metadata-01.mp4"},
		DirectVideoURLCandidates:  []string{"https://direct.example.com/sync-metadata-01.mp4?expire=1893456000"},
		ThumbnailURL:              "https://cdn.example.com/sync-metadata-01.jpg",
		ThumbnailURLCandidates:    []string{"https://cdn.example.com/sync-metadata-01.jpg"},
		SubtitleURL:               "https://cdn.example.com/sync-metadata-01.en.srt",
		SubtitleURLCandidates:     []string{"https://cdn.example.com/sync-metadata-01.en.srt"},
		Subtitles: []subtitleInfo{
			{
				Language:      "en",
				Label:         "English",
				URL:           "https://cdn.example.com/sync-metadata-01.en.srt",
				URLCandidates: []string{"https://cdn.example.com/sync-metadata-01.en.srt"},
				Format:        "srt",
			},
		},
		InfoURL:           "https://cdn.example.com/sync-metadata-01.info.json",
		InfoURLCandidates: []string{"https://cdn.example.com/sync-metadata-01.info.json"},
		Size:              12345,
	}
	if err := upsertVideoInfoRecord(info, filepath.ToSlash(filepath.Join("videos", info.ID, info.ID+".mp4")), []string{info.SourceURL}, "ready"); err != nil {
		t.Fatalf("upsert video info: %v", err)
	}

	req := httptest.NewRequest("POST", "/api/videos/sync", bytes.NewReader([]byte(`{"sync":false,"items":[]}`)))
	rr := httptest.NewRecorder()
	handleVideoIndexSync(rr, req)
	if rr.Code != 200 {
		t.Fatalf("status=%d body=%s", rr.Code, rr.Body.String())
	}
	var response struct {
		Items []map[string]json.RawMessage `json:"items"`
		Count int                          `json:"count"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v body=%s", err, rr.Body.String())
	}
	if response.Count != 1 || len(response.Items) != 1 {
		t.Fatalf("count=%d items=%d body=%s", response.Count, len(response.Items), rr.Body.String())
	}
	item := response.Items[0]
	for _, key := range []string{
		"sourceAvatarUrl", "sourceAvatarUrlCandidates",
		"videoUrl", "videoUrlCandidates", "directVideoUrlCandidates", "directVideoUrlExpiresAt", "directVideoUrlExpiresAtMillis",
		"thumbnailUrl", "thumbnailUrlCandidates",
		"subtitleUrl", "subtitleUrlCandidates",
		"infoUrl", "infoUrlCandidates",
		"hasVideo", "hasThumbnail", "hasSubtitle",
	} {
		if _, ok := item[key]; ok {
			t.Fatalf("sync item should not include %s: %s", key, rr.Body.String())
		}
	}
	for _, key := range []string{"id", "title", "updatedAt", "sourceUrl", "subtitles"} {
		if _, ok := item[key]; !ok {
			t.Fatalf("sync item missing %s: %s", key, rr.Body.String())
		}
	}
	var subtitles []map[string]json.RawMessage
	if err := json.Unmarshal(item["subtitles"], &subtitles); err != nil {
		t.Fatalf("decode subtitles: %v", err)
	}
	if len(subtitles) != 1 {
		t.Fatalf("subtitles len=%d want 1", len(subtitles))
	}
	for _, key := range []string{"url", "urlCandidates"} {
		if _, ok := subtitles[0][key]; ok {
			t.Fatalf("sync subtitle should not include %s: %s", key, string(item["subtitles"]))
		}
	}
}

func TestHandleVideoIndexSyncReturnsDeletedClientVideoIDs(t *testing.T) {
	originalRuntimeDir := runtimeDir
	originalYoutubeMediaDir := youtubeMediaDir
	originalHostedDir := youtubeHostedMediaDir
	t.Cleanup(func() {
		runtimeDir = originalRuntimeDir
		youtubeMediaDir = originalYoutubeMediaDir
		youtubeHostedMediaDir = originalHostedDir
	})

	tempDir := t.TempDir()
	runtimeDir = tempDir
	youtubeMediaDir = filepath.Join(tempDir, "youtube")
	youtubeHostedMediaDir = filepath.Join(tempDir, "hosted")
	writeFilteredVideoInfo(t, "server-current", "https://example.com/current", "https://cdn.example.com/current.mp4")

	req := httptest.NewRequest(
		"POST",
		"/api/videos/sync",
		bytes.NewReader([]byte(`{
			"sync": false,
			"items": [
				{"videoId": "server-current", "mtime": "stale"},
				{"videoId": "server-removed", "mtime": "2026-07-01T00:00:00Z"}
			]
		}`)),
	)
	rr := httptest.NewRecorder()
	handleVideoIndexSync(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rr.Code, rr.Body.String())
	}
	var response struct {
		DeletedIDs []string `json:"deletedIds"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v body=%s", err, rr.Body.String())
	}
	if !reflect.DeepEqual(response.DeletedIDs, []string{"server-removed"}) {
		t.Fatalf("deletedIds=%v want [server-removed] body=%s", response.DeletedIDs, rr.Body.String())
	}
}

func TestStrictAListVideoRelativePathRejectsDirectoryPath(t *testing.T) {
	_, err := strictAListVideoRelativePath(videoInfo{
		ID:           "test-drama-s01-ep01",
		RelativePath: "video/library/archive115/test-drama-s01/test-drama-s01-ep01",
	})
	if err == nil || !strings.Contains(err.Error(), "concrete 115 video file") {
		t.Fatalf("err=%v want concrete file error", err)
	}
}

func TestStrictAListResourceRelativePathCandidatesRejectsMismatchedDBPath(t *testing.T) {
	info := videoInfo{
		ID:           "episode-02",
		RelativePath: "video/library/archive115/series-s02/ep02/episode-02.mkv",
	}
	_, err := strictAListResourceRelativePathCandidates(
		info,
		[]string{"video/library/archive115/old-series/ep02/episode-02.jpg"},
		"thumbnail",
	)
	if err == nil || !strings.Contains(err.Error(), "resource path mismatch") {
		t.Fatalf("err=%v want mismatch error", err)
	}
}

func TestStrictAListResourceRelativePathCandidatesRejectsMultiplePaths(t *testing.T) {
	info := videoInfo{
		ID:           "episode-02",
		RelativePath: "video/library/archive115/series-s02/ep02/episode-02.mkv",
	}
	_, err := strictAListResourceRelativePathCandidates(
		info,
		[]string{
			"video/library/archive115/series-s02/ep02/episode-02.jpg",
			"video/library/archive115/series-s02/ep02/cover.jpg",
		},
		"thumbnail",
	)
	if err == nil || !strings.Contains(err.Error(), "multiple resource paths") {
		t.Fatalf("err=%v want multiple path error", err)
	}
}

func TestStrictAListResourceRelativePathCandidatesAcceptsSameDir(t *testing.T) {
	info := videoInfo{
		ID:           "episode-02",
		RelativePath: "video/library/archive115/series-s02/ep02/episode-02.mkv",
	}
	got, err := strictAListResourceRelativePathCandidates(
		info,
		[]string{"video/library/archive115/series-s02/ep02/episode-02.jpg"},
		"thumbnail",
	)
	if err != nil {
		t.Fatalf("strict resource path: %v", err)
	}
	want := []string{"video/library/archive115/series-s02/ep02/episode-02.jpg"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("paths=%v want=%v", got, want)
	}
}

func TestStrictAListResourceRelativePathCandidatesRejectsLegacyMediaCachePath(t *testing.T) {
	relative := "video/library/youtube/Lex Fridman/Biggest Mysteries Podcast #49/Biggest Mysteries Podcast #49.mp4"
	subtitle := "video/library/youtube/Lex Fridman/Biggest Mysteries Podcast #49/Biggest Mysteries Podcast #49.vtt"
	info := videoInfo{
		ID:           "1M3Vdl6DRkU",
		RelativePath: relative,
		VideoURL:     "/media/cache/115/" + relative,
	}
	_, err := strictAListResourceRelativePathCandidates(
		info,
		[]string{"/media/cache/115/" + subtitle},
		"subtitle",
	)
	if err == nil || !strings.Contains(err.Error(), "legacy video media path") {
		t.Fatalf("err=%v want legacy media cache path rejection", err)
	}
}

func TestVideoInfoDBListWithNilRequestNormalizesMediaURLs(t *testing.T) {
	originalRuntimeDir := runtimeDir
	originalYoutubeMediaDir := youtubeMediaDir
	originalHostedDir := youtubeHostedMediaDir
	originalLanBaseURL := lanBaseURL
	t.Cleanup(func() {
		runtimeDir = originalRuntimeDir
		youtubeMediaDir = originalYoutubeMediaDir
		youtubeHostedMediaDir = originalHostedDir
		lanBaseURL = originalLanBaseURL
	})

	tempDir := t.TempDir()
	runtimeDir = tempDir
	youtubeMediaDir = filepath.Join(tempDir, "youtube")
	youtubeHostedMediaDir = youtubeMediaDir
	lanBaseURL = "http://192.168.8.223:8090"

	videoID := "db-video-nil-request"
	dir := filepath.Join(youtubeMediaDir, "source", videoID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir video dir: %v", err)
	}
	info := `{"id":"` + videoID + `","title":"Nil Request","webpage_url":"https://example.com/nil","url":"https://cdn.example.com/nil.mp4","ext":"mp4"}`
	if err := os.WriteFile(filepath.Join(dir, videoID+".info.json"), []byte(info), 0o644); err != nil {
		t.Fatalf("write info: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, videoID+".mp4"), []byte("video-data"), 0o644); err != nil {
		t.Fatalf("write video: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, videoID+".jpg"), []byte("thumb"), 0o644); err != nil {
		t.Fatalf("write thumbnail: %v", err)
	}
	relative, err := relativeMediaPath(filepath.Join(dir, videoID+".mp4"))
	if err != nil {
		t.Fatalf("relative video path: %v", err)
	}
	infoRecord := videoInfo{
		ID:           videoID,
		Title:        "Nil Request",
		SourceURL:    "https://example.com/nil",
		VideoURL:     "/media/video/" + filepath.ToSlash(relative),
		ThumbnailURL: "/media/video/" + filepath.ToSlash(filepath.Join("nil-source", videoID, videoID+".jpg")),
		Subtitles:    []subtitleInfo{testSubtitleInfo("/media/video/" + filepath.ToSlash(filepath.Join("nil-source", videoID, videoID+".en.srt")))},
		UpdatedAt:    time.Now().Format(time.RFC3339),
		DownloadedAt: time.Now().Format(time.RFC3339),
	}
	if err := upsertVideoInfoRecord(infoRecord, relative, []string{infoRecord.SourceURL}, "ready"); err != nil {
		t.Fatalf("upsert video info: %v", err)
	}

	items, ok, err := listDownloadedVideosFromDB(nil)
	if err != nil {
		t.Fatalf("list db videos with nil request: %v", err)
	}
	if !ok || len(items) != 1 {
		t.Fatalf("db items ok=%v items=%#v", ok, items)
	}
	if !strings.HasPrefix(items[0].VideoURL, lanBaseURL+"/media/video/") {
		t.Fatalf("video URL=%q should use LAN media URL", items[0].VideoURL)
	}
}

func TestArchiveLocalVideosKeepsAllLocalVideosPerSource(t *testing.T) {
	originalRuntimeDir := runtimeDir
	originalYoutubeMediaDir := youtubeMediaDir
	originalHostedDir := youtubeHostedMediaDir
	originalArchiveDir := youtubeArchiveDir
	t.Cleanup(func() {
		runtimeDir = originalRuntimeDir
		youtubeMediaDir = originalYoutubeMediaDir
		youtubeHostedMediaDir = originalHostedDir
		youtubeArchiveDir = originalArchiveDir
	})

	tempDir := t.TempDir()
	runtimeDir = tempDir
	youtubeMediaDir = filepath.Join(tempDir, "youtube")
	youtubeHostedMediaDir = youtubeMediaDir
	youtubeArchiveDir = filepath.Join(tempDir, "archive")
	sourceURL := "https://youtube.com/@example/videos"
	writeBucketVideoInfo(t, sourceURL, "old", "20260101")
	writeBucketVideoInfo(t, sourceURL, "latest", "20260601")
	if err := saveVideoURLConfig(videoURLConfig{URLs: []string{sourceURL}}); err != nil {
		t.Fatalf("save config: %v", err)
	}
	if err := saveVideoSourceIndex(videoSourceIndex{
		Sources: map[string][]string{sourceURL: {"old", "latest"}},
	}); err != nil {
		t.Fatalf("save index: %v", err)
	}

	archived, pruned, err := archiveLocalVideosOnce()
	if err != nil {
		t.Fatalf("archive local videos: %v", err)
	}
	if archived != 2 || pruned != 0 {
		t.Fatalf("archived=%d pruned=%d want 2,0", archived, pruned)
	}
	if _, err := os.Stat(filepath.Join(youtubeMediaDir, filepath.FromSlash(videoYoutubeLibraryRootRelative), videoSourceBucketName(sourceURL), "latest")); err != nil {
		t.Fatalf("latest local dir missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(youtubeMediaDir, filepath.FromSlash(videoYoutubeLibraryRootRelative), videoSourceBucketName(sourceURL), "old")); err != nil {
		t.Fatalf("old local dir missing: %v", err)
	}
	for _, id := range []string{"old", "latest"} {
		if _, err := os.Stat(filepath.Join(youtubeArchiveDir, filepath.FromSlash(videoYoutubeLibraryRootRelative), videoSourceBucketName(sourceURL), id, id+".mp4")); err != nil {
			t.Fatalf("archived video %s missing: %v", id, err)
		}
	}
}

func TestSelectOriginalEmbeddedSubtitlePrefersAudioLanguageNonSDHTextTrack(t *testing.T) {
	ffmpegOutput := `
Input #0, matroska,webm, from 'sample.mkv':
  Stream #0:0(eng): Video: hevc (Main 10)
  Stream #0:1(eng): Audio: eac3, 48000 Hz, 5.1(side)
  Stream #0:2(eng): Subtitle: subrip (srt)
      Metadata:
        title           : SRT
  Stream #0:3(eng): Subtitle: subrip (srt) (hearing impaired)
      Metadata:
        title           : SDH SRT
  Stream #0:4(jpn): Subtitle: subrip (srt)
  Stream #0:5(eng): Subtitle: hdmv_pgs_subtitle (pgssub)
`

	info := parseEmbeddedMediaInfo(ffmpegOutput)
	if info.AudioLanguage != "en" {
		t.Fatalf("audio language=%q want en", info.AudioLanguage)
	}
	if len(info.AudioTracks) != 1 || info.AudioTracks[0].Index != 1 || info.AudioTracks[0].Language != "en" {
		t.Fatalf("audio tracks=%#v want stream 1 en", info.AudioTracks)
	}
	track := selectOriginalEmbeddedSubtitle(info, "")
	if track == nil {
		t.Fatal("expected an embedded subtitle track")
	}
	if track.Index != 2 || track.Language != "en" || track.HearingImpaired {
		t.Fatalf("unexpected selected track: %#v", *track)
	}
}

func TestSelectOriginalEmbeddedAudioPrefersSourceLanguage(t *testing.T) {
	ffmpegOutput := `
Input #0, matroska,webm, from 'sample.mkv':
  Stream #0:0: Video: hevc (Main 10)
  Stream #0:1(eng): Audio: eac3, 48000 Hz, 5.1(side)
      Metadata:
        title           : English
  Stream #0:2(jpn): Audio: flac, 48000 Hz, stereo
      Metadata:
        title           : Japanese Original
  Stream #0:3(jpn): Audio: aac, 48000 Hz, stereo
      Metadata:
        title           : Japanese Commentary
`
	info := parseEmbeddedMediaInfo(ffmpegOutput)
	track := selectOriginalEmbeddedAudio(info, "ja")
	if track == nil {
		t.Fatal("expected an embedded audio track")
	}
	if track.Index != 2 || track.Language != "ja" {
		t.Fatalf("selected audio=%#v want stream 2 ja", *track)
	}
}

func TestParseEmbeddedMediaInfoRecognizesMP4StreamIDAudio(t *testing.T) {
	ffmpegOutput := `
Input #0, mov,mp4,m4a,3gp,3g2,mj2, from 'sample.mp4':
  Stream #0:0[0x1](und): Video: h264 (High)
  Stream #0:1[0x2](jpn): Audio: aac (LC), 48000 Hz, stereo
      Metadata:
        title           : Japanese
  Stream #0:2[0x3](chi): Subtitle: mov_text (tx3g / 0x67337874)
`

	info := parseEmbeddedMediaInfo(ffmpegOutput)
	if !info.HasAudio {
		t.Fatal("expected MP4 stream-id audio line to be recognized")
	}
	if info.AudioLanguage != "ja" {
		t.Fatalf("audio language=%q want ja", info.AudioLanguage)
	}
	if len(info.AudioTracks) != 1 || info.AudioTracks[0].Index != 1 || info.AudioTracks[0].Language != "ja" {
		t.Fatalf("audio tracks=%#v want stream 1 ja", info.AudioTracks)
	}
	if info.AudioTracks[0].Title != "Japanese" {
		t.Fatalf("audio title=%q want Japanese", info.AudioTracks[0].Title)
	}
}

func TestResolvePreferredAudioLanguagePrefersJapanese(t *testing.T) {
	info := embeddedMediaInfo{
		AudioLanguage: "ita", // legacy field = first audio track = italian
		AudioTracks: []embeddedAudioTrack{
			{Index: 1, Language: "ita"},
			{Index: 2, Language: "eng"},
			{Index: 3, Language: "jpn"},
			{Index: 4, Language: "chi"},
		},
	}
	if got := resolvePreferredAudioLanguage(info); got != "ja" {
		t.Fatalf("resolvePreferredAudioLanguage=%q want ja", got)
	}
}

func TestResolvePreferredAudioLanguagePrefersEnglishWhenNoJapanese(t *testing.T) {
	info := embeddedMediaInfo{
		AudioLanguage: "ita",
		AudioTracks: []embeddedAudioTrack{
			{Index: 1, Language: "ita"},
			{Index: 2, Language: "eng"},
			{Index: 3, Language: "spa"},
		},
	}
	if got := resolvePreferredAudioLanguage(info); got != "en" {
		t.Fatalf("resolvePreferredAudioLanguage=%q want en", got)
	}
}

func TestResolvePreferredAudioLanguagePrefersChineseWhenNoJaOrEn(t *testing.T) {
	info := embeddedMediaInfo{
		AudioLanguage: "ita",
		AudioTracks: []embeddedAudioTrack{
			{Index: 1, Language: "ita"},
			{Index: 2, Language: "chi"},
		},
	}
	if got := resolvePreferredAudioLanguage(info); got != "zh" {
		t.Fatalf("resolvePreferredAudioLanguage=%q want zh", got)
	}
}

func TestResolvePreferredAudioLanguageFallsBackToFirstTrack(t *testing.T) {
	info := embeddedMediaInfo{
		AudioLanguage: "ita",
		AudioTracks: []embeddedAudioTrack{
			{Index: 1, Language: "ita"},
			{Index: 2, Language: "spa"},
		},
	}
	if got := resolvePreferredAudioLanguage(info); got != "it" {
		t.Fatalf("resolvePreferredAudioLanguage=%q want it", got)
	}
}

func TestResolvePreferredAudioLanguageEmptyTracksUsesLegacyField(t *testing.T) {
	info := embeddedMediaInfo{
		AudioLanguage: "jpn",
	}
	if got := resolvePreferredAudioLanguage(info); got != "ja" {
		t.Fatalf("resolvePreferredAudioLanguage=%q want ja", got)
	}
}

func TestResolvePreferredAudioLanguageEmptyReturnsBlank(t *testing.T) {
	info := embeddedMediaInfo{}
	if got := resolvePreferredAudioLanguage(info); got != "" {
		t.Fatalf("resolvePreferredAudioLanguage=%q want empty", got)
	}
}

func TestSelectOriginalEmbeddedAudioUsesPreferredAudioLanguageWhenSourceBlank(t *testing.T) {
	// Italian listed first but English and Japanese present; ja > en > zh wins.
	info := embeddedMediaInfo{
		AudioLanguage: "ita",
		AudioTracks: []embeddedAudioTrack{
			{Index: 1, Language: "ita"},
			{Index: 2, Language: "eng"},
			{Index: 3, Language: "jpn"},
		},
	}
	track := selectOriginalEmbeddedAudio(info, "")
	if track == nil || track.Index != 3 {
		t.Fatalf("selected audio=%#v want stream 3 (ja)", track)
	}
	if got := normalizeSubtitleLanguage(track.Language); got != "ja" {
		t.Fatalf("selected audio language=%q want ja", got)
	}
}

func TestSelectOriginalEmbeddedSubtitleUsesPreferredAudioLanguageWhenSourceBlank(t *testing.T) {
	// Italian audio first, but Japanese audio also present → ja preferred.
	info := embeddedMediaInfo{
		AudioLanguage: "ita",
		AudioTracks: []embeddedAudioTrack{
			{Index: 1, Language: "ita"},
			{Index: 2, Language: "jpn"},
		},
		Subtitles: []embeddedSubtitleTrack{
			{Index: 3, Language: "ita", Codec: "subrip"},
			{Index: 4, Language: "jpn", Codec: "subrip"},
		},
	}
	track := selectOriginalEmbeddedSubtitle(info, "")
	if track == nil || track.Index != 4 {
		t.Fatalf("selected subtitle=%#v want stream 4 (ja)", track)
	}
	if got := normalizeSubtitleLanguage(track.Language); got != "ja" {
		t.Fatalf("selected subtitle language=%q want ja", got)
	}
}

func TestThumbnailCandidateTimestampsPreferMiddleContent(t *testing.T) {
	got := thumbnailCandidateTimestamps(24 * 60)
	want := []float64{720, 835.2, 604.8}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("thumbnail candidates=%v want %v", got, want)
	}
}

func TestThumbnailCandidateTimestampsClampShortVideos(t *testing.T) {
	got := thumbnailCandidateTimestamps(18)
	want := []float64{9}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("short thumbnail candidates=%v want %v", got, want)
	}

	got = thumbnailCandidateTimestamps(0)
	want = []float64{30, 120, 300, 600}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("unknown duration candidates=%v want %v", got, want)
	}
}

func TestParseFFmpegDurationSeconds(t *testing.T) {
	output := "Input #0, matroska,webm, from 'episode.mkv':\n  Duration: 00:21:32.04, start: 0.000000, bitrate: 1400 kb/s\n"
	got, ok := parseFFmpegDurationSeconds(output)
	if !ok {
		t.Fatal("expected duration to parse")
	}
	if got != 1292.04 {
		t.Fatalf("duration=%v want 1292.04", got)
	}
}

func TestVideoSyncMtimeComparison(t *testing.T) {
	server := videoInfo{
		UpdatedAt:    "2026-01-01T12:00:00Z",
		DownloadedAt: "2026-01-02T12:00:00Z",
	}
	if got := normalizeVideoSyncMtime(server); got != "2026-01-01T12:00:00Z" {
		t.Fatalf("normalizeVideoSyncMtime updatedAt=%s want=%s", got, server.UpdatedAt)
	}
	serverUpdated := videoInfo{DownloadedAt: "2026-01-02T12:00:00Z"}
	if got := normalizeVideoSyncMtime(serverUpdated); got != "2026-01-02T12:00:00Z" {
		t.Fatalf("normalizeVideoSyncMtime downloadedAt=%s want=%s", got, serverUpdated.DownloadedAt)
	}
	clientUpdated := "2026-01-01T12:00:00+00:00"
	if !sameVideoSyncMtime(clientUpdated, server.UpdatedAt) {
		t.Fatalf("sameVideoSyncMtime should treat RFC3339-equivalent times equal")
	}
	if sameVideoSyncMtime("2026-01-01T12:00:00Z", "2026-01-01T13:00:00Z") {
		t.Fatal("sameVideoSyncMtime should report different times as changed")
	}
}

func TestFindThumbnailFileIgnoresHiddenGenerationCandidates(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".episode.thumb-123-0.jpg"), []byte("temporary"), 0o644); err != nil {
		t.Fatalf("write temporary thumbnail: %v", err)
	}
	if got := findThumbnailFile(dir); got != "" {
		t.Fatalf("hidden temporary thumbnail selected: %s", got)
	}
	final := filepath.Join(dir, "episode.jpg")
	if err := os.WriteFile(final, []byte("final"), 0o644); err != nil {
		t.Fatalf("write final thumbnail: %v", err)
	}
	if got := findThumbnailFile(dir); got != final {
		t.Fatalf("thumbnail=%s want %s", got, final)
	}
}

func TestCleanupThumbnailCandidateFilesOnlyRemovesMatchingHiddenCandidates(t *testing.T) {
	dir := t.TempDir()
	matching := filepath.Join(dir, ".episode.thumb-123-0.jpg")
	otherHidden := filepath.Join(dir, ".other.thumb-123-0.jpg")
	final := filepath.Join(dir, "episode.jpg")
	for path, content := range map[string]string{
		matching:    "temporary",
		otherHidden: "other",
		final:       "final",
	} {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", filepath.Base(path), err)
		}
	}

	cleanupThumbnailCandidateFiles(dir, "episode")

	if _, err := os.Stat(matching); !os.IsNotExist(err) {
		t.Fatalf("matching candidate still exists or stat failed with unexpected error: %v", err)
	}
	if _, err := os.Stat(otherHidden); err != nil {
		t.Fatalf("unrelated hidden candidate should remain: %v", err)
	}
	if _, err := os.Stat(final); err != nil {
		t.Fatalf("final thumbnail should remain: %v", err)
	}
}

func TestGenerateLocalVideoThumbnailFallsBackToBestDarkCandidate(t *testing.T) {
	dir := t.TempDir()
	ffmpeg := filepath.Join(dir, "ffmpeg")
	ffprobe := filepath.Join(dir, "ffprobe")
	if err := os.WriteFile(ffmpeg, []byte(`#!/bin/sh
for arg in "$@"; do
  if [ "$arg" = "-vf" ]; then
    printf '\000'
    exit 0
  fi
done
last=
for arg in "$@"; do
  last="$arg"
done
printf 'dark-thumbnail' > "$last"
`), 0o755); err != nil {
		t.Fatalf("write fake ffmpeg: %v", err)
	}
	if err := os.WriteFile(ffprobe, []byte("#!/bin/sh\nprintf '577.2\\n'\n"), 0o755); err != nil {
		t.Fatalf("write fake ffprobe: %v", err)
	}
	t.Setenv("FOCUSLOCK_FFMPEG_BIN", ffmpeg)
	t.Setenv("FOCUSLOCK_FFPROBE_BIN", ffprobe)

	target := filepath.Join(dir, "episode.jpg")
	if err := generateLocalVideoThumbnailWithOptions("episode.mkv", target, thumbnailGenerationOptions{Force: true, MaxCandidates: 3}); err != nil {
		t.Fatalf("generate dark thumbnail fallback: %v", err)
	}
	content, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("read target thumbnail: %v", err)
	}
	if string(content) != "dark-thumbnail" {
		t.Fatalf("target content=%q want dark-thumbnail", string(content))
	}
}

func TestFilterVideosForIndexSyncScope(t *testing.T) {
	videos := []videoInfo{
		{ID: "archive-1", SourceURL: "https://local.focuslock/library/show-a"},
		{ID: "archive-2", SourceURL: "https://local.focuslock/library/show-b"},
		{ID: "source-1", SourceURL: "https://www.youtube.com/@channel/videos"},
		{ID: "source-2", SourceURL: "https://www.youtube.com/@other/videos"},
	}
	got := filterVideosForIndexSyncScope(videos, videoIndexSyncRequest{
		ScopeKind: "archive115",
	})
	if ids := videoInfoIDs(got); !reflect.DeepEqual(ids, []string{"archive-1", "archive-2"}) {
		t.Fatalf("archive scope ids=%v", ids)
	}
	got = filterVideosForIndexSyncScope(videos, videoIndexSyncRequest{
		SourceURLs: []string{"https://www.youtube.com/@channel/videos"},
	})
	if ids := videoInfoIDs(got); !reflect.DeepEqual(ids, []string{"source-1"}) {
		t.Fatalf("source scope ids=%v", ids)
	}
	got = filterVideosForIndexSyncScope(videos, videoIndexSyncRequest{
		VideoIDs: []string{"source-2"},
	})
	if ids := videoInfoIDs(got); !reflect.DeepEqual(ids, []string{"source-2"}) {
		t.Fatalf("video id scope ids=%v", ids)
	}
}

func TestFilterConfiguredVideoURLsByScope(t *testing.T) {
	configured := []string{
		"https://www.youtube.com/@channel/videos",
		"https://www.youtube.com/playlist?list=PL123",
		"https://www.youtube.com/@other/videos",
	}
	got := filterConfiguredVideoURLsByScope(configured, []string{"https://youtube.com/@channel"})
	if !reflect.DeepEqual(got, []string{"https://www.youtube.com/@channel/videos"}) {
		t.Fatalf("filtered configured urls=%v", got)
	}
	got = filterConfiguredVideoURLsByScope(configured, []string{"https://www.youtube.com/playlist?list=PL123"})
	if !reflect.DeepEqual(got, []string{"https://www.youtube.com/playlist?list=PL123"}) {
		t.Fatalf("filtered playlist urls=%v", got)
	}
}

func videoInfoIDs(videos []videoInfo) []string {
	ids := make([]string, 0, len(videos))
	for _, video := range videos {
		ids = append(ids, video.ID)
	}
	return ids
}

func testSubtitleInfo(url string) subtitleInfo {
	return subtitleInfo{
		Language: "en",
		Label:    "English",
		URL:      url,
		Format:   "srt",
	}
}

func TestListOneOneFiveThumbnailTargetsOnlyUsesArchiveLibrary(t *testing.T) {
	originalYoutubeMediaDir := youtubeMediaDir
	originalYoutubeOtherArchiveDir := youtubeOtherArchiveDir
	t.Cleanup(func() {
		youtubeMediaDir = originalYoutubeMediaDir
		youtubeOtherArchiveDir = originalYoutubeOtherArchiveDir
	})

	tempDir := t.TempDir()
	youtubeMediaDir = filepath.Join(tempDir, "FocusLock")
	youtubeOtherArchiveDir = filepath.Join(youtubeMediaDir, filepath.FromSlash(videoArchive115RootRelative))
	oneOneFiveDir := filepath.Join(youtubeOtherArchiveDir, "series-s01", "episode-01")
	regularDir := filepath.Join(youtubeMediaDir, filepath.FromSlash(videoYoutubeLibraryRootRelative), "source", "video-01")
	writeThumbnailTargetFixture(t, oneOneFiveDir, "episode-01")
	writeThumbnailTargetFixture(t, regularDir, "video-01")

	targets, err := listOneOneFiveThumbnailTargets()
	if err != nil {
		t.Fatalf("list 115 thumbnail targets: %v", err)
	}
	if len(targets) != 1 {
		t.Fatalf("target count=%d want 1: %#v", len(targets), targets)
	}
	if targets[0].VideoID != "episode-01" || targets[0].Dir != oneOneFiveDir {
		t.Fatalf("unexpected target: %#v", targets[0])
	}
	if filepath.Base(targets[0].ThumbnailPath) != "episode-01.jpg" {
		t.Fatalf("thumbnail path=%s want episode-01.jpg", targets[0].ThumbnailPath)
	}
}

func TestEnsureLocalVideoDurationMetadataBackfillsInfoJSON(t *testing.T) {
	originalRuntimeDir := runtimeDir
	originalYoutubeMediaDir := youtubeMediaDir
	originalHostedDir := youtubeHostedMediaDir
	t.Cleanup(func() {
		runtimeDir = originalRuntimeDir
		youtubeMediaDir = originalYoutubeMediaDir
		youtubeHostedMediaDir = originalHostedDir
	})

	tempDir := t.TempDir()
	runtimeDir = tempDir
	youtubeMediaDir = filepath.Join(tempDir, "youtube")
	youtubeHostedMediaDir = youtubeMediaDir
	dir := filepath.Join(youtubeMediaDir, filepath.FromSlash(videoArchive115RootRelative), "series-s01", "episode-01")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir video dir: %v", err)
	}
	videoID := "episode-01"
	videoFile := filepath.Join(dir, videoID+".mp4")
	if err := os.WriteFile(videoFile, []byte("video"), 0o644); err != nil {
		t.Fatalf("write video: %v", err)
	}
	info := videoInfo{
		ID:        videoID,
		Title:     "Episode 01",
		Uploader:  "Series",
		SourceURL: localSeriesSourceURL("Series"),
	}
	if err := writeLocalVideoInfo(dir, videoID, info); err != nil {
		t.Fatalf("write info: %v", err)
	}

	probed := false
	updated, changed, err := ensureLocalVideoDurationMetadata(dir, videoID, videoFile, info, func(path string) (float64, error) {
		probed = true
		if path != videoFile {
			t.Fatalf("probe path=%s want %s", path, videoFile)
		}
		return 125.6, nil
	})
	if err != nil {
		t.Fatalf("backfill duration: %v", err)
	}
	if !changed || !probed {
		t.Fatalf("changed=%v probed=%v want true,true", changed, probed)
	}
	if updated.Duration != 126 {
		t.Fatalf("duration=%d want 126", updated.Duration)
	}
	stored := readVideoInfo(dir, videoID)
	if stored.Duration != 126 {
		t.Fatalf("stored duration=%d want 126", stored.Duration)
	}
}

func TestEnsureLocalVideoDurationMetadataKeepsExistingDuration(t *testing.T) {
	dir := t.TempDir()
	videoID := "episode-02"
	videoFile := filepath.Join(dir, videoID+".mp4")
	info := videoInfo{ID: videoID, Title: "Episode 02", Duration: 88}
	probed := false

	updated, changed, err := ensureLocalVideoDurationMetadata(dir, videoID, videoFile, info, func(path string) (float64, error) {
		probed = true
		return 120, nil
	})
	if err != nil {
		t.Fatalf("ensure duration: %v", err)
	}
	if changed || probed {
		t.Fatalf("changed=%v probed=%v want false,false", changed, probed)
	}
	if updated.Duration != 88 {
		t.Fatalf("duration=%d want 88", updated.Duration)
	}
}

func TestUpdateVideoDurationInDBBackfillsExistingRow(t *testing.T) {
	originalRuntimeDir := runtimeDir
	t.Cleanup(func() {
		runtimeDir = originalRuntimeDir
	})

	runtimeDir = t.TempDir()
	info := videoInfo{
		ID:           "episode-db-01",
		Title:        "Episode DB 01",
		SourceURL:    localSeriesSourceURL("Series"),
		SourceTitle:  "Series",
		UpdatedAt:    time.Now().Format(time.RFC3339),
		DownloadedAt: time.Now().Format(time.RFC3339),
		VideoURL:     "video/library/archive115/series/episode-db-01/episode-db-01.mp4",
		ThumbnailURL: "video/library/archive115/series/episode-db-01/episode-db-01.jpg",
		Subtitles:    []subtitleInfo{testSubtitleInfo("video/library/archive115/series/episode-db-01/episode-db-01.en.srt")},
	}
	if err := upsertVideoInfoRecord(info, "video/library/archive115/series/episode-db-01/episode-db-01.mp4", []string{info.SourceURL}, "ready"); err != nil {
		t.Fatalf("insert video row: %v", err)
	}

	changed, err := updateVideoDurationInDB(info.ID, 94)
	if err != nil {
		t.Fatalf("update duration: %v", err)
	}
	if !changed {
		t.Fatal("duration update should report changed")
	}
	items, ok, err := listDownloadedVideosFromDB(nil)
	if err != nil {
		t.Fatalf("list db: %v", err)
	}
	if !ok || len(items) != 1 {
		t.Fatalf("db items ok=%v items=%#v", ok, items)
	}
	if items[0].Duration != 94 {
		t.Fatalf("db duration=%d want 94", items[0].Duration)
	}
}

func TestListDownloadedVideosFromDBAllowsArchiveReadyVideoWithoutSubtitle(t *testing.T) {
	originalRuntimeDir := runtimeDir
	originalYoutubeMediaDir := youtubeMediaDir
	originalHostedDir := youtubeHostedMediaDir
	t.Cleanup(func() {
		runtimeDir = originalRuntimeDir
		youtubeMediaDir = originalYoutubeMediaDir
		youtubeHostedMediaDir = originalHostedDir
	})

	tempDir := t.TempDir()
	runtimeDir = tempDir
	youtubeMediaDir = filepath.Join(tempDir, "youtube")
	youtubeHostedMediaDir = filepath.Join(tempDir, "hosted")

	writeFilteredVideoInfo(t, "no-subtitle", "https://youtube.com/watch?v=no-subtitle", "https://cdn.example.com/no-subtitle.mp4")
	archive := videoInfo{
		ID:                     "archive-no-subtitle-s01-ep01",
		Title:                  "archive-no-subtitle-s01-ep01",
		Uploader:               "archive-no-subtitle-s01",
		Duration:               1200,
		SourceLanguage:         "ja",
		UpdatedAt:              time.Now().Format(time.RFC3339),
		DownloadedAt:           time.Now().Format(time.RFC3339),
		SourceURL:              localSeriesSourceURL("archive-no-subtitle-s01"),
		SourceTitle:            "archive-no-subtitle-s01",
		VideoURL:               "video/library/archive115/archive-no-subtitle-s01/archive-no-subtitle-s01-ep01/archive-no-subtitle-s01-ep01.mkv",
		VideoURLCandidates:     []string{"video/library/archive115/archive-no-subtitle-s01/archive-no-subtitle-s01-ep01/archive-no-subtitle-s01-ep01.mkv"},
		ThumbnailURL:           "video/library/archive115/archive-no-subtitle-s01/archive-no-subtitle-s01-ep01/archive-no-subtitle-s01-ep01.jpg",
		ThumbnailURLCandidates: []string{"video/library/archive115/archive-no-subtitle-s01/archive-no-subtitle-s01-ep01/archive-no-subtitle-s01-ep01.jpg"},
		RelativePath:           "video/library/archive115/archive-no-subtitle-s01/archive-no-subtitle-s01-ep01/archive-no-subtitle-s01-ep01.mkv",
	}
	if err := upsertVideoInfoRecord(archive, archive.RelativePath, []string{archive.SourceURL}, "ready"); err != nil {
		t.Fatalf("insert archive row: %v", err)
	}
	db, err := openVideoSourceDB()
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()
	if _, err := db.Exec(`
		UPDATE videos
		SET has_subtitle = 0,
			subtitle_url = '',
			subtitle_candidates_json = '[]',
			subtitles_json = '[]'
		WHERE video_id = 'no-subtitle'`); err != nil {
		t.Fatalf("clear subtitle fields: %v", err)
	}

	items, ok, err := listDownloadedVideosFromDB(nil)
	if err != nil {
		t.Fatalf("list db: %v", err)
	}
	if !ok || len(items) != 1 || items[0].ID != archive.ID || items[0].HasSubtitle {
		t.Fatalf("db items ok=%v items=%#v want archive no-subtitle only", ok, items)
	}
}

func writeTestVideoInfo(t *testing.T, id string, webpageURL string, playlistURL string) {
	t.Helper()
	dir := filepath.Join(youtubeMediaDir, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir video dir: %v", err)
	}
	relative, err := relativeMediaPath(dir)
	if err != nil {
		t.Fatalf("relative media path: %v", err)
	}
	info := videoInfo{
		ID:           id,
		Title:        id,
		SourceURL:    webpageURL,
		VideoURL:     "https://cdn.example.com/" + id + ".mp4",
		ThumbnailURL: "https://cdn.example.com/" + id + ".jpg",
		Subtitles:    []subtitleInfo{testSubtitleInfo("https://cdn.example.com/" + id + ".en.srt")},
	}
	if err := upsertVideoInfoRecord(info, relative, uniqueNonBlank([]string{webpageURL, playlistURL}), "ready"); err != nil {
		t.Fatalf("upsert video info: %v", err)
	}
}

func writeFilteredVideoInfo(t *testing.T, id string, webpageURL string, directURL string) {
	t.Helper()
	dir := filepath.Join(youtubeMediaDir, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir video dir: %v", err)
	}
	relative, err := relativeMediaPath(dir)
	if err != nil {
		t.Fatalf("relative media path: %v", err)
	}
	info := videoInfo{
		ID:           id,
		Title:        id,
		SourceURL:    webpageURL,
		VideoURL:     directURL,
		ThumbnailURL: "https://cdn.example.com/" + id + ".jpg",
		Subtitles:    []subtitleInfo{testSubtitleInfo("https://cdn.example.com/" + id + ".en.srt")},
	}
	if err := upsertVideoInfoRecord(info, relative, []string{webpageURL}, "ready"); err != nil {
		t.Fatalf("upsert video info: %v", err)
	}
}

func writeBucketVideoInfo(t *testing.T, sourceURL string, id string, uploadDate string) {
	t.Helper()
	dir := videoStorageDirForSource(sourceURL, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir bucket video dir: %v", err)
	}
	relative, err := relativeMediaPath(dir)
	if err != nil {
		t.Fatalf("relative media path: %v", err)
	}
	info := videoInfo{
		ID:           id,
		Title:        id,
		SourceURL:    sourceURL,
		SourceTitle:  "Example Source",
		UploadDate:   uploadDate,
		VideoURL:     "https://cdn.example.com/" + id + ".mp4",
		ThumbnailURL: "https://cdn.example.com/" + id + ".jpg",
		Subtitles:    []subtitleInfo{testSubtitleInfo("https://cdn.example.com/" + id + ".en.srt")},
	}
	if err := upsertVideoInfoRecord(info, relative, []string{sourceURL}, "ready"); err != nil {
		t.Fatalf("upsert video info: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, id+".mp4"), []byte("video-"+id), 0o644); err != nil {
		t.Fatalf("write video: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, id+".jpg"), []byte("thumb-"+id), 0o644); err != nil {
		t.Fatalf("write thumbnail: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, id+".en.srt"), []byte("1\n00:00:00,000 --> 00:00:01,000\nsubtitle\n"), 0o644); err != nil {
		t.Fatalf("write subtitle: %v", err)
	}
}

func writeHostedVideoFile(t *testing.T, id string, name string) {
	t.Helper()
	dir := filepath.Join(youtubeHostedMediaDir, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir hosted dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte("video-data"), 0o644); err != nil {
		t.Fatalf("write hosted video: %v", err)
	}
}

func writeThumbnailTargetFixture(t *testing.T, dir string, videoID string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir thumbnail target dir: %v", err)
	}
	info := `{"id":"` + videoID + `","title":"` + videoID + `"}`
	if err := os.WriteFile(filepath.Join(dir, videoID+".info.json"), []byte(info), 0o644); err != nil {
		t.Fatalf("write info: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, videoID+".mkv"), []byte("video"), 0o644); err != nil {
		t.Fatalf("write video: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, videoID+".jpg"), []byte("old-thumb"), 0o644); err != nil {
		t.Fatalf("write thumbnail: %v", err)
	}
}

type videoTestAList struct {
	t        *testing.T
	server   *httptest.Server
	mu       sync.Mutex
	uploaded map[string]int64
}

func startVideoTestAList(t *testing.T) *videoTestAList {
	t.Helper()
	fake := &videoTestAList{
		t:        t,
		uploaded: map[string]int64{},
	}
	fake.server = httptest.NewServer(http.HandlerFunc(fake.handle))
	t.Cleanup(fake.server.Close)
	t.Setenv("FOCUSLOCK_ALIST_BASE_URL", fake.server.URL)
	t.Setenv("FOCUSLOCK_ALIST_ROOT", "/115/FocusLock")
	t.Setenv("FOCUSLOCK_ALIST_USERNAME", "tester")
	t.Setenv("FOCUSLOCK_ALIST_PASSWORD", "secret")
	alistAuth.Lock()
	alistAuth.token = ""
	alistAuth.Unlock()
	alistRawURLCache.Lock()
	alistRawURLCache.entries = map[string]alistRawURLCacheEntry{}
	alistRawURLCache.inflight = map[string]*alistRawURLInflight{}
	alistRawURLCache.Unlock()
	return fake
}

func installTestYtDlpMetadataScript(t *testing.T, payload map[string]any) {
	t.Helper()
	data, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal yt-dlp payload: %v", err)
	}
	script := filepath.Join(t.TempDir(), "yt-dlp")
	body := "#!/bin/sh\ncat <<'JSON'\n" + string(data) + "\nJSON\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatalf("write fake yt-dlp: %v", err)
	}
	t.Setenv("FOCUSLEARNING_YTDLP_BIN", script)
}

func (fake *videoTestAList) handle(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == "/api/auth/login":
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 200,
			"data": map[string]any{"token": "test-token"},
		})
	case r.URL.Path == "/api/fs/mkdir":
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 200})
	case r.URL.Path == "/api/fs/list":
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 200,
			"data": map[string]any{"content": []any{}, "total": 0},
		})
	case r.URL.Path == "/api/fs/get":
		fake.handleGet(w, r)
	case strings.HasPrefix(r.URL.Path, "/dav/115/FocusLock/") && r.Method == http.MethodPut:
		body, _ := io.ReadAll(r.Body)
		remotePath := strings.TrimPrefix(r.URL.Path, "/dav")
		fake.mu.Lock()
		fake.uploaded[remotePath] = int64(len(body))
		fake.mu.Unlock()
		w.WriteHeader(http.StatusCreated)
	default:
		fake.t.Fatalf("unexpected AList request: %s %s", r.Method, r.URL.Path)
	}
}

func (fake *videoTestAList) handleGet(w http.ResponseWriter, r *http.Request) {
	var payload struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		fake.t.Fatalf("decode fs/get payload: %v", err)
	}
	fake.mu.Lock()
	size, ok := fake.uploaded[payload.Path]
	fake.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if !ok {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code":    404,
			"message": "object not found",
		})
		return
	}
	relative := strings.TrimPrefix(payload.Path, "/115/FocusLock/")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"code": 200,
		"data": map[string]any{
			"name":    filepath.Base(relative),
			"size":    size,
			"raw_url": fake.server.URL + "/raw/" + relative,
		},
	})
}

func (fake *videoTestAList) preloadRelative(relative string, size int64) {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	fake.uploaded["/115/FocusLock/"+cleanAListRelativePath(relative)] = size
}

func (fake *videoTestAList) uploadedRelatives() []string {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	result := []string{}
	for remote := range fake.uploaded {
		result = append(result, strings.TrimPrefix(remote, "/115/FocusLock/"))
	}
	sort.Strings(result)
	return result
}
