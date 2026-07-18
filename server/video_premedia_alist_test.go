package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestStandardPreMediaSeriesSlug(t *testing.T) {
	tests := []struct {
		name string
		want string
	}{
		{"BoJack Horseman (2014) S03", "bojack-horseman-s03"},
		{"Rick and Morty Season 8", "rick-and-morty-s08"},
		{"半泽直树1", "半泽直树-s01"},
		{"半泽直树 第2季", "半泽直树-s02"},
		{"深夜食堂 第十季", "深夜食堂-s10"},
		// Japanese kana must survive the blocklist (regression for the whitelist bug
		// that collapsed 響け！ユーフォニアム-s01 down to 響-s01).
		{"響け！ユーフォニアム-s01", "響け！ユーフォニアム-s01"},
		{"劇場版 響け！ユーフォニアム～北宇治高校吹奏楽部へようこそ～", "劇場版-響け！ユーフォニアム～北宇治高校吹奏楽部へようこそ～"},
		{"無職転生 〜異世界に行ったら本気だす〜 第1季", "無職転生-〜異世界に行ったら本気だす〜-s01"},
		// Korean Hangul also survives (no script whitelist).
		{"오징어게임 Season 1", "오징어게임-s01"},
	}
	for _, tt := range tests {
		if got := standardPreMediaSeriesSlug(tt.name); got != tt.want {
			t.Fatalf("standardPreMediaSeriesSlug(%q)=%q want %q", tt.name, got, tt.want)
		}
	}
}

func TestSafeMediaFileStemBlocklist(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		// Unsafe path/URL characters collapse to a single dash.
		{"Series/Name: Special?", "series-name-special"},
		{"a\\b*c?d\"e<f>g|h", "a-b-c-d-e-f-g-h"},
		// Whitespace collapses to a single dash, leading/trailing trimmed.
		{"  Hello   World  ", "hello-world"},
		// ASCII lowercase + digits pass through.
		{"ABC123 def", "abc123-def"},
		// CJK ideographs pass through.
		{"半泽直树", "半泽直树"},
		// Japanese kana + full-width punctuation pass through (the bug fix).
		{"響け！ユーフォニアム", "響け！ユーフォニアム"},
		{"涼宮ハルヒの憂鬱", "涼宮ハルヒの憂鬱"},
		// Korean Hangul passes through.
		{"오징어게임", "오징어게임"},
		// Control characters are stripped to a dash.
		{"a\x00b\x01c", "a-b-c"},
		// Only-unsafe input collapses to empty.
		{"///", ""},
	}
	for _, tt := range tests {
		if got := safeMediaFileStem(tt.input); got != tt.want {
			t.Fatalf("safeMediaFileStem(%q)=%q want %q", tt.input, got, tt.want)
		}
	}
}

func TestRenameOneOneFiveEpisodeSlugBuildsExpectedPaths(t *testing.T) {
	// Verifies the relative-path math used by the rename helper without touching
	// AList or the DB: oldSlug=響-s01 -> newSlug=響け！ユーフォニアム-s01.
	oldSlug := "響-s01"
	originalName := "響け！ユーフォニアム-s01"
	newSlug := standardPreMediaSeriesSlug(originalName)
	if newSlug != "響け！ユーフォニアム-s01" {
		t.Fatalf("newSlug=%q", newSlug)
	}
	if newSlug == oldSlug {
		t.Fatalf("newSlug should differ from oldSlug")
	}
	oldVideoID := standardPreMediaEpisodeID(oldSlug, 2)
	if oldVideoID != "響-s01-ep02" {
		t.Fatalf("oldVideoID=%q", oldVideoID)
	}
	newEpisodeID := standardPreMediaEpisodeID(newSlug, 2)
	if newEpisodeID != "響け！ユーフォニアム-s01-ep02" {
		t.Fatalf("newEpisodeID=%q", newEpisodeID)
	}
	newVideoRelative := joinAListRelative(videoArchive115RootRelative, newSlug, newEpisodeID, newEpisodeID+".mkv")
	want := "video/library/archive115/響け！ユーフォニアム-s01/響け！ユーフォニアム-s01-ep02/響け！ユーフォニアム-s01-ep02.mkv"
	if newVideoRelative != want {
		t.Fatalf("newVideoRelative=%q want %q", newVideoRelative, want)
	}
}

func TestPreMediaEpisodeIDUsesOnlySeriesAndEpisodeNumber(t *testing.T) {
	if got := standardPreMediaEpisodeID("bojack-horseman-s03", 5); got != "bojack-horseman-s03-ep05" {
		t.Fatalf("episode id=%q", got)
	}
	if got := localEpisodeVideoID("半泽直树-s02", "半泽直树.S02E03.mkv", 11); got != "半泽直树-s02-ep03" {
		t.Fatalf("local parsed episode id=%q", got)
	}
	if got := localEpisodeVideoID("半泽直树-s02", "very-long-source-filename.mkv", 11); got != "半泽直树-s02-ep12" {
		t.Fatalf("local episode id=%q", got)
	}
}

func TestGenerateAListEpisodeSubtitleLocalSkipsASRWhenGeneratedSubtitlesDisabled(t *testing.T) {
	t.Setenv("FOCUSLEARNING_GENERATE_MISSING_SUBTITLES", "false")
	target := alistEpisodeTarget{
		EpisodeID:     "series-s01-ep01",
		VideoRelative: "video/library/archive115/series-s01/series-s01-ep01/series-s01-ep01.mkv",
	}
	_, _, _, err := generateAListEpisodeSubtitleLocal(target, "unused", embeddedMediaInfo{HasAudio: true}, "en", videoInfo{}, t.TempDir())
	if err == nil {
		t.Fatal("expected generated_subtitles_disabled error")
	}
	if !strings.Contains(err.Error(), "generated_subtitles_disabled") {
		t.Fatalf("err=%v", err)
	}
}

func TestChooseAListEpisodeSidecarSubtitleMatchesVideoFileName(t *testing.T) {
	target := alistEpisodeTarget{
		SeriesSlug:    "show-s01",
		EpisodeNumber: 1,
		EpisodeID:     "show-s01-ep01",
		VideoRelative: "video/library/archive115/show-s01/show-s01-ep01/show-s01-ep01.mkv",
	}
	entries := []alistListEntry{
		{Name: "Show.S01E02.zh.srt", Size: 100},
		{Name: "Show.S01E01.zh.ass", Size: 100},
		{Name: "Show.S01E01.zh.srt", Size: 100},
		{Name: "Show.S01E01.zh.vtt", Size: 100},
	}
	got, ok := chooseAListEpisodeSidecarSubtitle("video/incoming/115/Show S01/Show.S01E01.mkv", target, "video/incoming/115/Show S01", entries)
	if !ok {
		t.Fatal("expected matching sidecar subtitle")
	}
	if got.Relative != "video/incoming/115/Show S01/Show.S01E01.zh.srt" || got.Format != "srt" {
		t.Fatalf("candidate=%+v", got)
	}
}

func TestChooseAListEpisodeSidecarSubtitleAcceptsTextFormatsOnly(t *testing.T) {
	target := alistEpisodeTarget{
		SeriesSlug:    "show-s01",
		EpisodeNumber: 1,
		EpisodeID:     "show-s01-ep01",
		VideoRelative: "video/library/archive115/show-s01/show-s01-ep01/show-s01-ep01.mkv",
	}
	entries := []alistListEntry{
		{Name: "show-s01-ep01.idx", Size: 100},
		{Name: "show-s01-ep01.ass", Size: 100},
		{Name: "notes.txt", Size: 100},
	}
	got, ok := chooseAListEpisodeSidecarSubtitle(target.VideoRelative, target, filepath.ToSlash(filepath.Dir(target.VideoRelative)), entries)
	if !ok {
		t.Fatal("expected ASS sidecar subtitle")
	}
	if got.Relative != "video/library/archive115/show-s01/show-s01-ep01/show-s01-ep01.ass" || aListSidecarSubtitlePublishFormat(got.Format) != "srt" {
		t.Fatalf("candidate=%+v publishFormat=%q", got, aListSidecarSubtitlePublishFormat(got.Format))
	}
}

func TestPublishedEpisodeSubtitleNameIdentifiesOldStandardOutputs(t *testing.T) {
	target := alistEpisodeTarget{
		EpisodeID:     "進撃の巨人-s01-ep03",
		VideoRelative: "video/library/archive115/進撃の巨人-s01/進撃の巨人-s01-ep03/進撃の巨人-s01-ep03.mkv",
	}
	for _, name := range []string{
		"進撃の巨人-s01-ep03.vtt",
		"進撃の巨人-s01-ep03.srt",
		"進撃の巨人-s01-ep03.vtt.vtt",
		"進撃の巨人-s01-ep03.clean.vtt",
	} {
		if !isAListPublishedEpisodeSubtitleName(name, target) {
			t.Fatalf("%s should be treated as a published subtitle output", name)
		}
	}
	for _, name := range []string{
		"進撃の巨人.S01E03.ja.srt",
		"進撃の巨人-s01-ep03.ass",
	} {
		if isAListPublishedEpisodeSubtitleName(name, target) {
			t.Fatalf("%s should remain eligible as an original sidecar subtitle", name)
		}
	}
}

