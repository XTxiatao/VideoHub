package main

import (
	"net/url"
	"strings"
)

const (
	videoSourceArchive115ScopeKind = "archive115"
	videoSourceArchive115Host      = "local.focuslock"
	videoSourceArchive115Path      = "/library/"
	videoLibraryMediaPath          = "/media/video/"
)

func isArchive115ScopeKind(scopeKind string) bool {
	return strings.TrimSpace(scopeKind) == videoSourceArchive115ScopeKind
}

func isOneOneFiveVideoInfo(video videoInfo) bool {
	sourceKind := strings.TrimSpace(video.SourceKind)
	return sourceKind == videoSourceKindArchive115 ||
		sourceKind == "other_video" ||
		isOneOneFiveSourceURL(video.SourceURL) ||
		isArchive115RelativePath(video.RelativePath)
}

func isOneOneFiveSourceURL(sourceURL string) bool {
	sourceURL = strings.TrimSpace(sourceURL)
	if sourceURL == "" {
		return false
	}
	parsed, err := url.Parse(sourceURL)
	if err != nil {
		return false
	}
	if parsed.Host == "" && !strings.Contains(sourceURL, "://") {
		sourceURL = "https://" + sourceURL
		parsed, err = url.Parse(sourceURL)
	}
	if err != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSpace(parsed.Host))
	path := parsed.Path
	return host == videoSourceArchive115Host && strings.HasPrefix(path, videoSourceArchive115Path)
}

func isVideoLibraryMediaPath(value string) bool {
	return strings.HasPrefix(value, videoLibraryMediaPath)
}

func stripVideoLibraryMediaPath(value string) string {
	return strings.TrimPrefix(value, videoLibraryMediaPath)
}
