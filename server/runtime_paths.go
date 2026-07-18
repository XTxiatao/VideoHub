package main

import (
	"os"
	"path/filepath"
	"strings"
)

var (
	repoRoot               string
	runtimeDir             string
	youtubeMediaDir        string
	youtubeHostedMediaDir  string
	youtubeArchiveDir      string
	youtubeOtherArchiveDir string
	preMediaDir            string
	videoProcessingDir     string
)

func initPaths() {
	if envRoot := os.Getenv("VIDEOHUB_REPO_ROOT"); envRoot != "" {
		if absRoot, err := filepath.Abs(envRoot); err == nil {
			if isVideoHubRepoRoot(absRoot) {
				repoRoot = absRoot
				initRuntimePaths()
				return
			}
		}
	}

	exePath, _ := os.Executable()
	exeDir := filepath.Dir(exePath)

	repoRoot = filepath.Dir(exeDir)
	if filepath.Base(exeDir) == "server" || filepath.Base(exeDir) == "bin" {
		repoRoot = filepath.Dir(exeDir)
	}

	// Fallback: use working directory
	if !isVideoHubRepoRoot(repoRoot) {
		cwd, _ := os.Getwd()
		if isVideoHubRepoRoot(cwd) {
			repoRoot = cwd
		} else if filepath.Base(cwd) == "server" {
			repoRoot = filepath.Dir(cwd)
		}
	}
	if !isVideoHubRepoRoot(repoRoot) {
		for _, candidate := range videoHubRepoRootFallbacks() {
			if isVideoHubRepoRoot(candidate) {
				repoRoot = candidate
				break
			}
		}
	}

	initRuntimePaths()
}

func isVideoHubRepoRoot(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	if _, err := os.Stat(filepath.Join(path, "server", "generate_video_subtitle.py")); err != nil {
		return false
	}
	return true
}

func videoHubRepoRootFallbacks() []string {
	result := []string{}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		result = append(result, filepath.Join(home, "VideoHub"))
	}
	result = append(result, "/home/tao/VideoHub")
	return result
}

func initRuntimePaths() {
	runtimeDir = strings.TrimSpace(os.Getenv("VIDEOHUB_RUNTIME_DIR"))
	if runtimeDir == "" {
		runtimeDir = filepath.Join(repoRoot, "server", "runtime")
	}
	youtubeMediaDir = resolveYouTubeMediaDir()
	youtubeHostedMediaDir = youtubeMediaDir
	youtubeArchiveDir = resolveYouTubeArchiveDir()
	youtubeOtherArchiveDir = resolveOtherVideoArchiveDir()
	preMediaDir = filepath.Join(youtubeMediaDir, "preMedias")
	videoProcessingDir = filepath.Join(youtubeMediaDir, ".processing")
}

func resolveYouTubeMediaDir() string {
	if configured := os.Getenv("FOCUSLOCK_YOUTUBE_MEDIA_ROOT"); configured != "" {
		return configured
	}
	return filepath.Join(runtimeDir, "youtube")
}

func resolveYouTubeArchiveDir() string {
	if configured := os.Getenv("FOCUSLOCK_YOUTUBE_ARCHIVE_ROOT"); configured != "" {
		return configured
	}
	if configured := os.Getenv("FOCUSLOCK_YOUTUBE_HOSTED_ROOT"); configured != "" {
		return configured
	}
	return ""
}

func resolveOtherVideoArchiveDir() string {
	if configured := os.Getenv("FOCUSLOCK_OTHER_VIDEO_ARCHIVE_ROOT"); configured != "" {
		return configured
	}
	return ""
}

// ── Helpers ──