func TestForcedSubtitleRepairSidecarSelectionSkipsPublishedOutputs(t *testing.T) {
	target := alistEpisodeTarget{
		SeriesSlug:    "進撃の巨人-s01",
		EpisodeNumber: 3,
		EpisodeID:     "進撃の巨人-s01-ep03",
		VideoRelative: "video/library/archive115/進撃の巨人-s01/進撃の巨人-s01-ep03/進撃の巨人-s01-ep03.mkv",
	}
	entries := []alistListEntry{
		{Name: "進撃の巨人-s01-ep03.vtt.vtt", Size: 100},
		{Name: "進撃の巨人-s01-ep03.clean.vtt", Size: 100},
		{Name: "進撃の巨人.S01E03.ja.srt", Size: 100},
	}
	filtered := make([]alistListEntry, 0, len(entries))
	for _, entry := range entries {
		if !isAListPublishedEpisodeSubtitleName(entry.Name, target) {
			filtered = append(filtered, entry)
		}
	}
	got, ok := chooseAListEpisodeSidecarSubtitle(target.VideoRelative, target, filepath.ToSlash(filepath.Dir(target.VideoRelative)), filtered)
	if !ok {
		t.Fatal("expected original sidecar subtitle")
	}
	if got.Name != "進撃の巨人.S01E03.ja.srt" {
		t.Fatalf("candidate=%+v", got)
	}
}

func TestSubtitleRepairQueueFiltersRowsWithoutIncludeRest(t *testing.T) {
	rows := []oneOneFiveSubtitleRepairRow{
		{Info: videoInfo{ID: "進撃の巨人-s01-ep01", RelativePath: "video/library/archive115/進撃の巨人-s01/進撃の巨人-s01-ep01/進撃の巨人-s01-ep01.mkv"}},
		{Info: videoInfo{ID: "進撃の巨人-s01-ep02", RelativePath: "video/library/archive115/進撃の巨人-s01/進撃の巨人-s01-ep02/進撃の巨人-s01-ep02.mkv"}},
	}
	got := sortOneOneFiveSubtitleRepairRows(rows, oneOneFiveAssetRepairQueueConfig{Entries: []string{"進撃の巨人-s01-ep01"}})
	if len(got) != 1 || got[0].Info.ID != "進撃の巨人-s01-ep01" {
		t.Fatalf("filtered rows=%+v", got)
	}
}

func TestChooseAListEpisodeTimelineSidecarBySourceVideoSizeAcceptsAnyLanguage(t *testing.T) {
	entries := []alistListEntry{
		{Name: "[DMG] Shingeki [18][1080p].mkv", Size: 1944412981},
		{Name: "[DMG] Shingeki [18][1080p].en.srt", Size: 33263},
		{Name: "[DMG] Shingeki [18][1080p].fr.ass", Size: 33263},
		{Name: "[DMG] Shingeki [17][1080p].zh.srt", Size: 31078},
	}
	got, ok := chooseAListEpisodeTimelineSidecarBySourceVideoSize("[DMG] Shingeki", 1944412981, entries)
	if !ok {
		t.Fatal("expected timeline sidecar")
	}
	if got.Name != "[DMG] Shingeki [18][1080p].en.srt" {
		t.Fatalf("candidate=%+v", got)
	}
	if got.Relative != "[DMG] Shingeki/[DMG] Shingeki [18][1080p].en.srt" || got.Format != "srt" {
		t.Fatalf("candidate path/format=%+v", got)
	}
}

func TestRegisteredTimelineSubtitleCandidateUsesCurrentSubtitleURL(t *testing.T) {
	target := alistEpisodeTarget{
		EpisodeID:     "進撃の巨人-s01-ep01",
		VideoRelative: "video/library/archive115/進撃の巨人-s01/進撃の巨人-s01-ep01/進撃の巨人-s01-ep01.mkv",
	}
	info := videoInfo{
		ID:          target.EpisodeID,
		SubtitleURL: "video/library/archive115/進撃の巨人-s01/進撃の巨人-s01-ep01/進撃の巨人-s01-ep01.srt",
	}
	got, ok := registeredTimelineSubtitleCandidate(info, target)
	if !ok {
		t.Fatal("expected current registered subtitle to be usable as a timeline source")
	}
	if got.Relative != info.SubtitleURL || got.Format != "srt" || got.Name != "進撃の巨人-s01-ep01.srt" {
		t.Fatalf("candidate=%+v", got)
	}
}

func TestSelectTimelineEmbeddedTextSubtitleAcceptsAnyExtractableLanguage(t *testing.T) {
	info := embeddedMediaInfo{
		Subtitles: []embeddedSubtitleTrack{
			{Index: 3, Language: "eng", Codec: "subrip"},
			{Index: 4, Language: "chi", Codec: "ass"},
		},
	}
	got := selectTimelineEmbeddedTextSubtitle(info, "ja")
	if got == nil {
		t.Fatal("expected embedded subtitle to be usable as a timeline reference")
	}
	if got.Index != 3 || got.Language != "eng" {
		t.Fatalf("track=%+v want English text subtitle first", got)
	}
}

func TestPreMediaSubtitlePreparationUsesSidecarTimelineWhenDirectSubtitleLanguagesDoNotMatch(t *testing.T) {
	originalList := listAListRelative
	originalASR := generateAListASRSubtitleRun
	originalRebuild := rebuildSidecarTimelineSubtitleWithASRRun
	t.Cleanup(func() {
		listAListRelative = originalList
		generateAListASRSubtitleRun = originalASR
		rebuildSidecarTimelineSubtitleWithASRRun = originalRebuild
	})

	listAListRelative = func(ctx context.Context, relative string) ([]alistListEntry, error) {
		if relative != "preMedias/Japanese/涼宮ハルヒの憂鬱-2009" {
			return nil, assertError("unexpected list path: " + relative)
		}
		return []alistListEntry{{Name: "涼宮ハルヒの憂鬱-2009-ep04.srt", Size: 180}}, nil
	}
	webdav := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || !strings.HasSuffix(r.URL.Path, "/涼宮ハルヒの憂鬱-2009-ep04.srt") {
			t.Fatalf("unexpected webdav request method=%s path=%s", r.Method, r.URL.Path)
		}
		_, _ = w.Write([]byte("1\n00:00:00,000 --> 00:00:01,000\n这是中文字幕时间轴。\n\n2\n00:00:02,000 --> 00:00:03,000\n这些中文内容应被拒绝直接作为日语字幕。\n"))
	}))
	defer webdav.Close()
	t.Setenv("FOCUSLOCK_ALIST_BASE_URL", webdav.URL)
	t.Setenv("FOCUSLOCK_ALIST_ROOT", "/115/FocusLock")
	t.Setenv("FOCUSLOCK_ALIST_USERNAME", "tester")
	t.Setenv("FOCUSLOCK_ALIST_PASSWORD", "secret")
	generateAListASRSubtitleRun = func(videoURL string, dir string, episodeID string, sourceLanguage string, mediaInfo embeddedMediaInfo, info videoInfo) (string, string, error) {
		if sourceLanguage != "ja" {
			t.Fatalf("sourceLanguage=%q want ja", sourceLanguage)
		}
		path := filepath.Join(dir, "asr.vtt")
		return path, "asr", os.WriteFile(path, []byte("WEBVTT\n\n00:00:00.000 --> 00:00:01.000\n日本語\n"), 0o644)
	}
	rebuildSidecarTimelineSubtitleWithASRRun = func(sidecarPath string, asrPath string, info videoInfo, sourceLanguage string) (string, string, error) {
		if sourceLanguage != "ja" {
			t.Fatalf("sourceLanguage=%q want ja", sourceLanguage)
		}
		timelineData, err := os.ReadFile(sidecarPath)
		if err != nil {
			t.Fatalf("read timeline: %v", err)
		}
		if !strings.Contains(string(timelineData), "中文字幕时间轴") {
			t.Fatalf("timeline=%q", string(timelineData))
		}
		return "WEBVTT\n\n00:00:00.000 --> 00:00:01.000\n日本語の再構成字幕\n", "timeline_agent", nil
	}

	source := alistPreMediaVideo{
		SeriesName:     "涼宮ハルヒの憂鬱-2009",
		SourceRelative: "preMedias/Japanese/涼宮ハルヒの憂鬱-2009/涼宮ハルヒの憂鬱-2009-ep04.mkv",
		Name:           "涼宮ハルヒの憂鬱-2009-ep04.mkv",
		LanguageHint:   "ja",
	}
	target := alistEpisodeTarget{
		SeriesName:    "涼宮ハルヒの憂鬱-2009",
		SeriesSlug:    "涼宮ハルヒの憂鬱-2009",
		EpisodeID:     "涼宮ハルヒの憂鬱-2009-ep04",
		VideoRelative: "video/library/archive115/涼宮ハルヒの憂鬱-2009/涼宮ハルヒの憂鬱-2009-ep04/涼宮ハルヒの憂鬱-2009-ep04.mkv",
	}
	mediaInfo := embeddedMediaInfo{
		HasAudio:    true,
		AudioTracks: []embeddedAudioTrack{{Index: 1, Language: "jpn"}},
	}

	subtitlePath, subtitleFormat, subtitleSource, err := prepareAListPreMediaEpisodeSubtitleLocal(context.Background(), source, target, "webdav://source", mediaInfo, "ja", t.TempDir())
	if err != nil {
		t.Fatalf("prepare subtitle: %v", err)
	}
	if subtitleFormat != "vtt" || subtitleSource != "timeline_agent" {
		t.Fatalf("format/source=%q/%q want vtt/timeline_agent", subtitleFormat, subtitleSource)
	}
	data, err := os.ReadFile(subtitlePath)
	if err != nil {
		t.Fatalf("read subtitle: %v", err)
	}
	if !strings.Contains(string(data), "日本語の再構成字幕") {
		t.Fatalf("subtitle=%q want rebuilt ASR text", string(data))
	}
}

