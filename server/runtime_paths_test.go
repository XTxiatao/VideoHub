package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestIsVideoHubRepoRootRequiresSubtitleRuntime(t *testing.T) {
	root := t.TempDir()
	if isVideoHubRepoRoot(root) {
		t.Fatal("empty directory must not be accepted as VideoHub root")
	}
	if err := os.MkdirAll(filepath.Join(root, "server"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "server", "generate_video_subtitle.py"), []byte("# test\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !isVideoHubRepoRoot(root) {
		t.Fatal("repository containing server/generate_video_subtitle.py was not accepted")
	}
}
