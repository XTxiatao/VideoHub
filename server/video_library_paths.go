package main

import (
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

const maxVideoLibraryPathNameRunes = 96

func youtubeLibraryCollectionFromRelative(relative string) string {
	relative = cleanAListRelativePath(relative)
	if relative == "" || !strings.HasPrefix(relative, videoYoutubeLibraryRootRelative+"/") {
		return ""
	}
	parts := strings.Split(relative, "/")
	if len(parts) < 4 || strings.Join(parts[:3], "/") != videoYoutubeLibraryRootRelative {
		return ""
	}
	return strings.TrimSpace(parts[3])
}

func youtubeLibraryCollectionFromInfoRelative(info videoInfo, relative string) string {
	collection := youtubeLibraryCollectionFromRelative(relative)
	if collection == "" {
		return ""
	}
	if collection == videoSourceBucketName(info.SourceURL) {
		return ""
	}
	parts := strings.Split(cleanAListRelativePath(relative), "/")
	if len(parts) >= 5 && strings.TrimSpace(info.ID) != "" && parts[4] == strings.TrimSpace(info.ID) {
		return ""
	}
	return collection
}

func youtubeLibraryStandardAssets(info videoInfo, current publishedAListVideoAssets, forceIDSuffix bool) publishedAListVideoAssets {
	collectionTitle := info.CollectionTitle
	if strings.TrimSpace(collectionTitle) == videoSourceBucketName(info.SourceURL) && strings.TrimSpace(info.SourceTitle) != "" {
		collectionTitle = ""
	}
	collectionName := safeVideoLibraryPathName(
		firstNonBlank(collectionTitle, info.SourceTitle, info.Uploader, videoSourceBucketName(info.SourceURL)),
		"YouTube",
	)
	shortID := shortVideoLibraryID(info.ID)
	videoName := safeVideoLibraryPathName(firstNonBlank(info.Title, info.ID), "untitled")
	if forceIDSuffix && shortID != "" && !strings.Contains(strings.ToLower(videoName), strings.ToLower(shortID)) {
		videoName = truncateVideoLibraryPathName(videoName+" - "+shortID, maxVideoLibraryPathNameRunes)
	}
	videoExt := aListPathExtensionOrDefault(current.VideoRelative, ".mp4")
	thumbnailExt := aListPathExtensionOrDefault(current.ThumbnailRelative, ".jpg")
	subtitleExt := aListPathExtensionOrDefault(current.SubtitleRelative, ".vtt")
	if current.SubtitleFormat != "" && subtitleExt == ".vtt" {
		subtitleExt = "." + strings.TrimPrefix(strings.ToLower(strings.TrimSpace(current.SubtitleFormat)), ".")
	}
	dir := path.Join(videoYoutubeLibraryRootRelative, collectionName, videoName)
	return publishedAListVideoAssets{
		VideoRelative:     path.Join(dir, videoName+videoExt),
		ThumbnailRelative: path.Join(dir, videoName+thumbnailExt),
		SubtitleRelative:  path.Join(dir, videoName+subtitleExt),
		SubtitleLanguage:  current.SubtitleLanguage,
		SubtitleFormat:    strings.TrimPrefix(strings.ToLower(subtitleExt), "."),
	}
}

func safeVideoLibraryPathName(value string, fallback string) string {
	value = firstNonBlank(value, fallback)
	var builder strings.Builder
	lastSpace := false
	for _, r := range strings.TrimSpace(value) {
		if isUnsafeVideoLibraryPathRune(r) {
			if !lastSpace {
				builder.WriteByte(' ')
				lastSpace = true
			}
			continue
		}
		if unicode.IsSpace(r) {
			if !lastSpace {
				builder.WriteByte(' ')
				lastSpace = true
			}
			continue
		}
		builder.WriteRune(r)
		lastSpace = false
	}
	cleaned := strings.TrimSpace(builder.String())
	cleaned = strings.Trim(cleaned, ".")
	cleaned = strings.TrimSpace(cleaned)
	if cleaned == "" && strings.TrimSpace(fallback) != "" && fallback != value {
		return safeVideoLibraryPathName(fallback, "untitled")
	}
	if cleaned == "" {
		cleaned = "untitled"
	}
	return truncateVideoLibraryPathName(cleaned, maxVideoLibraryPathNameRunes)
}

func isUnsafeVideoLibraryPathRune(r rune) bool {
	switch r {
	case '/', '\\', ':', '*', '?', '"', '<', '>', '|':
		return true
	default:
		return r < 32
	}
}

func truncateVideoLibraryPathName(value string, maxRunes int) string {
	value = strings.TrimSpace(value)
	if maxRunes <= 0 || utf8.RuneCountInString(value) <= maxRunes {
		return value
	}
	var builder strings.Builder
	count := 0
	for _, r := range value {
		if count >= maxRunes {
			break
		}
		builder.WriteRune(r)
		count++
	}
	return strings.TrimSpace(builder.String())
}

func shortVideoLibraryID(videoID string) string {
	videoID = strings.TrimSpace(videoID)
	if videoID == "" {
		return ""
	}
	if utf8.RuneCountInString(videoID) <= 8 {
		return videoID
	}
	var builder strings.Builder
	count := 0
	for _, r := range videoID {
		if count >= 8 {
			break
		}
		builder.WriteRune(r)
		count++
	}
	return builder.String()
}

func aListPathExtensionOrDefault(relative string, fallback string) string {
	ext := strings.ToLower(path.Ext(cleanAListRelativePath(relative)))
	if ext == "" || strings.Contains(ext, "/") {
		return fallback
	}
	return ext
}
