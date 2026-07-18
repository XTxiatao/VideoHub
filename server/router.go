package main

import (
	"net/http"
	"strings"
)

// ── Main router ──

func router(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimRight(r.URL.Path, "/")
	if path == "" {
		path = "/"
	}

	// GET routes
	if r.Method == "GET" {
		switch path {
		case "/api/health":
			handleHealth(w, r)
			return
		case "/api/alist/115/auth/status":
			handleOneOneFiveAuthStatus(w, r)
			return
		case "/api/alist/115/auth/qr":
			handleOneOneFiveAuthQRCode(w, r)
			return
		case "/api/videos":
			handleVideoList(w, r)
			return
		case "/api/videos/sync-status":
			handleVideoSyncStatus(w, r)
			return
		}
		if strings.HasPrefix(path, "/api/videos/") && strings.HasSuffix(path, "/direct-urls") {
			handleVideoDirectURLs(w, r)
			return
		}
		if strings.HasPrefix(path, "/api/videos/") && strings.HasSuffix(path, "/resource-urls") {
			handleVideoResourceURLs(w, r)
			return
		}
		if strings.HasPrefix(path, "/api/videos/") && strings.HasSuffix(path, "/transcode-status") {
			handleVideoTranscodeStatus(w, r)
			return
		}
	}

	if strings.HasPrefix(path, videoLibraryMediaPath) && (r.Method == "GET" || r.Method == "HEAD") {
		handleYouTubeMedia(w, r)
		return
	}

	// POST routes
	if r.Method == "POST" {
		switch path {
		case "/api/alist/115/auth/start":
			handleOneOneFiveAuthStart(w, r)
		case "/api/videos/download":
			handleVideoDownloadRequest(w, r)
		case "/api/videos/sync":
			handleVideoIndexSync(w, r)
		case "/api/videos/subtitles/offset":
			handleVideoSubtitleOffset(w, r)
		default:
			if strings.HasPrefix(path, "/api/videos/") && strings.HasSuffix(path, "/playback-failure") {
				handleVideoPlaybackFailure(w, r)
				return
			}
			sendJSON(w, 404, map[string]string{"error": "Not found"})
		}
		return
	}

	http.NotFound(w, r)
}
