package main

import (
	"net/url"
	"path/filepath"
	"strings"
)

const (
	videoLibraryRootRelative        = "video"
	videoIncoming115RootRelative    = "video/incoming/115"
	videoArchive115RootRelative     = "video/library/archive115"
	videoYoutubeLibraryRootRelative = "video/library/youtube"
	videoSourceProfileRootRelative  = "video/source_profiles"
	videoLegacyPreMediaRootRelative = "preMedias"

	videoSourceKindYouTubeSubscription = "youtube_subscription"
	videoSourceKindArchive115          = "archive115"
	videoStorageKindLocal              = "local"
	videoStorageKindAList              = "alist"
)

func withVideoLibraryMetadata(info videoInfo) videoInfo {
	relative := videoRecordRelativePath(info, info.RelativePath)
	info.CanonicalPath = firstNonBlank(strings.TrimSpace(info.CanonicalPath), relative)
	info.SourceKind = canonicalVideoSourceKind(info.SourceKind, relative, info.SourceURL)
	info.StorageKind = canonicalVideoStorageKind(info.StorageKind, info.SourceKind, relative)
	collectionID, collectionTitle := videoLibraryCollection(info, relative)
	info.CollectionID = firstNonBlank(strings.TrimSpace(info.CollectionID), collectionID)
	info.CollectionTitle = firstNonBlank(strings.TrimSpace(info.CollectionTitle), collectionTitle)
	info.Assets = videoLibraryAssets(info, relative)
	return info
}

func canonicalVideoSourceKind(sourceKind string, relative string, sourceURL string) string {
	sourceKind = strings.TrimSpace(sourceKind)
	switch sourceKind {
	case videoSourceKindArchive115:
		return videoSourceKindArchive115
	case "other_video":
		return videoSourceKindArchive115
	case videoSourceKindYouTubeSubscription:
		return videoSourceKindYouTubeSubscription
	}
	relative = cleanAListRelativePath(relative)
	if isArchive115RelativePath(relative) || isOneOneFiveSourceURL(sourceURL) {
		return videoSourceKindArchive115
	}
	if isYouTubeSubscriptionRelativePath(relative) || looksLikeYouTubeSourceURL(sourceURL) {
		return videoSourceKindYouTubeSubscription
	}
	return strings.TrimSpace(sourceKind)
}

func canonicalVideoStorageKind(storageKind string, sourceKind string, relative string) string {
	storageKind = strings.TrimSpace(storageKind)
	if storageKind != "" {
		return storageKind
	}
	relative = cleanAListRelativePath(relative)
	if sourceKind == videoSourceKindArchive115 || isArchive115RelativePath(relative) || isYouTubeSubscriptionRelativePath(relative) {
		return videoStorageKindAList
	}
	return videoStorageKindLocal
}

func isArchive115RelativePath(relative string) bool {
	relative = cleanAListRelativePath(relative)
	return strings.HasPrefix(relative, videoArchive115RootRelative+"/")
}

func isYouTubeSubscriptionRelativePath(relative string) bool {
	relative = cleanAListRelativePath(relative)
	return strings.HasPrefix(relative, videoYoutubeLibraryRootRelative+"/")
}

func isVideoSourceProfileRelativePath(relative string) bool {
	relative = cleanAListRelativePath(relative)
	return strings.HasPrefix(relative, videoSourceProfileRootRelative+"/")
}

func looksLikeYouTubeSourceURL(sourceURL string) bool {
	value := strings.ToLower(strings.TrimSpace(sourceURL))
	return strings.Contains(value, "youtube.com/") || strings.Contains(value, "youtu.be/")
}

func videoLibraryCollection(info videoInfo, relative string) (string, string) {
	switch canonicalVideoSourceKind(info.SourceKind, relative, info.SourceURL) {
	case videoSourceKindArchive115:
		id := archive115CollectionID(relative)
		if id == "" {
			id = localLibrarySourceSlug(info.SourceURL)
		}
		title := firstNonBlank(strings.TrimSpace(info.SourceTitle), id)
		return id, title
	case videoSourceKindYouTubeSubscription:
		id := youtubeLibraryCollectionFromInfoRelative(info, relative)
		if id == "" {
			id = videoSourceBucketName(info.SourceURL)
		}
		title := firstNonBlank(youtubeLibraryCollectionFromInfoRelative(info, relative), strings.TrimSpace(info.SourceTitle), strings.TrimSpace(info.Uploader), id)
		return id, title
	default:
		id := normalizeVideoSourceURL(info.SourceURL)
		title := firstNonBlank(strings.TrimSpace(info.SourceTitle), strings.TrimSpace(info.Uploader), id)
		return id, title
	}
}

func archive115CollectionID(relative string) string {
	relative = cleanAListRelativePath(relative)
	if relative == "" {
		return ""
	}
	parts := strings.Split(relative, "/")
	if len(parts) >= 4 && strings.Join(parts[:3], "/") == videoArchive115RootRelative {
		return parts[3]
	}
	return ""
}