func TestPreMediaSubtitlePreparationFallsBackToASRWhenOnlyEmbeddedTimelineExists(t *testing.T) {
	originalList := listAListRelative
	originalExtract := extractEmbeddedSubtitleRun
	originalASR := generateAListASRSubtitleRun
	t.Cleanup(func() {
		listAListRelative = originalList
		extractEmbeddedSubtitleRun = originalExtract
		generateAListASRSubtitleRun = originalASR
	})

	listAListRelative = func(ctx context.Context, relative string) ([]alistListEntry, error) {
		return nil, nil
	}
	extractEmbeddedSubtitleRun = func(videoURL string, dir string, episodeID string, track embeddedSubtitleTrack, language string) (string, error) {
		t.Fatalf("embedded timeline should not be extracted in automatic premedia flow")
		return "", nil
	}
	generateAListASRSubtitleRun = func(videoURL string, dir string, episodeID string, sourceLanguage string, mediaInfo embeddedMediaInfo, info videoInfo) (string, string, error) {
		if sourceLanguage != "ja" {
			t.Fatalf("sourceLanguage=%q want ja", sourceLanguage)
		}
		path := filepath.Join(dir, "asr.vtt")
		return path, "asr_codex", os.WriteFile(path, []byte("WEBVTT\n\n00:00:00.000 --> 00:00:01.000\n日本語\n"), 0o644)
	}

	source := alistPreMediaVideo{
		SeriesName:     "進撃の巨人 s03",
		SourceRelative: "preMedias/Japanese/進撃の巨人 s03/[DiabloTripleA] Attack on Titan - S03E01.mkv",
		Name:           "[DiabloTripleA] Attack on Titan - S03E01.mkv",
		LanguageHint:   "ja",
	}
	target := alistEpisodeTarget{
		SeriesName:    "進撃の巨人 s03",
		SeriesSlug:    "進撃の巨人-s03",
		EpisodeID:     "進撃の巨人-s03-ep01",
		VideoRelative: "video/library/archive115/進撃の巨人-s03/進撃の巨人-s03-ep01/進撃の巨人-s03-ep01.mkv",
	}
	mediaInfo := embeddedMediaInfo{
		HasAudio:    true,
		AudioTracks: []embeddedAudioTrack{{Index: 1, Language: "jpn"}},
		Subtitles:   []embeddedSubtitleTrack{{Index: 3, Language: "eng", Codec: "ass"}},
	}

	subtitlePath, subtitleFormat, subtitleSource, err := prepareAListPreMediaEpisodeSubtitleLocal(context.Background(), source, target, "webdav://source", mediaInfo, "ja", t.TempDir())
	if err != nil {
		t.Fatalf("prepare subtitle: %v", err)
	}
	if subtitleFormat != "vtt" || subtitleSource != "asr_codex" {
		t.Fatalf("format/source=%q/%q want vtt/asr_codex", subtitleFormat, subtitleSource)
	}
	data, err := os.ReadFile(subtitlePath)
	if err != nil {
		t.Fatalf("read subtitle: %v", err)
	}
	if !strings.Contains(string(data), "日本語") {
		t.Fatalf("subtitle=%q want ASR text", string(data))
	}
}

func TestStandardSubtitleLookupRequiresKnownTargetLanguage(t *testing.T) {
	if shouldFindAListEpisodeStandardSubtitle("") {
		t.Fatal("empty language should not allow direct sidecar registration")
	}
	if shouldFindAListEpisodeStandardSubtitle("und") {
		t.Fatal("und language should not allow direct sidecar registration")
	}
	if !shouldFindAListEpisodeStandardSubtitle("ja") {
		t.Fatal("known target language should allow direct sidecar registration")
	}
}

func TestResolveAListPreMediaSourceLanguageInfersJapaneseFromKana(t *testing.T) {
	source := alistPreMediaVideo{
		SeriesName:     "涼宮ハルヒの憂鬱-2009",
		SourceRelative: "preMedias/涼宮ハルヒの憂鬱-2009/20260629_063702-07eea829-yydm-11fans-melancholy-of-suzumiya-haruhi-bdrip-12-x264-aac-1280x720.mp4",
		Name:           "20260629_063702-07eea829-yydm-11fans-melancholy-of-suzumiya-haruhi-bdrip-12-x264-aac-1280x720.mp4",
	}
	target := alistEpisodeTarget{
		SeriesName:    "涼宮ハルヒの憂鬱-2009",
		SeriesSlug:    "涼宮ハルヒの憂鬱-2009",
		EpisodeID:     "涼宮ハルヒの憂鬱-2009-ep01",
		VideoRelative: "video/library/archive115/涼宮ハルヒの憂鬱-2009/涼宮ハルヒの憂鬱-2009-ep01/涼宮ハルヒの憂鬱-2009-ep01.mp4",
	}
	info := embeddedMediaInfo{
		HasAudio:      true,
		AudioLanguage: "und",
		AudioTracks:   []embeddedAudioTrack{{Index: 1, Language: "und"}},
	}
	if got := resolveAListEpisodeSourceLanguage(source, target, info); got != "ja" {
		t.Fatalf("language=%q want ja", got)
	}
}

func TestShouldProcessAListPreMediaTargetReplacesExistingEvenWhenSkipConfigured(t *testing.T) {
	originalSkip := processPreMediaSkipExisting
	t.Cleanup(func() {
		processPreMediaSkipExisting = originalSkip
		uncacheAListRawURL("/115/FocusLock/video/library/archive115/進撃の巨人 s04/[BeanSub] Shingeki no Kyojin [60].mkv")
	})

	target := alistEpisodeTarget{
		SeriesName:    "進撃の巨人 s04",
		SeriesSlug:    "進撃の巨人 s04",
		EpisodeID:     "archive115-existing",
		VideoRelative: "video/library/archive115/進撃の巨人 s04/[BeanSub] Shingeki no Kyojin [60].mkv",
	}
	source := alistPreMediaVideo{
		SeriesName:     "進撃の巨人 s04",
		SourceRelative: "video/incoming/115/進撃の巨人 s04/[BeanSub] Shingeki no Kyojin [60].mkv",
		Name:           "[BeanSub] Shingeki no Kyojin [60].mkv",
		Size:           1234,
	}
	alistRawURLCache.Lock()
	if alistRawURLCache.entries == nil {
		alistRawURLCache.entries = map[string]alistRawURLCacheEntry{}
	}
	alistRawURLCache.entries["/115/FocusLock/"+target.VideoRelative] = alistRawURLCacheEntry{
		rawURL:    "http://127.0.0.1/video.mkv",
		fileInfo:  alistFileInfo{Size: source.Size},
		expiresAt: time.Now().Add(time.Minute),
	}
	alistRawURLCache.Unlock()

	processPreMediaSkipExisting = true
	shouldProcess, err := shouldProcessAListPreMediaTarget(context.Background(), "進撃の巨人 s04", source, target)
	if err != nil {
		t.Fatalf("should process: %v", err)
	}
	if !shouldProcess {
		t.Fatal("existing target should be processed for replacement")
	}
}

func TestResolveAListPreMediaSourceLanguagePrefersProbedAudio(t *testing.T) {
	source := alistPreMediaVideo{SeriesName: "涼宮ハルヒの憂鬱-2009"}
	target := alistEpisodeTarget{SeriesName: "涼宮ハルヒの憂鬱-2009"}
	info := embeddedMediaInfo{
		HasAudio:      true,
		AudioLanguage: "eng",
		AudioTracks:   []embeddedAudioTrack{{Index: 1, Language: "eng"}},
	}
	if got := resolveAListEpisodeSourceLanguage(source, target, info); got != "en" {
		t.Fatalf("language=%q want en", got)
	}
}

func TestResolveAListPreMediaSourceLanguageInfersEnglishTitleWhenAudioUnknown(t *testing.T) {
	info := embeddedMediaInfo{
		HasAudio:      true,
		AudioLanguage: "und",
		AudioTracks:   []embeddedAudioTrack{{Index: 1, Language: "und"}},
	}
	tests := []struct {
		name   string
		source alistPreMediaVideo
		target alistEpisodeTarget
	}{
		{
			name: "line of duty",
			source: alistPreMediaVideo{
				SeriesName:     "Line of Duty S06",
				SourceRelative: "preMedias/Line of Duty S06/Line of Duty S06E01.mp4",
				Name:           "Line of Duty S06E01.mp4",
			},
			target: alistEpisodeTarget{
				SeriesName:    "Line of Duty S06",
				SeriesSlug:    "line-of-duty-s06",
				EpisodeID:     "line-of-duty-s06-ep01",
				VideoRelative: "video/library/archive115/line-of-duty-s06/line-of-duty-s06-ep01/line-of-duty-s06-ep01.mp4",
			},
		},
		{
			name: "south park",
			source: alistPreMediaVideo{
				SeriesName:     "South Park S26",
				SourceRelative: "preMedias/South Park S26/South Park S26E01.mp4",
				Name:           "South Park S26E01.mp4",
			},
			target: alistEpisodeTarget{
				SeriesName:    "South Park S26",
				SeriesSlug:    "south-park-s26",
				EpisodeID:     "south-park-s26-ep01",
				VideoRelative: "video/library/archive115/south-park-s26/south-park-s26-ep01/south-park-s26-ep01.mp4",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := resolveAListEpisodeSourceLanguage(tt.source, tt.target, info); got != "en" {
				t.Fatalf("language=%q want en", got)
			}
		})
	}
}

