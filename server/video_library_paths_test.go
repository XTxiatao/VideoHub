package main

import "testing"

func TestYouTubeLibraryStandardAssetsUseCollectionAndVideoTitles(t *testing.T) {
	current := publishedAListVideoAssets{
		VideoRelative:     "video/library/youtube/youtube-com-example-12345678/abc123/abc123.mp4",
		ThumbnailRelative: "video/library/youtube/youtube-com-example-12345678/abc123/abc123.jpg",
		SubtitleRelative:  "video/library/youtube/youtube-com-example-12345678/abc123/abc123.codex.en.clean.vtt",
		SubtitleLanguage:  "en",
		SubtitleFormat:    "vtt",
	}
	target := youtubeLibraryStandardAssets(videoInfo{
		ID:          "abc123",
		Title:       "Scanned Title",
		SourceURL:   "https://youtube.com/@example/videos",
		SourceTitle: "Example Channel",
	}, current, false)

	if target.VideoRelative != "video/library/youtube/Example Channel/Scanned Title/Scanned Title.mp4" {
		t.Fatalf("video relative=%q", target.VideoRelative)
	}
	if target.ThumbnailRelative != "video/library/youtube/Example Channel/Scanned Title/Scanned Title.jpg" {
		t.Fatalf("thumbnail relative=%q", target.ThumbnailRelative)
	}
	if target.SubtitleRelative != "video/library/youtube/Example Channel/Scanned Title/Scanned Title.vtt" {
		t.Fatalf("subtitle relative=%q", target.SubtitleRelative)
	}
}

func TestYouTubeLegacyBucketPathDoesNotBecomeCollection(t *testing.T) {
	info := videoInfo{
		ID:          "abc123",
		SourceURL:   "https://youtube.com/@example/videos",
		SourceTitle: "Example Channel",
	}
	legacy := "video/library/youtube/" + videoSourceBucketName(info.SourceURL) + "/abc123/abc123.mp4"
	id, title := videoLibraryCollection(info, legacy)

	if id != videoSourceBucketName(info.SourceURL) {
		t.Fatalf("collection id=%q", id)
	}
	if title != "Example Channel" {
		t.Fatalf("collection title=%q", title)
	}
}
