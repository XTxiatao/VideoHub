package main

import (
	"strings"
	"testing"
)

func TestVideoJobAutoRepairPromptAllowsFixAndRequiresVerification(t *testing.T) {
	job := videoProcessingJob{
		JobID:          "arcane-s02-ep05-test",
		RunID:          "run-test",
		VideoID:        "arcane-s02-ep05",
		SourceRelative: "video/incoming/115/Arcane S02/Arcane.S02E05.mkv",
		TargetRelative: "video/library/archive115/arcane-s02/arcane-s02-ep05/arcane-s02-ep05.mkv",
	}

	prompt := buildVideoJobAutoRepairPrompt("/tmp/focuslock-diagnostics/run-test/arcane-s02-ep05-test", job, "prepare", "embedded_subtitle_extract_failed", "context deadline exceeded")

	required := []string{
		"自动修复执行器",
		"允许修改文件",
		"运行必要测试",
		"构建成功",
		"git commit",
		"生效",
		"不要只给建议",
		"embedded_subtitle_extract_failed",
	}
	for _, text := range required {
		if !strings.Contains(prompt, text) {
			t.Fatalf("prompt missing %q:\n%s", text, prompt)
		}
	}
	forbidden := []string{
		"只分析",
		"不要修改文件",
		"不要执行命令",
	}
	for _, text := range forbidden {
		if strings.Contains(prompt, text) {
			t.Fatalf("prompt still contains read-only instruction %q:\n%s", text, prompt)
		}
	}
}

func TestAutoRepairBackendsDefaultsToCodex(t *testing.T) {
	backends := resolveAutoRepairBackends()
	if len(backends) == 0 {
		t.Fatal("expected at least one backend")
	}
	if backends[0].name != "codex" {
		t.Fatalf("first backend=%q want codex", backends[0].name)
	}
}

func TestAutoRepairBackendsEnvOverride(t *testing.T) {
	t.Setenv("FOCUSLEARNING_AUTO_REPAIR_AGENT_PRIORITY", "codex")
	backends := resolveAutoRepairBackends()
	if len(backends) != 1 {
		t.Fatalf("backends=%d want 1", len(backends))
	}
	if backends[0].name != "codex" {
		t.Fatalf("backend=%q want codex", backends[0].name)
	}
}

func TestAutoRepairClaudeBackendBuildsCorrectArgs(t *testing.T) {
	args := autoRepairClaudeBackend.buildArgs("/unused/output", "fix prompt", "")
	joined := strings.Join(args, " ")
	for _, required := range []string{"-p", "--output-format json", "--dangerously-skip-permissions", "fix prompt"} {
		if !strings.Contains(joined, required) {
			t.Fatalf("claude auto-repair args missing %q: %v", required, args)
		}
	}
}

func TestAutoRepairCodexBackendBuildsCorrectArgs(t *testing.T) {
	args := autoRepairCodexBackend.buildArgs("/tmp/report.md", "fix prompt", "")
	joined := strings.Join(args, " ")
	for _, required := range []string{"exec", "danger-full-access", "--output-last-message", "/tmp/report.md", "fix prompt"} {
		if !strings.Contains(joined, required) {
			t.Fatalf("codex auto-repair args missing %q: %v", required, args)
		}
	}
}

func TestAutoRepairCodexBackendIgnoresServiceDefaultModel(t *testing.T) {
	t.Setenv("FOCUSLOCK_OPENAI_DEFAULT_MODEL", "service-codex-model")
	t.Setenv("OPENAI_MODEL", "")
	models := resolveBackendModels(autoRepairCodexBackend)
	if len(models) != 0 {
		t.Fatalf("models=%v want empty", models)
	}
}

func TestAutoRepairClaudeBackendIgnoresServiceDefaultModel(t *testing.T) {
	t.Setenv("FOCUSLOCK_ANTHROPIC_DEFAULT_MODEL", "service-claude-model")
	t.Setenv("ANTHROPIC_MODEL", "")
	models := resolveBackendModels(autoRepairClaudeBackend)
	if len(models) != 0 {
		t.Fatalf("models=%v want empty", models)
	}
}

func TestShouldAutoRepairVideoJobErrorClassSkipsCodexCorrectionFailures(t *testing.T) {
	if shouldAutoRepairVideoJobErrorClass("codex_correction_failed") {
		t.Fatal("codex correction failures should not trigger auto repair")
	}
	if shouldAutoRepairVideoJobErrorClass("generated_subtitles_disabled") {
		t.Fatal("disabled subtitle generation should not trigger auto repair")
	}
	t.Setenv("FOCUSLEARNING_GENERATE_MISSING_SUBTITLES", "false")
	if shouldAutoRepairVideoJobErrorClass("asr_failed") {
		t.Fatal("asr failures should not trigger auto repair while subtitle generation is disabled")
	}
	t.Setenv("FOCUSLEARNING_GENERATE_MISSING_SUBTITLES", "true")
	if !shouldAutoRepairVideoJobErrorClass("asr_failed") {
		t.Fatal("asr failures should still trigger auto repair while subtitle generation is enabled")
	}
	if !shouldAutoRepairVideoJobErrorClass("publish_video_move_failed") {
		t.Fatal("non-codex failures should still trigger auto repair")
	}
}

func TestVideoJobAutoRepairDisabledByDefault(t *testing.T) {
	t.Setenv("FOCUSLOCK_VIDEO_JOB_AUTO_REPAIR", "")
	if videoJobAutoRepairEnabled() {
		t.Fatal("auto repair should be disabled by default")
	}
	t.Setenv("FOCUSLOCK_VIDEO_JOB_AUTO_REPAIR", "true")
	if !videoJobAutoRepairEnabled() {
		t.Fatal("auto repair should be enabled only by explicit env")
	}
}