func TestResolveAListPreMediaSourceLanguageDoesNotGuessHanOnly(t *testing.T) {
	source := alistPreMediaVideo{SeriesName: "半泽直树"}
	target := alistEpisodeTarget{SeriesName: "半泽直树"}
	info := embeddedMediaInfo{
		HasAudio:      true,
		AudioLanguage: "und",
		AudioTracks:   []embeddedAudioTrack{{Index: 1, Language: "und"}},
	}
	if got := resolveAListEpisodeSourceLanguage(source, target, info); got != "" {
		t.Fatalf("language=%q want empty", got)
	}
}

func TestSortOneOneFiveAssetRepairRowsPrioritizesJapaneseArchive(t *testing.T) {
	rows := []alistAssetRepairRow{
		{Info: videoInfo{
			ID:           "archer-ep02",
			Uploader:     "archer",
			RelativePath: "video/library/archive115/archer/archer-ep02/archer-ep02.mkv",
		}},
		{Info: videoInfo{
			ID:           "進撃の巨人-s01-ep01",
			Uploader:     "進撃の巨人-s01",
			RelativePath: "video/library/archive115/進撃の巨人-s01/進撃の巨人-s01-ep01/進撃の巨人-s01-ep01.mkv",
		}},
		{Info: videoInfo{
			ID:           "半泽直树-s01-ep01",
			Uploader:     "半泽直树-s01",
			RelativePath: "video/library/archive115/半泽直树-s01/半泽直树-s01-ep01/半泽直树-s01-ep01.mkv",
		}},
		{Info: videoInfo{
			ID:             "friends-s06-ep01",
			Uploader:       "friends-s06",
			SourceLanguage: "en",
			RelativePath:   "video/library/archive115/friends-s06/friends-s06-ep01/friends-s06-ep01.mkv",
		}},
	}
	sortOneOneFiveAssetRepairRows(rows)
	got := []string{rows[0].Info.ID, rows[1].Info.ID, rows[2].Info.ID, rows[3].Info.ID}
	want := []string{"半泽直树-s01-ep01", "進撃の巨人-s01-ep01", "archer-ep02", "friends-s06-ep01"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("sorted ids=%v want %v", got, want)
	}
}

func TestFilterAndSortOneOneFiveAssetRepairRowsUsesRuntimeQueue(t *testing.T) {
	rows := []alistAssetRepairRow{
		{Info: videoInfo{
			ID:           "半泽直树-s01-ep01",
			Uploader:     "半泽直树-s01",
			RelativePath: "video/library/archive115/半泽直树-s01/半泽直树-s01-ep01/半泽直树-s01-ep01.mkv",
		}},
		{Info: videoInfo{
			ID:           "進撃の巨人-s04-ep01",
			Uploader:     "進撃の巨人-s04",
			RelativePath: "video/library/archive115/進撃の巨人-s04/進撃の巨人-s04-ep01/進撃の巨人-s04-ep01.mkv",
		}},
		{Info: videoInfo{
			ID:             "friends-s05-ep09",
			Uploader:       "friends-s05",
			SourceLanguage: "en",
			RelativePath:   "video/library/archive115/friends-s05/friends-s05-ep09/friends-s05-ep09.mkv",
		}},
	}
	config := oneOneFiveAssetRepairQueueConfig{Entries: []string{"进击的巨人", "*"}, IncludeRest: true}
	gotRows := filterAndSortOneOneFiveAssetRepairRows(rows, config)
	got := []string{gotRows[0].Info.ID, gotRows[1].Info.ID, gotRows[2].Info.ID}
	want := []string{"進撃の巨人-s04-ep01", "半泽直树-s01-ep01", "friends-s05-ep09"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("sorted ids=%v want %v", got, want)
	}
}

func TestFilterAndSortOneOneFiveAssetRepairRowsCanRestrictToConfiguredList(t *testing.T) {
	rows := []alistAssetRepairRow{
		{Info: videoInfo{ID: "half", Uploader: "半泽直树-s01", RelativePath: "video/library/archive115/半泽直树-s01/half.mkv"}},
		{Info: videoInfo{ID: "titan", Uploader: "進撃の巨人-s04", RelativePath: "video/library/archive115/進撃の巨人-s04/titan.mkv"}},
		{Info: videoInfo{ID: "friends", Uploader: "friends-s05", RelativePath: "video/library/archive115/friends-s05/friends.mkv"}},
	}
	config := oneOneFiveAssetRepairQueueConfig{Entries: []string{"進撃の巨人"}}
	gotRows := filterAndSortOneOneFiveAssetRepairRows(rows, config)
	if len(gotRows) != 1 || gotRows[0].Info.ID != "titan" {
		t.Fatalf("rows=%+v want only titan", gotRows)
	}
}

func TestOneOneFiveAssetRepairQueueSkipsArchiveScanForConfiguredQueue(t *testing.T) {
	config := oneOneFiveAssetRepairQueueConfig{Entries: []string{"進撃の巨人", "*"}, IncludeRest: true}
	if !oneOneFiveAssetRepairQueueSkipsArchiveScan(config) {
		t.Fatal("configured queue should skip full archive scan")
	}
	if oneOneFiveAssetRepairQueueSkipsArchiveScan(oneOneFiveAssetRepairQueueConfig{}) {
		t.Fatal("empty queue should keep full archive scan")
	}
	if oneOneFiveAssetRepairQueueSkipsArchiveScan(oneOneFiveAssetRepairQueueConfig{Entries: []string{"*"}, IncludeRest: true}) {
		t.Fatal("wildcard-only queue should keep full archive scan")
	}
}

func TestOneOneFiveAssetRepairQueuePathPrefersRepoRuntimeWhenRuntimeDirIsInstallPath(t *testing.T) {
	originalRuntimeDir := runtimeDir
	originalRepoRoot := repoRoot
	runtimeDir = "/opt/videohub/server/runtime"
	repoRoot = "/home/tao/VideoHub"
	t.Setenv("FOCUSLOCK_115_ASSET_REPAIR_QUEUE_FILE", "")
	t.Cleanup(func() {
		runtimeDir = originalRuntimeDir
		repoRoot = originalRepoRoot
	})

	got := oneOneFiveAssetRepairQueuePath()
	want := "/home/tao/VideoHub/server/runtime/115_asset_repair_queue.txt"
	if got != want {
		t.Fatalf("queue path=%q want %q", got, want)
	}
}

func TestPreMediaEpisodeNumberParsesCommonNames(t *testing.T) {
	tests := []struct {
		name     string
		fallback int
		want     int
	}{
		{"Archer.S00E05.Heart.of.Archness.Part.2.1080p.NF.WEB-DL.DDP5.1.AV1-DBMS.mkv", 1, 5},
		{"Show.S01E12.mkv", 1, 12},
		{"Show ep03.mkv", 1, 3},
		{"半泽直树 第4集.mkv", 1, 4},
		{"very-long-source-filename.mkv", 11, 11},
	}
	for _, tt := range tests {
		if got := preMediaEpisodeNumber(tt.name, tt.fallback); got != tt.want {
			t.Fatalf("preMediaEpisodeNumber(%q,%d)=%d want %d", tt.name, tt.fallback, got, tt.want)
		}
	}
}

func TestPreMediaEpisodeNumberDoesNotInventFallbackWhenUnset(t *testing.T) {
	if got := preMediaEpisodeNumber("very-long-source-filename.mkv", 0); got != 0 {
		t.Fatalf("episode=%d want 0", got)
	}
}

func TestBuildAListPreMediaTargetUsesOriginalStemWithoutEpisodeNumber(t *testing.T) {
	source := alistPreMediaVideo{
		SeriesName:     "Example Show",
		SourceRelative: "video/incoming/115/Example Show/Original File Name.mkv",
		Name:           "Original File Name.mkv",
		Size:           123,
	}
	target, err := buildAListPreMediaTarget(source.SeriesName, "example-show", 0, source)
	if err != nil {
		t.Fatalf("build target: %v", err)
	}
	if target.EpisodeID == "" || !strings.HasPrefix(target.EpisodeID, "archive115-") {
		t.Fatalf("episode id=%q", target.EpisodeID)
	}
	want := "video/library/archive115/Example Show/Original File Name.mkv"
	if target.VideoRelative != want {
		t.Fatalf("video relative=%q want %q", target.VideoRelative, want)
	}
}