func localLibrarySourceSlug(sourceURL string) string {
	sourceURL = strings.TrimSpace(sourceURL)
	if sourceURL == "" {
		return ""
	}
	parsed, err := url.Parse(sourceURL)
	if err != nil && !strings.Contains(sourceURL, "://") {
		parsed, err = url.Parse("https://" + sourceURL)
	}
	if err != nil {
		return ""
	}
	path := strings.Trim(parsed.Path, "/")
	if path == "" {
		return ""
	}
	segments := strings.Split(path, "/")
	if len(segments) >= 2 && segments[0] == "library" {
		return segments[len(segments)-1]
	}
	return ""
}

func videoLibraryAssets(info videoInfo, relative string) []videoAsset {
	sourceKind := canonicalVideoSourceKind(info.SourceKind, relative, info.SourceURL)
	storageKind := canonicalVideoStorageKind(info.StorageKind, sourceKind, relative)
	assets := []videoAsset{}
	add := func(kind string, primary string, candidates []string, fallbackPath string) {
		asset := videoLibraryAsset(kind, storageKind, sourceKind, primary, candidates, fallbackPath)
		if asset.Kind != "" {
			assets = append(assets, asset)
		}
	}
	add("video", info.VideoURL, info.VideoURLCandidates, relative)
	if strings.TrimSpace(info.OriginalVideoURL) != "" {
		add("original", info.OriginalVideoURL, nil, "")
	}
	if strings.TrimSpace(info.PlayableVideoURL) != "" {
		add("playable", info.PlayableVideoURL, nil, "")
	}
	add("thumbnail", info.ThumbnailURL, info.ThumbnailURLCandidates, fallbackAListResourcePath(info, "thumbnail", ""))
	add("info", info.InfoURL, info.InfoURLCandidates, fallbackAListResourcePath(info, "info", ""))
	if info.SourceAvatarURL != "" || len(info.SourceAvatarURLCandidates) > 0 {
		add("avatar", info.SourceAvatarURL, info.SourceAvatarURLCandidates, "")
	}
	for _, subtitle := range info.Subtitles {
		add("subtitle", subtitle.URL, subtitle.URLCandidates, fallbackAListResourcePath(info, "subtitle", subtitle.Format))
	}
	return assets
}

func fallbackAListResourcePath(info videoInfo, kind string, format string) string {
	relative := videoRecordRelativePath(info, info.RelativePath)
	if relative == "" || !isArchive115RelativePath(relative) && !isYouTubeSubscriptionRelativePath(relative) {
		return ""
	}
	dir := filepath.ToSlash(filepath.Dir(relative))
	if dir == "." || dir == "" {
		return ""
	}
	stem := strings.TrimSuffix(filepath.Base(relative), filepath.Ext(relative))
	switch kind {
	case "thumbnail":
		if !info.HasThumbnail {
			return ""
		}
		return joinAListRelative(dir, stem+".jpg")
	case "subtitle":
		if !info.HasSubtitle {
			return ""
		}
		ext := strings.Trim(strings.ToLower(format), ". ")
		if ext == "" {
			ext = "vtt"
		}
		return joinAListRelative(dir, stem+"."+ext)
	case "info":
		return ""
	default:
		return ""
	}
}

func videoLibraryAsset(kind string, storageKind string, sourceKind string, primary string, candidates []string, fallbackPath string) videoAsset {
	paths := []string{}
	urls := []string{}
	for _, value := range append([]string{primary}, candidates...) {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if path := alistVideoRelativePathFromURL(value); path != "" {
			paths = append(paths, path)
		} else if cleaned := cleanAListRelativePath(value); isVideoLibraryResourcePath(cleaned) {
			paths = append(paths, cleaned)
		}
		if sourceKind != videoSourceKindArchive115 {
			urls = append(urls, value)
		}
	}
	if fallbackPath != "" {
		paths = append(paths, cleanAListRelativePath(fallbackPath))
	}
	paths = uniqueNonBlank(paths)
	urls = uniqueNonBlank(urls)
	if len(paths) == 0 && len(urls) == 0 {
		return videoAsset{}
	}
	asset := videoAsset{
		Kind:        kind,
		StorageKind: storageKind,
	}
	if len(paths) > 0 {
		asset.Path = paths[0]
	}
	if len(urls) > 0 {
		asset.URL = urls[0]
		asset.Candidates = urls
	}
	return asset
}

func isVideoLibraryResourcePath(relative string) bool {
	relative = cleanAListRelativePath(relative)
	return filepath.Ext(relative) != "" &&
		(isArchive115RelativePath(relative) ||
			isYouTubeSubscriptionRelativePath(relative) ||
			isVideoSourceProfileRelativePath(relative))
}
