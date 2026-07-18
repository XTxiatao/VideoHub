package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveAgentBackendsDefaultsToCodex(t *testing.T) {
	backends := resolveAgentBackends()
	if len(backends) == 0 {
		t.Fatal("expected at least one backend")
	}
	if backends[0].name != "codex" {
		t.Fatalf("first backend=%q want codex", backends[0].name)
	}
	if len(backends) < 2 || backends[1].name != "claude" {
		t.Fatalf("second backend=%q want claude", backends[1].name)
	}
}

func TestResolveAgentBackendsEnvOverride(t *testing.T) {
	t.Setenv("FOCUSLEARNING_SUBTITLE_AGENT_PRIORITY", "codex")
	backends := resolveAgentBackends()
	if len(backends) != 1 {
		t.Fatalf("backends=%d want 1", len(backends))
	}
	if backends[0].name != "codex" {
		t.Fatalf("backend=%q want codex", backends[0].name)
	}
}

func TestSubtitleClaudeBackendUsesPrintMode(t *testing.T) {
	args := subtitleClaudeBackend.buildArgs("/unused/output", "correct subtitle", "")
	joined := strings.Join(args, " ")
	for _, required := range []string{"-p", "--output-format json", "correct subtitle"} {
		if !strings.Contains(joined, required) {
			t.Fatalf("claude subtitle args missing %q: %v", required, args)
		}
	}
	// 不应包含 codex 独有的 --output-last-message
	if strings.Contains(joined, "--output-last-message") {
		t.Fatalf("claude subtitle args should not contain --output-last-message: %v", args)
	}
}

func TestSubtitleCodexBackendUsesExecMode(t *testing.T) {
	args := subtitleCodexBackend.buildArgs("/tmp/out.json", "correct subtitle", "")
	joined := strings.Join(args, " ")
	for _, required := range []string{"exec", "--sandbox", "workspace-write", "--output-last-message", "/tmp/out.json", "correct subtitle"} {
		if !strings.Contains(joined, required) {
			t.Fatalf("codex subtitle args missing %q: %v", required, args)
		}
	}
}

func TestExtractClaudeResultFromJSON(t *testing.T) {
	tests := []struct {
		name   string
		stdout string
		want   string
	}{
		{
			name:   "valid JSON with result",
			stdout: `{"type":"result","result":"hello","is_error":false}`,
			want:   "hello",
		},
		{
			name:   "empty result",
			stdout: `{"type":"result","result":"","is_error":false}`,
			want:   "",
		},
		{
			name:   "invalid JSON returns raw",
			stdout: "not json at all",
			want:   "not json at all",
		},
		{
			name:   "empty stdout",
			stdout: "",
			want:   "",
		},
		{
			name:   "whitespace-only stdout",
			stdout: "  \n  ",
			want:   "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := extractClaudeResult(tt.stdout)
			if got != tt.want {
				t.Fatalf("extractClaudeResult(%q)=%q want %q", tt.stdout, got, tt.want)
			}
		})
	}
}

func TestResolveBackendModelsDeduplicatesAndTrims(t *testing.T) {
	t.Setenv("FOCUSLEARNING_SUBTITLE_CODEX_MODELS", "model-a, model-b, model-a , ,model-c")
	models := resolveBackendModels(subtitleCodexBackend)
	want := []string{"model-a", "model-b", "model-c"}
	if len(models) != len(want) {
		t.Fatalf("models=%v want %v", models, want)
	}
	for i := range want {
		if models[i] != want[i] {
			t.Fatalf("models=%v want %v", models, want)
		}
	}
}

func TestResolveBackendModelsIgnoresServiceDefaultWhenBackendListUnset(t *testing.T) {
	t.Setenv("FOCUSLOCK_OPENAI_DEFAULT_MODEL", "service-codex-model")
	t.Setenv("OPENAI_MODEL", "")
	models := resolveBackendModels(subtitleCodexBackend)
	if len(models) != 0 {
		t.Fatalf("models=%v want empty", models)
	}
}

func TestResolveBackendAttemptsDoesNotAppendGlobalDefaultWhenModelsConfigured(t *testing.T) {
	t.Setenv("FOCUSLEARNING_SUBTITLE_CODEX_MODELS", "model-a,model-b")
	attempts := resolveBackendAttempts(subtitleCodexBackend)
	if len(attempts) != 2 {
		t.Fatalf("attempts=%v want 2 explicit attempts", attempts)
	}
	for _, attempt := range attempts {
		if attempt.UsedDefault {
			t.Fatalf("attempts=%v should not include CLI global default", attempts)
		}
	}
}

func TestGeneratedSubtitleCorrectionConcurrencyDefaultsToFour(t *testing.T) {
	if got := generatedSubtitleCorrectionConcurrency(); got != 4 {
		t.Fatalf("default concurrency=%d want 4", got)
	}
}