func TestRegisterReadyAListVideoReplacesExistingRelativePathRow(t *testing.T) {
	originalRuntimeDir := runtimeDir
	runtimeDir = t.TempDir()
	t.Cleanup(func() {
		runtimeDir = originalRuntimeDir
	})

	relative := "video/library/archive115/Example Show/Original File Name.mkv"
	oldInfo := videoInfo{
		ID:                     "old-standard-id",
		Title:                  "old-standard-id",
		Uploader:               "example-show",
		SourceURL:              localSeriesSourceURL("example-show"),
		SourceTitle:            "example-show",
		VideoURL:               relative,
		VideoURLCandidates:     []string{relative},
		ThumbnailURL:           "video/library/archive115/Example Show/Original File Name.jpg",
		ThumbnailURLCandidates: []string{"video/library/archive115/Example Show/Original File Name.jpg"},
		RelativePath:           relative,
	}
	if err := upsertVideoInfoRecord(oldInfo, relative, []string{oldInfo.SourceURL}, "ready"); err != nil {
		t.Fatalf("insert old row: %v", err)
	}

	originalVerify := verifyAListNonEmptyRelativeRun
	verifyAListNonEmptyRelativeRun = func(ctx context.Context, relative string) (alistFileInfo, error) {
		return alistFileInfo{Name: filepath.Base(relative), Size: 100}, nil
	}
	t.Cleanup(func() {
		verifyAListNonEmptyRelativeRun = originalVerify
	})

	newInfo := videoInfo{
		ID:             "archive115-new-id",
		Title:          "Original File Name",
		Uploader:       "Example Show",
		SourceURL:      localSeriesSourceURL("Example Show"),
		SourceTitle:    "Example Show",
		SourceLanguage: "en",
	}
	_, err := registerReadyAListVideo(context.Background(), newInfo, publishedAListVideoAssets{
		VideoRelative:     relative,
		ThumbnailRelative: "video/library/archive115/Example Show/Original File Name.jpg",
	}, []string{newInfo.SourceURL})
	if err != nil {
		t.Fatalf("register replacement: %v", err)
	}

	db, err := openVideoSourceDB()
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()
	var oldRows, newRows int
	if err := db.QueryRow(`SELECT COUNT(*) FROM videos WHERE video_id = ?`, oldInfo.ID).Scan(&oldRows); err != nil {
		t.Fatalf("count old rows: %v", err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM videos WHERE video_id = ? AND relative_path = ?`, newInfo.ID, relative).Scan(&newRows); err != nil {
		t.Fatalf("count new rows: %v", err)
	}
	if oldRows != 0 || newRows != 1 {
		t.Fatalf("row counts old=%d new=%d", oldRows, newRows)
	}
}

func TestChooseStrictSourceSidecarSubtitleDoesNotUseEpisodeOnlyMatch(t *testing.T) {
	entries := []alistListEntry{
		{Name: "Other.Show.S01E01.zh.srt", Size: 100},
		{Name: "Show.S01E01.zh.srt", Size: 100},
	}
	got := chooseAListEpisodeStrictSourceSidecarSubtitleCandidates("video/incoming/115/Show/Show.S01E01.mkv", "video/incoming/115/Show", entries)
	if len(got) != 1 {
		t.Fatalf("candidates=%+v", got)
	}
	if got[0].Name != "Show.S01E01.zh.srt" {
		t.Fatalf("candidate=%+v", got[0])
	}
}

func TestSelectOriginalEmbeddedTextSubtitleRequiresSourceLanguage(t *testing.T) {
	info := embeddedMediaInfo{
		AudioLanguage: "jpn",
		Subtitles: []embeddedSubtitleTrack{
			{Index: 2, Language: "eng", Codec: "subrip"},
			{Index: 3, Language: "jpn", Codec: "hdmv_pgs_subtitle"},
		},
	}
	if got := selectOriginalEmbeddedTextSubtitle(info, "jpn"); got != nil {
		t.Fatalf("PGS Japanese subtitle should not be selected as extractable text: %+v", got)
	}
	info.Subtitles = append(info.Subtitles, embeddedSubtitleTrack{Index: 4, Language: "jpn", Codec: "subrip"})
	got := selectOriginalEmbeddedTextSubtitle(info, "jpn")
	if got == nil || got.Index != 4 {
		t.Fatalf("selected=%+v want Japanese subrip stream 4", got)
	}
}

func TestEmbeddedSubtitleExtractTimeoutDefaultAndEnvOverride(t *testing.T) {
	t.Setenv("FOCUSLOCK_EMBEDDED_SUBTITLE_TIMEOUT_SECONDS", "")
	if got := embeddedSubtitleExtractTimeout(); got != 15*time.Minute {
		t.Fatalf("default timeout=%v want 15m", got)
	}
	t.Setenv("FOCUSLOCK_EMBEDDED_SUBTITLE_TIMEOUT_SECONDS", "42")
	if got := embeddedSubtitleExtractTimeout(); got != 42*time.Second {
		t.Fatalf("env timeout=%v want 42s", got)
	}
}

func TestAListEpisodeMetadataUsesOriginalSeriesAndFileName(t *testing.T) {
	target := alistEpisodeTarget{
		SeriesName:    "BoJack Horseman (2014) S03",
		SeriesSlug:    "BoJack Horseman (2014) S03",
		EpisodeNumber: 5,
		EpisodeID:     "archive115-12345678",
		VideoRelative: "video/library/archive115/BoJack Horseman (2014) S03/05 - The Original Name.mkv",
	}
	info := buildAListEpisodeVideoInfo(target, alistEpisodeAssets{Duration: 1543, SourceLanguage: "en"}, "")

	if info.Title != "05 - The Original Name" {
		t.Fatalf("title=%q", info.Title)
	}
	if info.SourceTitle != "BoJack Horseman (2014) S03" || info.Uploader != "BoJack Horseman (2014) S03" {
		t.Fatalf("series metadata uploader=%q sourceTitle=%q", info.Uploader, info.SourceTitle)
	}
	if info.SourceURL != "https://local.focuslock/library/bojack-horseman-(2014)-s03" {
		t.Fatalf("sourceURL=%q", info.SourceURL)
	}
	if info.SourceKind != "archive115" {
		t.Fatalf("sourceKind=%q want archive115", info.SourceKind)
	}
	if info.StorageKind != "alist" {
		t.Fatalf("storageKind=%q want alist", info.StorageKind)
	}
	if info.CollectionID != "BoJack Horseman (2014) S03" || info.CollectionTitle != "BoJack Horseman (2014) S03" {
		t.Fatalf("collection id=%q title=%q", info.CollectionID, info.CollectionTitle)
	}
	if info.CanonicalPath != target.VideoRelative {
		t.Fatalf("canonicalPath=%q want %q", info.CanonicalPath, target.VideoRelative)
	}
}

func TestNeedsAListEpisodeMetadataRepairDetectsLegacyNames(t *testing.T) {
	target := alistEpisodeTarget{
		SeriesSlug:    "rick-and-morty-s01",
		EpisodeID:     "rick-and-morty-s01-ep01",
		VideoRelative: "video/library/archive115/rick-and-morty-s01/rick-and-morty-s01-ep01/rick-and-morty-s01-ep01.mkv",
	}
	legacy := videoInfo{
		ID:          "legacy",
		Title:       "s01-rick-and-morty-s01e01-6baa7a05",
		Uploader:    "S01",
		SourceTitle: "S01",
		SourceURL:   "https://local.focuslock/library/s01",
		VideoURL:    "wrong-path.mkv",
	}
	if !needsAListEpisodeMetadataRepair(legacy, target) {
		t.Fatal("legacy metadata should need repair")
	}
	applyAListEpisodeStandardMetadata(&legacy, target)
	if needsAListEpisodeMetadataRepair(legacy, target) {
		t.Fatalf("standardized metadata still needs repair: %+v", legacy)
	}
}

func TestAListEpisodeTargetAcceptsArchivePathOnly(t *testing.T) {
	target, ok := alistEpisodeTargetFromVideoInfo(videoInfo{RelativePath: "video/library/archive115/show-s01/show-s01-ep02/show-s01-ep02.mkv", Size: 42})
	if !ok {
		t.Fatal("target not parsed")
	}
	if target.SeriesSlug != "show-s01" || target.EpisodeID != "archive115-"+shortHash(target.VideoRelative) || target.VideoRelative != "video/library/archive115/show-s01/show-s01-ep02/show-s01-ep02.mkv" {
		t.Fatalf("target=%+v", target)
	}
	if _, legacyOK := alistEpisodeTargetFromVideoInfo(videoInfo{RelativePath: "other_videos/show-s01/show-s01-ep02/show-s01-ep02.mkv", Size: 42}); legacyOK {
		t.Fatal("legacy other_videos path should not be parsed")
	}
}

func TestBuildAListPreMediaTargetDoesNotDependOnSourceNameForFinalPath(t *testing.T) {
	source := alistPreMediaVideo{
		SeriesName:     "Mushoku Tensei S01",
		SourceRelative: "video/incoming/115/Mushoku Tensei S01/Mushoku Tensei Isekai Ittara Honki Dasu S01E13-[1080p].mkv",
		Name:           "Mushoku Tensei Isekai Ittara Honki Dasu S01E13-[1080p].mkv",
		Size:           505143307,
	}
	target, err := buildAListPreMediaTarget(source.SeriesName, "mushoku-tensei-s01", 13, source)
	if err != nil {
		t.Fatalf("build target: %v", err)
	}
	if target.EpisodeID == "" || !strings.HasPrefix(target.EpisodeID, "archive115-") {
		t.Fatalf("episode id=%q", target.EpisodeID)
	}
	want := "video/library/archive115/Mushoku Tensei S01/Mushoku Tensei Isekai Ittara Honki Dasu S01E13-[1080p].mkv"
	if target.VideoRelative != want {
		t.Fatalf("video relative=%q want %q", target.VideoRelative, want)
	}
	if source.SourceRelative == target.VideoRelative {
		t.Fatal("target should be distinct from source before atomic publish")
	}
}

func TestClassifyVideoJobErrorUsesStablePrefix(t *testing.T) {
	err := context.Canceled
	if got := classifyVideoJobError(err); got != "context" {
		t.Fatalf("context error class=%q", got)
	}
	got := classifyVideoJobError(assertError("publish_video_move_failed source=a target=b: 403 Forbidden"))
	if got != "publish_video_move_failed" {
		t.Fatalf("error class=%q", got)
	}
}

func TestProcessAListPreMediaDirectoriesContinuesAfterSeriesFailure(t *testing.T) {
	originalList := listAListRelative
	originalRun := processPreMediaSeriesRun
	t.Cleanup(func() {
		listAListRelative = originalList
		processPreMediaSeriesRun = originalRun
	})

	listAListRelative = func(ctx context.Context, relative string) ([]alistListEntry, error) {
		if relative == alistLegacyPreMediaRootRelative {
			return nil, assertError("not found")
		}
		if relative != alistPreMediaRootRelative {
			return nil, assertError("unexpected root: " + relative)
		}
		return []alistListEntry{
			{Name: "bad-series", IsDir: true},
			{Name: "good-series", IsDir: true},
		}, nil
	}
	var calls []string
	processPreMediaSeriesRun = func(ctx context.Context, rootRelative string, seriesName string) error {
		calls = append(calls, seriesName)
		if seriesName == "bad-series" {
			return errors.New("boom")
		}
		return nil
	}

	err := processAListPreMediaDirectories(context.Background())
	if err == nil || !strings.Contains(err.Error(), "bad-series") {
		t.Fatalf("err=%v want bad-series summary", err)
	}
	want := []string{"bad-series", "good-series"}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("calls=%v want %v", calls, want)
	}
}

func TestProcessAListPreMediaDirectoriesScansLanguageSubdirectories(t *testing.T) {
	originalList := listAListRelative
	originalRun := processPreMediaSeriesRun
	t.Cleanup(func() {
		listAListRelative = originalList
		processPreMediaSeriesRun = originalRun
	})

	listAListRelative = func(ctx context.Context, relative string) ([]alistListEntry, error) {
		switch relative {
		case alistPreMediaRootRelative:
			return []alistListEntry{
				{Name: "ja", IsDir: true},
				{Name: "loose-series", IsDir: true},
			}, nil
		case joinAListRelative(alistPreMediaRootRelative, "ja"):
			return []alistListEntry{{Name: "anime-s01", IsDir: true}}, nil
		case alistLegacyPreMediaRootRelative:
			return nil, assertError("not found")
		default:
			return nil, assertError("unexpected list path: " + relative)
		}
	}
	var calls []string
	processPreMediaSeriesRun = func(ctx context.Context, rootRelative string, seriesName string) error {
		calls = append(calls, joinAListRelative(rootRelative, seriesName))
		return nil
	}

	if err := processAListPreMediaDirectories(context.Background()); err != nil {
		t.Fatalf("process directories: %v", err)
	}
	want := []string{
		"video/incoming/115/ja/anime-s01",
		"video/incoming/115/loose-series",
	}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("calls=%v want %v", calls, want)
	}
}

func TestProcessAListPreMediaDirectoriesFromRootsScansDirectSeriesRoot(t *testing.T) {
	originalList := listAListRelative
	originalRun := processPreMediaSeriesRun
	t.Cleanup(func() {
		listAListRelative = originalList
		processPreMediaSeriesRun = originalRun
	})

	listAListRelative = func(ctx context.Context, relative string) ([]alistListEntry, error) {
		if relative != "進撃の巨人 第四季" {
			return nil, assertError("unexpected list path: " + relative)
		}
		return []alistListEntry{
			{Name: "進撃の巨人.S04E09.mkv", Size: 1234},
			{Name: "extras", IsDir: true},
		}, nil
	}
	var calls []string
	processPreMediaSeriesRun = func(ctx context.Context, rootRelative string, seriesName string) error {
		calls = append(calls, joinAListRelative(rootRelative, seriesName))
		return nil
	}

	if err := processAListPreMediaDirectoriesFromRoots(context.Background(), []string{"進撃の巨人 第四季"}); err != nil {
		t.Fatalf("process directories: %v", err)
	}
	want := []string{"進撃の巨人 第四季"}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("calls=%v want %v", calls, want)
	}
}

func TestProcessAListPreMediaDirectoriesFromRootsScansExtraContainerRoot(t *testing.T) {
	originalList := listAListRelative
	originalRun := processPreMediaSeriesRun
	t.Cleanup(func() {
		listAListRelative = originalList
		processPreMediaSeriesRun = originalRun
	})

	listAListRelative = func(ctx context.Context, relative string) ([]alistListEntry, error) {
		if relative != "補掃目录" {
			return nil, assertError("unexpected list path: " + relative)
		}
		return []alistListEntry{
			{Name: "進撃の巨人 第四季", IsDir: true},
			{Name: "readme.txt"},
		}, nil
	}
	var calls []string
	processPreMediaSeriesRun = func(ctx context.Context, rootRelative string, seriesName string) error {
		calls = append(calls, rootRelative+"/"+seriesName)
		return nil
	}

	if err := processAListPreMediaDirectoriesFromRoots(context.Background(), []string{"補掃目录"}); err != nil {
		t.Fatalf("process directories: %v", err)
	}
	want := []string{"補掃目录/進撃の巨人 第四季"}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("calls=%v want %v", calls, want)
	}
}

func TestCollectAListPreMediaVideosCarriesLanguageHintFromRoot(t *testing.T) {
	originalList := listAListRelative
	t.Cleanup(func() { listAListRelative = originalList })

	listAListRelative = func(ctx context.Context, relative string) ([]alistListEntry, error) {
		if relative != "video/incoming/115/ja/anime-s01" {
			return nil, assertError("unexpected list path: " + relative)
		}
		return []alistListEntry{{Name: "Anime.S01E01.mkv", Size: 1234}}, nil
	}

	videos, err := collectAListPreMediaVideosFromRoot(context.Background(), "video/incoming/115/ja", "anime-s01")
	if err != nil {
		t.Fatalf("collect videos: %v", err)
	}
	if len(videos) != 1 {
		t.Fatalf("videos=%+v", videos)
	}
	if videos[0].LanguageHint != "ja" {
		t.Fatalf("language hint=%q want ja", videos[0].LanguageHint)
	}
}

func TestResolveAListPreMediaSourceLanguagePrefersLanguageDirectoryHint(t *testing.T) {
	source := alistPreMediaVideo{
		SeriesName:   "Anime S01",
		LanguageHint: "ja",
	}
	target := alistEpisodeTarget{SeriesName: "Anime S01"}
	info := embeddedMediaInfo{
		HasAudio:      true,
		AudioLanguage: "eng",
		AudioTracks:   []embeddedAudioTrack{{Index: 1, Language: "eng"}},
	}
	if got := resolveAListEpisodeSourceLanguage(source, target, info); got != "ja" {
		t.Fatalf("language=%q want ja", got)
	}
}

func TestChooseAListEpisodeSidecarSubtitleRequiresMatchingLanguage(t *testing.T) {
	target := alistEpisodeTarget{
		SeriesSlug:         "anime-s01",
		EpisodeNumber:      1,
		EpisodeID:          "anime-s01-ep01",
		VideoRelative:      "video/library/archive115/anime-s01/anime-s01-ep01/anime-s01-ep01.mkv",
		SourceLanguageHint: "ja",
	}
	entries := []alistListEntry{
		{Name: "Anime.S01E01.en.srt", Size: 100},
		{Name: "Anime.S01E01.ja.vtt", Size: 100},
	}

	got, ok := chooseAListEpisodeSidecarSubtitle("video/incoming/115/ja/anime-s01/Anime.S01E01.mkv", target, "video/incoming/115/ja/anime-s01", entries)
	if !ok {
		t.Fatal("expected matching Japanese sidecar subtitle")
	}
	if got.Name != "Anime.S01E01.ja.vtt" {
		t.Fatalf("candidate=%+v want Japanese subtitle", got)
	}
}

func TestDetectLocalSubtitleContentLanguage(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		name string
		body string
		want string
	}{
		{
			name: "japanese_srt",
			body: "1\n00:00:00,000 --> 00:00:01,000\nこれは日本語の字幕です\n\n2\n00:00:02,000 --> 00:00:03,000\n海の向こうには何があるのかな\n",
			want: "ja",
		},
		{
			name: "traditional_chinese_srt",
			body: "1\n00:00:00,000 --> 00:00:01,000\n阿爾敏說過牆壁的另一邊有海洋\n\n2\n00:00:02,000 --> 00:00:03,000\n你們進來之前有好好拍掉塵土嗎\n",
			want: "zh-hant",
		},
		{
			name: "japanese_ass",
			body: "[Script Info]\nTitle: test\n[V4+ Styles]\nFormat: Name, Fontname\nStyle: Default,Arial\n[Events]\nFormat: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\nDialogue: 0,0:00:01.00,0:00:02.00,Default,,0,0,0,,{\\pos(10,10)}行こう エレン\\N海を見に行こう\n",
			want: "ja",
		},
		{
			name: "simplified_chinese_with_few_kana",
			body: "1\n00:00:00,000 --> 00:00:01,000\n这里是中文对白 但是混入 エレン 和 ミカサ 不能当成日语字幕\n\n2\n00:00:02,000 --> 00:00:03,000\n我们必须继续前进 这些汉字内容明显占多数\n",
			want: "zh-hans",
		},
		{
			name: "english_with_seventy_percent_latin",
			body: "1\n00:00:00,000 --> 00:00:01,000\nThis English subtitle line dominates the readable text even with 少量中文\n\n2\n00:00:02,000 --> 00:00:03,000\nAnother sentence keeps the ASCII letter ratio above seventy percent\n",
			want: "en",
		},
	}
	for _, tt := range cases {
		path := filepath.Join(dir, tt.name+".srt")
		if err := os.WriteFile(path, []byte(tt.body), 0o644); err != nil {
			t.Fatalf("write %s: %v", tt.name, err)
		}
		got, err := detectLocalSubtitleContentLanguage(path)
		if err != nil {
			t.Fatalf("detect %s: %v", tt.name, err)
		}
		if got != tt.want {
			t.Fatalf("%s language=%q want %q", tt.name, got, tt.want)
		}
	}
}

func TestDetectedSubtitleLanguageCompatibilityIsStrict(t *testing.T) {
	if !aListDetectedSubtitleLanguageCompatible("ja", "ja") {
		t.Fatal("ja should match ja")
	}
	for _, detected := range []string{"zh-hant", "zh-hans", "en", "und", ""} {
		if aListDetectedSubtitleLanguageCompatible("ja", detected) {
			t.Fatalf("ja should not match detected=%q", detected)
		}
	}
	if !aListDetectedSubtitleLanguageCompatible("zh", "zh-hant") {
		t.Fatal("zh should match zh-hant")
	}
}

func TestChooseAListEpisodeSidecarSubtitleAcceptsUnmarkedSubtitleInLanguageDirectory(t *testing.T) {
	target := alistEpisodeTarget{
		SeriesSlug:         "anime-s01",
		EpisodeNumber:      1,
		EpisodeID:          "anime-s01-ep01",
		VideoRelative:      "video/library/archive115/anime-s01/anime-s01-ep01/anime-s01-ep01.mkv",
		SourceLanguageHint: "ja",
	}
	entries := []alistListEntry{{Name: "Anime.S01E01.srt", Size: 100}}

	got, ok := chooseAListEpisodeSidecarSubtitle("video/incoming/115/ja/anime-s01/Anime.S01E01.mkv", target, "video/incoming/115/ja/anime-s01", entries)
	if !ok {
		t.Fatal("expected unmarked sidecar subtitle")
	}
	if got.Name != "Anime.S01E01.srt" {
		t.Fatalf("candidate=%+v", got)
	}
}

func TestRegisterExistingOneOneFiveSidecarSubtitlesUpdatesDB(t *testing.T) {
	originalRuntimeDir := runtimeDir
	originalList := listAListRelative
	t.Cleanup(func() {
		runtimeDir = originalRuntimeDir
		listAListRelative = originalList
	})

	runtimeDir = t.TempDir()
	info := videoInfo{
		ID:                     "bojack-horseman-s01-ep01",
		Title:                  "bojack-horseman-s01-ep01",
		Uploader:               "bojack-horseman-s01",
		SourceLanguage:         "en",
		UpdatedAt:              time.Now().Format(time.RFC3339),
		DownloadedAt:           time.Now().Format(time.RFC3339),
		SourceURL:              localSeriesSourceURL("bojack-horseman-s01"),
		SourceTitle:            "bojack-horseman-s01",
		VideoURL:               "video/library/archive115/bojack-horseman-s01/bojack-horseman-s01-ep01/bojack-horseman-s01-ep01.mkv",
		VideoURLCandidates:     []string{"video/library/archive115/bojack-horseman-s01/bojack-horseman-s01-ep01/bojack-horseman-s01-ep01.mkv"},
		ThumbnailURL:           "video/library/archive115/bojack-horseman-s01/bojack-horseman-s01-ep01/bojack-horseman-s01-ep01.jpg",
		ThumbnailURLCandidates: []string{"video/library/archive115/bojack-horseman-s01/bojack-horseman-s01-ep01/bojack-horseman-s01-ep01.jpg"},
		RelativePath:           "video/library/archive115/bojack-horseman-s01/bojack-horseman-s01-ep01/bojack-horseman-s01-ep01.mkv",
	}
	if err := upsertVideoInfoRecord(info, info.RelativePath, []string{info.SourceURL}, "ready"); err != nil {
		t.Fatalf("insert video row: %v", err)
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
			subtitles_json = '[]',
			subtitle_source_kind = ''
		WHERE video_id = ?`, info.ID); err != nil {
		t.Fatalf("clear subtitle fields: %v", err)
	}
	listAListRelative = func(ctx context.Context, relative string) ([]alistListEntry, error) {
		if relative != "video/library/archive115/bojack-horseman-s01/bojack-horseman-s01-ep01" {
			return nil, assertError("unexpected list path: " + relative)
		}
		return []alistListEntry{
			{Name: "bojack-horseman-s01-ep01.mkv", Size: 645646357},
			{Name: "bojack-horseman-s01-ep01.jpg", Size: 305473},
			{Name: "bojack-horseman-s01-ep01.srt", Size: 45272},
		}, nil
	}
	webdav := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || !strings.HasSuffix(r.URL.Path, "/bojack-horseman-s01-ep01.srt") {
			t.Fatalf("unexpected webdav request method=%s path=%s", r.Method, r.URL.Path)
		}
		_, _ = w.Write([]byte("1\n00:00:00,000 --> 00:00:01,000\nThis is an English subtitle line.\n\n2\n00:00:02,000 --> 00:00:03,000\nThe second sentence confirms the language.\n"))
	}))
	defer webdav.Close()
	t.Setenv("FOCUSLOCK_ALIST_BASE_URL", webdav.URL)
	t.Setenv("FOCUSLOCK_ALIST_ROOT", "/115/FocusLock")
	t.Setenv("FOCUSLOCK_ALIST_USERNAME", "tester")
	t.Setenv("FOCUSLOCK_ALIST_PASSWORD", "secret")

	summary, err := registerExistingOneOneFiveSidecarSubtitles(context.Background())
	if err != nil {
		t.Fatalf("register subtitles: %v", err)
	}
	if summary.Total != 1 || summary.Updated != 1 || summary.Skipped != 0 || summary.Failed != 0 {
		t.Fatalf("summary=%#v", summary)
	}
	updated, _, ok := readVideoInfoFromDBByQuery(db, "video_id", info.ID)
	if !ok {
		t.Fatal("updated row missing")
	}
	if !updated.HasSubtitle {
		t.Fatal("hasSubtitle not restored")
	}
	want := "video/library/archive115/bojack-horseman-s01/bojack-horseman-s01-ep01/bojack-horseman-s01-ep01.srt"
	if updated.SubtitleURL != want {
		t.Fatalf("subtitle url=%q want %q", updated.SubtitleURL, want)
	}
	if updated.SubtitleSourceKind != "sidecar" {
		t.Fatalf("subtitle source=%q want sidecar", updated.SubtitleSourceKind)
	}
	if len(updated.Subtitles) != 1 || updated.Subtitles[0].URL != want || updated.Subtitles[0].Format != "srt" {
		t.Fatalf("subtitles=%#v", updated.Subtitles)
	}
}

