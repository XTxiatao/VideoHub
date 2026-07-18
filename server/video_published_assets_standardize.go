package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
)

func standardizeLocalYouTubePublishedAssets(ctx context.Context, dir string, info videoInfo, assets publishedAListVideoAssets) (string, publishedAListVideoAssets, error) {
	if canonicalVideoSourceKind(info.SourceKind, assets.VideoRelative, info.SourceURL) != videoSourceKindYouTubeSubscription {
		return dir, assets, nil
	}
	target := youtubeLibraryStandardAssets(info, assets, false)
	if !samePublishedAListVideoAssets(assets, target) && publishedAssetTargetConflicts(ctx, assets, target) {
		target = youtubeLibraryStandardAssets(info, assets, true)
	}
	if samePublishedAListVideoAssets(assets, target) {
		return dir, assets, nil
	}
	for _, pair := range [][2]string{
		{assets.VideoRelative, target.VideoRelative},
		{assets.ThumbnailRelative, target.ThumbnailRelative},
		{assets.SubtitleRelative, target.SubtitleRelative},
	} {
		if err := moveLocalPublishedAsset(pair[0], pair[1]); err != nil {
			return dir, assets, err
		}
	}
	targetDir, ok := localDirForAListRelative(filepath.ToSlash(filepath.Dir(target.VideoRelative)))
	if !ok {
		return dir, target, fmt.Errorf("standardized local dir missing path=%s", target.VideoRelative)
	}
	log.Printf("[YOUTUBE][PUBLISH] standardized local assets id=%s from=%s to=%s", info.ID, assets.VideoRelative, target.VideoRelative)
	return targetDir, target, nil
}

func samePublishedAListVideoAssets(left publishedAListVideoAssets, right publishedAListVideoAssets) bool {
	return cleanAListRelativePath(left.VideoRelative) == cleanAListRelativePath(right.VideoRelative) &&
		cleanAListRelativePath(left.ThumbnailRelative) == cleanAListRelativePath(right.ThumbnailRelative) &&
		cleanAListRelativePath(left.SubtitleRelative) == cleanAListRelativePath(right.SubtitleRelative)
}

func publishedAssetTargetConflicts(ctx context.Context, current publishedAListVideoAssets, target publishedAListVideoAssets) bool {
	for _, pair := range [][2]string{
		{current.VideoRelative, target.VideoRelative},
		{current.ThumbnailRelative, target.ThumbnailRelative},
		{current.SubtitleRelative, target.SubtitleRelative},
	} {
		source := cleanAListRelativePath(pair[0])
		destination := cleanAListRelativePath(pair[1])
		if source == "" || destination == "" || source == destination {
			continue
		}
		if localPublishedAssetExists(destination, source) || aListRelativeFileExists(ctx, destination) {
			return true
		}
	}
	return false
}

func localPublishedAssetExists(targetRelative string, sourceRelative string) bool {
	targetPath, ok := localMediaPathForAListRelative(targetRelative)
	if !ok {
		return false
	}
	sourcePath, sourceOK := localMediaPathForAListRelative(sourceRelative)
	return !sourceOK || !sameFilesystemPath(targetPath, sourcePath)
}

func aListRelativeFileExists(ctx context.Context, relative string) bool {
	_, err := verifyAListNonEmptyRelative(ctx, relative)
	return err == nil
}

func moveLocalPublishedAsset(sourceRelative string, targetRelative string) error {
	sourceRelative = cleanAListRelativePath(sourceRelative)
	targetRelative = cleanAListRelativePath(targetRelative)
	if sourceRelative == "" || targetRelative == "" || sourceRelative == targetRelative {
		return nil
	}
	sourcePath, ok := localMediaPathForAListRelative(sourceRelative)
	if !ok {
		return fmt.Errorf("local published asset missing source=%s", sourceRelative)
	}
	root, ok := localMediaRootForPath(sourcePath)
	if !ok {
		return fmt.Errorf("local published asset outside media roots source=%s local=%s", sourceRelative, sourcePath)
	}
	targetPath := filepath.Join(root, filepath.FromSlash(targetRelative))
	if sameFilesystemPath(sourcePath, targetPath) {
		return nil
	}
	if stat, err := os.Stat(targetPath); err == nil {
		if stat.IsDir() {
			return fmt.Errorf("local published target is dir target=%s", targetPath)
		}
		return fmt.Errorf("local published target already exists target=%s", targetPath)
	}
	if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
		return err
	}
	if err := os.Rename(sourcePath, targetPath); err == nil {
		return nil
	}
	if err := copyFileIfChanged(sourcePath, targetPath); err != nil {
		return err
	}
	return os.Remove(sourcePath)
}

func localMediaRootForPath(localPath string) (string, bool) {
	localAbs, err := filepath.Abs(strings.TrimSpace(localPath))
	if err != nil || localAbs == "" {
		return "", false
	}
	for _, root := range uniqueNonBlank([]string{youtubeMediaDir, youtubeHostedMediaDir}) {
		rootAbs, rootErr := filepath.Abs(root)
		if rootErr != nil || rootAbs == "" {
			continue
		}
		relative, relErr := filepath.Rel(rootAbs, localAbs)
		if relErr == nil && relative != "." && !strings.HasPrefix(filepath.ToSlash(relative), "../") {
			return rootAbs, true
		}
	}
	return "", false
}

func localDirForAListRelative(relative string) (string, bool) {
	relative = cleanAListRelativePath(relative)
	if relative == "" {
		return "", false
	}
	for _, root := range uniqueNonBlank([]string{youtubeMediaDir, youtubeHostedMediaDir}) {
		dir := filepath.Join(root, filepath.FromSlash(relative))
		if stat, err := os.Stat(dir); err == nil && stat.IsDir() {
			return dir, true
		}
	}
	return "", false
}