func TestAgentExecErrorRedactsPromptFromOutput(t *testing.T) {
	err := &agentExecError{
		Kind:    "execution_failed",
		Attempt: agentExecAttempt{BackendName: "codex", UsedDefault: true},
		Err:     errors.New("exit status 1"),
		Output:  "OpenAI Codex\n--------\nuser\nsecret subtitle prompt\n{\"cues\":[{\"text\":\"private\"}]}",
	}
	text := err.Error()
	if strings.Contains(text, "secret subtitle prompt") || strings.Contains(text, "private") {
		t.Fatalf("error leaked prompt content: %s", text)
	}
	if !strings.Contains(text, "prompt redacted") {
		t.Fatalf("error should mention prompt redaction: %s", text)
	}
}

func TestSubtitleCorrectionPromptIncludesMediaContextGuidance(t *testing.T) {
	prompt := buildSubtitleCorrectionPrompt(`{"title":"進撃の巨人-s04-ep01","language":"ja","cues":[]}`)
	for _, required := range []string{
		"影视剧字幕校对器",
		"原片台词/正式字幕",
		"公开资料、正式字幕、歌词",
		"不得凭空补全 ASR 没有识别出的长段内容",
		"title、uploader、description、language",
		"作品名、集数、人物关系",
		"保持原语言，不要翻译",
		"日语字幕要保持日语口语风格",
		"禁止增删条目",
		"禁止修改 index 和 timing",
	} {
		if !strings.Contains(prompt, required) {
			t.Fatalf("prompt missing %q: %s", required, prompt)
		}
	}
}

func TestCorrectSubtitlesAddsTimingRuleNote(t *testing.T) {
	file, err := os.CreateTemp(t.TempDir(), "subtitle-*.vtt")
	if err != nil {
		t.Fatal(err)
	}
	_, err = file.WriteString("WEBVTT\n\n00:00:01.000 --> 00:00:02.000\nhello\n\n")
	if closeErr := file.Close(); closeErr != nil && err == nil {
		err = closeErr
	}
	if err != nil {
		t.Fatal(err)
	}

	original := runAgentExec
	runAgentExec = func(ctx context.Context, backend *agentBackend, outputName string, prompt string, model string) ([]byte, string, error) {
		return []byte(`[{"index":1,"timing":"00:00:01.000 --> 00:00:02.000","text":"hello"}]`), "", nil
	}
	t.Cleanup(func() { runAgentExec = original })

	corrected, err := correctSubtitles(file.Name(), videoInfo{Title: "test"}, "en")
	if err != nil {
		t.Fatalf("correctSubtitles: %v", err)
	}
	if !strings.Contains(corrected, generatedSubtitleTimingNote) {
		t.Fatalf("corrected subtitle missing timing note: %s", corrected)
	}
}

func TestBuildSidecarTimelineAgentPromptContainsTimelineRules(t *testing.T) {
	prompt := buildSidecarTimelineAgentPrompt(`{"timeline_cues":[],"asr_cues":[]}`)
	for _, required := range []string{
		"任意语言",
		"目标语言",
		"timeline_cues",
		"asr_cues",
		"时间轴完全不变",
		"不得改写 cue 数量",
		"只返回 JSON 数组",
	} {
		if !strings.Contains(prompt, required) {
			t.Fatalf("prompt missing %q: %s", required, prompt)
		}
	}
	for _, forbidden := range []string{"中文字幕外挂", "日语 ASR", "不要输出中文"} {
		if strings.Contains(prompt, forbidden) {
			t.Fatalf("prompt should not be hard-coded to %q: %s", forbidden, prompt)
		}
	}
}