func TestListOneOneFiveMissingSubtitleRowsOnlySelectsReadyNoSubtitleRecords(t *testing.T) {
	originalRuntimeDir := runtimeDir
	runtimeDir = t.TempDir()
	t.Cleanup(func() { runtimeDir = originalRuntimeDir })

	missing := videoInfo{
		ID:                     "anime-s01-ep01",
		Title:                  "anime-s01-ep01",
		Uploader:               "anime-s01",
		SourceLanguage:         "ja",
		UpdatedAt:              time.Now().Format(time.RFC3339),
		DownloadedAt:           time.Now().Format(time.RFC3339),
		SourceURL:              localSeriesSourceURL("anime-s01"),
		SourceTitle:            "anime-s01",
		VideoURL:               "video/library/archive115/anime-s01/anime-s01-ep01/anime-s01-ep01.mkv",
		VideoURLCandidates:     []string{"video/library/archive115/anime-s01/anime-s01-ep01/anime-s01-ep01.mkv"},
		ThumbnailURL:           "video/library/archive115/anime-s01/anime-s01-ep01/anime-s01-ep01.jpg",
		ThumbnailURLCandidates: []string{"video/library/archive115/anime-s01/anime-s01-ep01/anime-s01-ep01.jpg"},
		RelativePath:           "video/library/archive115/anime-s01/anime-s01-ep01/anime-s01-ep01.mkv",
	}
	withSubtitle := missing
	withSubtitle.ID = "anime-s01-ep02"
	withSubtitle.VideoURL = "video/library/archive115/anime-s01/anime-s01-ep02/anime-s01-ep02.mkv"
	withSubtitle.VideoURLCandidates = []string{withSubtitle.VideoURL}
	withSubtitle.ThumbnailURL = "video/library/archive115/anime-s01/anime-s01-ep02/anime-s01-ep02.jpg"
	withSubtitle.ThumbnailURLCandidates = []string{withSubtitle.ThumbnailURL}
	withSubtitle.SubtitleURL = "video/library/archive115/anime-s01/anime-s01-ep02/anime-s01-ep02.srt"
	withSubtitle.SubtitleURLCandidates = []string{withSubtitle.SubtitleURL}
	withSubtitle.Subtitles = []subtitleInfo{{Language: "ja", URL: withSubtitle.SubtitleURL, Format: "srt"}}
	withSubtitle.RelativePath = withSubtitle.VideoURL
	if err := upsertVideoInfoRecord(missing, missing.RelativePath, []string{missing.SourceURL}, "ready"); err != nil {
		t.Fatalf("insert missing row: %v", err)
	}
	if err := upsertVideoInfoRecord(withSubtitle, withSubtitle.RelativePath, []string{withSubtitle.SourceURL}, "ready"); err != nil {
		t.Fatalf("insert subtitle row: %v", err)
	}

	db, err := openVideoSourceDB()
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()
	rows, err := listOneOneFiveMissingSubtitleRows(db, "all")
	if err != nil {
		t.Fatalf("list rows: %v", err)
	}
	if len(rows) != 1 || rows[0].Info.ID != missing.ID {
		t.Fatalf("rows=%+v want only %s", rows, missing.ID)
	}
}

func TestListOneOneFiveRowsNeedingAssetRepairDoesNotRepairReadyNoSubtitleRows(t *testing.T) {
	originalRuntimeDir := runtimeDir
	runtimeDir = t.TempDir()
	t.Cleanup(func() { runtimeDir = originalRuntimeDir })

	queuePath := filepath.Join(runtimeDir, "115_asset_repair_queue.txt")
	if err := os.WriteFile(queuePath, []byte("anime-s01\n"), 0o644); err != nil {
		t.Fatalf("write queue: %v", err)
	}
	t.Setenv("FOCUSLOCK_115_ASSET_REPAIR_QUEUE_FILE", queuePath)

	info := videoInfo{
		ID:                     "anime-s01-ep01",
		Title:                  "anime-s01-ep01",
		Uploader:               "anime-s01",
		Duration:               1200,
		SourceLanguage:         "ja",
		UpdatedAt:              time.Now().Format(time.RFC3339),
		DownloadedAt:           time.Now().Format(time.RFC3339),
		SourceURL:              localSeriesSourceURL("anime-s01"),
		SourceTitle:            "anime-s01",
		VideoURL:               "video/library/archive115/anime-s01/anime-s01-ep01/anime-s01-ep01.mkv",
		VideoURLCandidates:     []string{"video/library/archive115/anime-s01/anime-s01-ep01/anime-s01-ep01.mkv"},
		ThumbnailURL:           "video/library/archive115/anime-s01/anime-s01-ep01/anime-s01-ep01.jpg",
		ThumbnailURLCandidates: []string{"video/library/archive115/anime-s01/anime-s01-ep01/anime-s01-ep01.jpg"},
		RelativePath:           "video/library/archive115/anime-s01/anime-s01-ep01/anime-s01-ep01.mkv",
	}
	if err := upsertVideoInfoRecord(info, info.RelativePath, []string{info.SourceURL}, "ready"); err != nil {
		t.Fatalf("insert no subtitle row: %v", err)
	}

	rows, err := listOneOneFiveRowsNeedingAssetRepair(context.Background())
	if err != nil {
		t.Fatalf("list repair rows: %v", err)
	}
	if len(rows) != 0 {
		t.Fatalf("rows=%+v want none for ready no-subtitle archive row", rows)
	}
}