func TestRebuildSidecarTimelineSubtitleUsesTimelineIdentity(t *testing.T) {
	dir := t.TempDir()
	sidecarPath := filepath.Join(dir, "sidecar.vtt")
	asrPath := filepath.Join(dir, "asr.vtt")
	if err := os.WriteFile(sidecarPath, []byte("WEBVTT\n\n00:00:01.000 --> 00:00:02.000\n你们那天看到了吧？\n\n00:00:03.000 --> 00:00:04.000\n不行，快跑！\n\n"), 0o644); err != nil {
		t.Fatalf("write sidecar: %v", err)
	}
	if err := os.WriteFile(asrPath, []byte("WEBVTT\n\n00:00:00.900 --> 00:00:02.100\nその日、人類は思い出した。\n\n00:00:02.900 --> 00:00:04.100\nだめだ、逃げろ！\n\n"), 0o644); err != nil {
		t.Fatalf("write asr: %v", err)
	}

	original := runAgentExec
	runAgentExec = func(ctx context.Context, backend *agentBackend, outputName string, prompt string, model string) ([]byte, string, error) {
		for _, required := range []string{"你们那天看到了吧？", "その日、人類は思い出した。", "不行，快跑！", "だめだ、逃げろ！"} {
			if !strings.Contains(prompt, required) {
				t.Fatalf("prompt missing context %q: %s", required, prompt)
			}
		}
		return []byte(`[
			{"index":1,"timing":"00:00:01.000 --> 00:00:02.000","text":"その日、人類は思い出した。"},
			{"index":2,"timing":"00:00:03.000 --> 00:00:04.000","text":"だめだ、逃げろ！"}
		]`), "", nil
	}
	t.Cleanup(func() { runAgentExec = original })

	rebuilt, sourceKind, err := rebuildSidecarTimelineSubtitleWithASR(sidecarPath, asrPath, videoInfo{Title: "進撃の巨人-s01-ep01", Uploader: "進撃の巨人-s01"}, "ja")
	if err != nil {
		t.Fatalf("rebuild subtitle: %v", err)
	}
	if sourceKind != "timeline_agent" {
		t.Fatalf("sourceKind=%q", sourceKind)
	}
	for _, required := range []string{
		sidecarTimelineAgentNote,
		"00:00:01.000 --> 00:00:02.000",
		"その日、人類は思い出した。",
		"00:00:03.000 --> 00:00:04.000",
		"だめだ、逃げろ！",
	} {
		if !strings.Contains(rebuilt, required) {
			t.Fatalf("rebuilt subtitle missing %q: %s", required, rebuilt)
		}
	}
	if strings.Contains(rebuilt, "你们") || strings.Contains(rebuilt, "不行") {
		t.Fatalf("rebuilt subtitle should not keep Chinese text: %s", rebuilt)
	}
}

func TestRebuildSidecarTimelineSubtitleFallsBackToASRForEmptyText(t *testing.T) {
	dir := t.TempDir()
	sidecarPath := filepath.Join(dir, "sidecar.vtt")
	asrPath := filepath.Join(dir, "asr.vtt")
	if err := os.WriteFile(sidecarPath, []byte("WEBVTT\n\n00:00:01.000 --> 00:00:02.000\n中文时间轴一\n\n00:00:03.000 --> 00:00:04.000\n中文时间轴二\n\n"), 0o644); err != nil {
		t.Fatalf("write sidecar: %v", err)
	}
	if err := os.WriteFile(asrPath, []byte("WEBVTT\n\n00:00:00.900 --> 00:00:02.100\n日本語一\n\n00:00:02.900 --> 00:00:04.100\n日本語二\n\n"), 0o644); err != nil {
		t.Fatalf("write asr: %v", err)
	}

	original := runAgentExec
	runAgentExec = func(ctx context.Context, backend *agentBackend, outputName string, prompt string, model string) ([]byte, string, error) {
		return []byte(`[
			{"index":1,"timing":"00:00:01.000 --> 00:00:02.000","text":"日本語一"},
			{"index":2,"timing":"00:00:03.000 --> 00:00:04.000","text":""}
		]`), "", nil
	}
	t.Cleanup(func() { runAgentExec = original })

	rebuilt, _, err := rebuildSidecarTimelineSubtitleWithASR(sidecarPath, asrPath, videoInfo{Title: "test"}, "ja")
	if err != nil {
		t.Fatalf("rebuild subtitle: %v", err)
	}
	if !strings.Contains(rebuilt, "日本語二") {
		t.Fatalf("rebuilt subtitle should fall back to overlapping ASR text: %s", rebuilt)
	}
	if strings.Contains(rebuilt, "中文时间轴二") {
		t.Fatalf("rebuilt subtitle should not fall back to non-target timeline text: %s", rebuilt)
	}
}

func TestExecuteAgentPromptFallsBackFromCodexToClaude(t *testing.T) {
	original := runAgentExec
	runAgentExec = func(ctx context.Context, backend *agentBackend, outputName string, prompt string, model string) ([]byte, string, error) {
		if backend.name == "codex" {
			return nil, "unsupported model error", errCodexUnsupportedStub
		}
		return []byte(`[{"index":1,"timing":"00:00:00.000 --> 00:00:01.000","text":"ok"}]`), "", nil
	}
	t.Cleanup(func() { runAgentExec = original })

	data, attempt, _, err := executeAgentPrompt(context.Background(), "test prompt")
	if err != nil {
		t.Fatalf("executeAgentPrompt: %v", err)
	}
	if !strings.Contains(string(data), `"text":"ok"`) {
		t.Fatalf("data=%s", data)
	}
	if attempt.BackendName != "claude" {
		t.Fatalf("attempt backend=%q want claude", attempt.BackendName)
	}
}

var errCodexUnsupportedStub = &agentExecError{Kind: "unsupported_model", Attempt: agentExecAttempt{BackendName: "codex"}, Err: errors.New("exit status 1"), Output: "unsupported"}