func TestReconcileOneOneFiveArtifactsClearsMissingSubtitleAndDeletesMissingVideo(t *testing.T) {
	originalRuntimeDir := runtimeDir
	originalCollect := collectArtifactPathsRun
	runtimeDir = t.TempDir()
	t.Cleanup(func() {
		runtimeDir = originalRuntimeDir
		collectArtifactPathsRun = originalCollect
	})

	base := videoInfo{
		ID:             "anime-s01-ep01",
		Title:          "anime-s01-ep01",
		Uploader:       "anime-s01",
		SourceLanguage: "ja",
		UpdatedAt:      time.Now().Format(time.RFC3339),
		DownloadedAt:   time.Now().Format(time.RFC3339),
		SourceURL:      localSeriesSourceURL("anime-s01"),
		SourceTitle:    "anime-s01",
		VideoURL:       "video/library/archive115/anime-s01/anime-s01-ep01/anime-s01-ep01.mkv",
		VideoURLCandidates: []string{
			"video/library/archive115/anime-s01/anime-s01-ep01/anime-s01-ep01.mkv",
		},
		ThumbnailURL: "video/library/archive115/anime-s01/anime-s01-ep01/anime-s01-ep01.jpg",
		ThumbnailURLCandidates: []string{
			"video/library/archive115/anime-s01/anime-s01-ep01/anime-s01-ep01.jpg",
		},
		SubtitleURL: "video/library/archive115/anime-s01/anime-s01-ep01/anime-s01-ep01.srt",
		SubtitleURLCandidates: []string{
			"video/library/archive115/anime-s01/anime-s01-ep01/anime-s01-ep01.srt",
		},
		Subtitles:    []subtitleInfo{{Language: "ja", URL: "video/library/archive115/anime-s01/anime-s01-ep01/anime-s01-ep01.srt", Format: "srt"}},
		RelativePath: "video/library/archive115/anime-s01/anime-s01-ep01/anime-s01-ep01.mkv",
	}
	deletedVideo := base
	deletedVideo.ID = "anime-s01-ep02"
	deletedVideo.VideoURL = "video/library/archive115/anime-s01/anime-s01-ep02/anime-s01-ep02.mkv"
	deletedVideo.VideoURLCandidates = []string{deletedVideo.VideoURL}
	deletedVideo.ThumbnailURL = "video/library/archive115/anime-s01/anime-s01-ep02/anime-s01-ep02.jpg"
	deletedVideo.ThumbnailURLCandidates = []string{deletedVideo.ThumbnailURL}
	deletedVideo.SubtitleURL = "video/library/archive115/anime-s01/anime-s01-ep02/anime-s01-ep02.srt"
	deletedVideo.SubtitleURLCandidates = []string{deletedVideo.SubtitleURL}
	deletedVideo.Subtitles = []subtitleInfo{{Language: "ja", URL: deletedVideo.SubtitleURL, Format: "srt"}}
	deletedVideo.RelativePath = deletedVideo.VideoURL
	if err := upsertVideoInfoRecord(base, base.RelativePath, []string{base.SourceURL}, "ready"); err != nil {
		t.Fatalf("insert base row: %v", err)
	}
	if err := upsertVideoInfoRecord(deletedVideo, deletedVideo.RelativePath, []string{deletedVideo.SourceURL}, "ready"); err != nil {
		t.Fatalf("insert deleted row: %v", err)
	}

	collectArtifactPathsRun = func(ctx context.Context) (map[string]bool, error) {
		return map[string]bool{
			base.VideoURL:             true,
			base.ThumbnailURL:         true,
			deletedVideo.ThumbnailURL: true,
			deletedVideo.SubtitleURL:  true,
		}, nil
	}

	summary, err := reconcileOneOneFiveArtifacts(context.Background())
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if summary.Total != 2 || summary.Updated != 2 || summary.Deleted != 1 || summary.MissingSubtitles != 1 {
		t.Fatalf("summary=%#v", summary)
	}
	db, err := openVideoSourceDB()
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()
	updated, _, ok := readVideoInfoFromDBByQuery(db, "video_id", base.ID)
	if !ok {
		t.Fatal("base row missing")
	}
	if updated.HasSubtitle || updated.SubtitleURL != "" || len(updated.Subtitles) != 0 {
		t.Fatalf("subtitle fields not cleared: %+v", updated)
	}
	if _, _, ok := readVideoInfoFromDBByQuery(db, "video_id", deletedVideo.ID); ok {
		t.Fatal("deleted video row should be hidden by deleted_at")
	}
}

func TestWriteGeneratedSubtitleResultFallsBackToRawSubtitle(t *testing.T) {
	dir := t.TempDir()
	rawPath := filepath.Join(dir, "raw.vtt")
	finalPath := filepath.Join(dir, "final.vtt")
	raw := "WEBVTT\n\n00:00:00.000 --> 00:00:01.000\nraw\n"
	if err := os.WriteFile(rawPath, []byte(raw), 0o644); err != nil {
		t.Fatalf("write raw: %v", err)
	}
	if err := writeGeneratedSubtitleResult(rawPath, finalPath, ""); err != nil {
		t.Fatalf("fallback write: %v", err)
	}
	data, err := os.ReadFile(finalPath)
	if err != nil {
		t.Fatalf("read final: %v", err)
	}
	if string(data) != raw {
		t.Fatalf("final=%q want raw=%q", string(data), raw)
	}
}

func TestContainsGeneratedSubtitleTimingMarker(t *testing.T) {
	if !containsGeneratedSubtitleTimingMarker([]byte("WEBVTT\n\nNOTE FocusLock-ASR-Timing: word-v2\n\n")) {
		t.Fatal("expected ASR timing marker")
	}
	if containsGeneratedSubtitleTimingMarker([]byte("WEBVTT\n\n00:00:00.000 --> 00:00:01.000\nhello\n")) {
		t.Fatal("plain subtitle should not be treated as ASR generated")
	}
}

func TestOneOneFiveSubtitleRepairAllLanguages(t *testing.T) {
	for _, value := range []string{"all", "*", "全部", "所有"} {
		if !isOneOneFiveSubtitleRepairAllLanguages(value) {
			t.Fatalf("%q should mean all languages", value)
		}
	}
	if isOneOneFiveSubtitleRepairAllLanguages("ja") {
		t.Fatal("ja should not mean all languages")
	}
}

func TestVideoProcessingJobPersistsManifest(t *testing.T) {
	originalRuntimeDir := runtimeDir
	runtimeDir = t.TempDir()
	t.Cleanup(func() { runtimeDir = originalRuntimeDir })

	job := videoProcessingJob{
		JobID:          "job-test",
		RunID:          "run-test",
		VideoID:        "show-s01-ep01",
		SourceRelative: "video/incoming/115/show/episode.mkv",
		TargetRelative: "video/library/archive115/show-s01/show-s01-ep01/show-s01-ep01.mkv",
		Stage:          "prepare",
		Status:         videoJobStatusRunning,
	}
	upsertVideoProcessingJob(job, "prepare", videoJobStatusRunning, nil)

	db, err := openVideoSourceDB()
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()
	var status, stage, manifest string
	if err := db.QueryRow(`SELECT status, stage, manifest_json FROM video_processing_jobs WHERE job_id = ?`, job.JobID).Scan(&status, &stage, &manifest); err != nil {
		t.Fatalf("read job: %v", err)
	}
	if status != videoJobStatusRunning || stage != "prepare" {
		t.Fatalf("status=%q stage=%q", status, stage)
	}
	if !strings.Contains(manifest, job.TargetRelative) {
		t.Fatalf("manifest does not contain target path: %s", manifest)
	}
}

type assertError string

func (e assertError) Error() string { return string(e) }
