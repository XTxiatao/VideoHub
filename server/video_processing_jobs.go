package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	videoJobStatusRunning    = "running"
	videoJobStatusFailed     = "failed"
	videoJobStatusRolledBack = "rolled_back"
	videoJobStatusReady      = "ready"

	videoJobAutoRepairFailureThreshold = 2
)

var videoJobAutoRepairSlots = make(chan struct{}, 1)

// autoRepairCodexBackend 是 115 preMedia 自动修复工作流的 Codex backend。
// 它使用 danger-full-access sandbox 直接修复代码并提交。
var autoRepairCodexBackend = &agentBackend{
	name:                "codex",
	binEnvVar:           "FOCUSLEARNING_AUTO_REPAIR_CODEX_BIN",
	defaultBin:          "codex",
	modelsEnvVar:        "", // 自动修复不迭代模型，直接用默认
	defaultModelEnvVars: []string{"FOCUSLEARNING_AUTO_REPAIR_CODEX_MODEL"},
	timeoutEnvVar:       "FOCUSLEARNING_AUTO_REPAIR_CODEX_TIMEOUT_SECONDS",
	defaultTimeout:      45 * time.Minute,
	outputMode:          "outputFile",
	buildArgs: func(outputName string, prompt string, model string) []string {
		return []string{
			"exec",
			"-c", `approval_policy="never"`,
			"--cd", repoRoot,
			"--sandbox", "danger-full-access",
			"--output-last-message", outputName,
			prompt,
		}
	},
	classifyError: classifyAutoRepairExecError,
}

// autoRepairClaudeBackend 是自动修复工作流的 Claude 回退 backend。
// Claude CLI 没有 danger-full-access sandbox，但 --dangerously-skip-permissions
// 同样允许全权读写文件、执行命令和 git 提交，是对等的能力。
var autoRepairClaudeBackend = &agentBackend{
	name:                "claude",
	binEnvVar:           "FOCUSLEARNING_AUTO_REPAIR_CLAUDE_BIN",
	defaultBin:          "claude",
	modelsEnvVar:        "", // 自动修复不迭代模型，直接用默认
	defaultModelEnvVars: []string{"FOCUSLEARNING_AUTO_REPAIR_CLAUDE_MODEL"},
	timeoutEnvVar:       "FOCUSLEARNING_AUTO_REPAIR_CLAUDE_TIMEOUT_SECONDS",
	defaultTimeout:      45 * time.Minute,
	outputMode:          "stdoutJSON",
	buildArgs: func(outputName string, prompt string, model string) []string {
		return []string{
			"-p",
			"--output-format", "json",
			"--dangerously-skip-permissions",
			prompt,
		}
	},
	classifyError: classifyAutoRepairExecError,
}

// resolveAutoRepairBackends 按 FOCUSLEARNING_AUTO_REPAIR_AGENT_PRIORITY 返回自动
// 修复的后端顺序，默认 codex 优先；与字幕纠错的 resolveAgentBackends 对称。
func resolveAutoRepairBackends() []*agentBackend {
	order := strings.TrimSpace(os.Getenv("FOCUSLEARNING_AUTO_REPAIR_AGENT_PRIORITY"))
	if order == "" {
		order = "codex,claude"
	}
	known := map[string]*agentBackend{
		"codex":  autoRepairCodexBackend,
		"claude": autoRepairClaudeBackend,
	}
	backends := make([]*agentBackend, 0, len(known))
	for _, name := range strings.Split(order, ",") {
		name = strings.TrimSpace(name)
		if backend, ok := known[name]; ok {
			backends = append(backends, backend)
		}
	}
	if len(backends) == 0 {
		backends = append(backends, autoRepairCodexBackend)
	}
	return backends
}

type videoProcessingJob struct {
	JobID             string   `json:"jobId"`
	RunID             string   `json:"runId"`
	VideoID           string   `json:"videoId"`
	SourceRelative    string   `json:"sourceRelative"`
	TargetRelative    string   `json:"targetRelative"`
	ThumbnailRelative string   `json:"thumbnailRelative,omitempty"`
	SubtitleRelative  string   `json:"subtitleRelative,omitempty"`
	TempRelative      string   `json:"tempRelative,omitempty"`
	MovedToTarget     bool     `json:"movedToTarget"`
	Published         []string `json:"published,omitempty"`
	Stage             string   `json:"stage"`
	Status            string   `json:"status"`
}

func newVideoProcessingRunID(prefix string) string {
	prefix = safeMediaFileStem(prefix)
	if prefix == "" {
		prefix = "run"
	}
	return fmt.Sprintf("%s-%s-%s", prefix, time.Now().Format("20060102-150405"), shortHash(fmt.Sprintf("%d", time.Now().UnixNano())))
}

func newVideoProcessingJob(runID string, source alistPreMediaVideo, target alistEpisodeTarget) videoProcessingJob {
	jobID := fmt.Sprintf("%s-%s", target.EpisodeID, shortHash(source.SourceRelative+"\n"+target.VideoRelative+"\n"+runID))
	return videoProcessingJob{
		JobID:          jobID,
		RunID:          runID,
		VideoID:        target.EpisodeID,
		SourceRelative: cleanAListRelativePath(source.SourceRelative),
		TargetRelative: cleanAListRelativePath(target.VideoRelative),
		TempRelative:   joinAListRelative("video", ".processing", jobID),
		Stage:          "created",
		Status:         videoJobStatusRunning,
	}
}

func ensureVideoProcessingJobSchema(db *sql.DB) error {
	_, err := db.Exec(`CREATE TABLE IF NOT EXISTS video_processing_jobs (
		job_id TEXT PRIMARY KEY,
		run_id TEXT NOT NULL,
		video_id TEXT NOT NULL,
		source_relative TEXT NOT NULL,
		target_relative TEXT NOT NULL,
		thumbnail_relative TEXT NOT NULL DEFAULT '',
		subtitle_relative TEXT NOT NULL DEFAULT '',
		temp_relative TEXT NOT NULL DEFAULT '',
		status TEXT NOT NULL,
		stage TEXT NOT NULL,
		attempt INTEGER NOT NULL DEFAULT 0,
		error_class TEXT NOT NULL DEFAULT '',
		error_message TEXT NOT NULL DEFAULT '',
		manifest_json TEXT NOT NULL DEFAULT '{}',
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL
	)`)
	return err
}

func upsertVideoProcessingJob(job videoProcessingJob, stage string, status string, err error) {
	if strings.TrimSpace(job.JobID) == "" {
		return
	}
	db, openErr := openVideoSourceDB()
	if openErr != nil {
		log.Printf("[VIDEO_JOB] job_id=%s stage=%s status=%s db_open_failed=%v", job.JobID, stage, status, openErr)
		return
	}
	defer db.Close()
	if schemaErr := ensureVideoProcessingJobSchema(db); schemaErr != nil {
		log.Printf("[VIDEO_JOB] job_id=%s stage=%s status=%s schema_failed=%v", job.JobID, stage, status, schemaErr)
		return
	}
	now := time.Now().Format(time.RFC3339)
	job.Stage = stage
	job.Status = status
	manifest, _ := json.Marshal(job)
	errorClass := ""
	errorMessage := ""
	if err != nil {
		errorClass = classifyVideoJobError(err)
		errorMessage = summarizeText(err.Error(), 1200)
	}
	_, execErr := db.Exec(`INSERT INTO video_processing_jobs (
			job_id, run_id, video_id, source_relative, target_relative,
			thumbnail_relative, subtitle_relative, temp_relative, status, stage,
			attempt, error_class, error_message, manifest_json, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?, ?, ?, ?)
		ON CONFLICT(job_id) DO UPDATE SET
			run_id = excluded.run_id,
			video_id = excluded.video_id,
			source_relative = excluded.source_relative,
			target_relative = excluded.target_relative,
			thumbnail_relative = excluded.thumbnail_relative,
			subtitle_relative = excluded.subtitle_relative,
			temp_relative = excluded.temp_relative,
			status = excluded.status,
			stage = excluded.stage,
			attempt = video_processing_jobs.attempt + CASE WHEN excluded.status = 'failed' THEN 1 ELSE 0 END,
			error_class = excluded.error_class,
			error_message = excluded.error_message,
			manifest_json = excluded.manifest_json,
			updated_at = excluded.updated_at`,
		job.JobID,
		job.RunID,
		job.VideoID,
		job.SourceRelative,
		job.TargetRelative,
		job.ThumbnailRelative,
		job.SubtitleRelative,
		job.TempRelative,
		status,
		stage,
		errorClass,
		errorMessage,
		string(manifest),
		now,
		now,
	)
	if execErr != nil {
		log.Printf("[VIDEO_JOB] job_id=%s stage=%s status=%s db_write_failed=%v", job.JobID, stage, status, execErr)
		return
	}
	log.Printf("[VIDEO_JOB] run_id=%s job_id=%s video_id=%s stage=%s status=%s error_class=%s err=%s",
		job.RunID, job.JobID, job.VideoID, stage, status, errorClass, errorMessage)
	if status == videoJobStatusFailed {
		maybeDiagnoseVideoProcessingJob(db, job, stage, errorClass, errorMessage)
	}
}

func maybeDiagnoseVideoProcessingJob(db *sql.DB, job videoProcessingJob, stage string, errorClass string, errorMessage string) {
	if !videoJobAutoRepairEnabled() {
		return
	}
	if strings.TrimSpace(errorClass) == "" {
		return
	}
	if !shouldAutoRepairVideoJobErrorClass(errorClass) {
		return
	}
	var failures int
	if err := db.QueryRow(`SELECT COALESCE(SUM(attempt), 0) FROM video_processing_jobs WHERE video_id = ? AND stage = ? AND error_class = ? AND status = 'failed'`,
		job.VideoID, stage, errorClass).Scan(&failures); err != nil {
		log.Printf("[VIDEO_JOB][DIAGNOSE] count failed job_id=%s err=%v", job.JobID, err)
		return
	}
	if failures < videoJobAutoRepairFailureThreshold {
		return
	}
	go autoRepairVideoProcessingJob(context.Background(), job, stage, errorClass, errorMessage)
}

func videoJobAutoRepairEnabled() bool {
	return strings.EqualFold(strings.TrimSpace(os.Getenv("FOCUSLOCK_VIDEO_JOB_AUTO_REPAIR")), "true")
}

func shouldAutoRepairVideoJobErrorClass(errorClass string) bool {
	switch strings.TrimSpace(errorClass) {
	// codex_correction_failed 为历史持久化记录，subtitle/parse 是新错误信息前缀。
	// 字幕纠错失败不属于自动修复职责（自动修复面向代码流程，不面向字幕内容）。
	case "", "codex_correction_failed", "generated_subtitles_disabled", "subtitle", "parse":
		return false
	case "asr_failed":
		return generatedSubtitlesEnabled()
	default:
		return true
	}
}

func classifyVideoJobError(err error) string {
	if err == nil {
		return ""
	}
	text := strings.TrimSpace(err.Error())
	if text == "" {
		return "unknown"
	}
	if index := strings.IndexAny(text, ": "); index > 0 {
		text = text[:index]
	}
	text = strings.Trim(strings.ToLower(text), " _-")
	text = strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			return r
		}
		return '_'
	}, text)
	text = strings.Trim(text, "_")
	if text == "" {
		return "unknown"
	}
	return text
}

func autoRepairVideoProcessingJob(ctx context.Context, job videoProcessingJob, stage string, errorClass string, errorMessage string) {
	select {
	case videoJobAutoRepairSlots <- struct{}{}:
		defer func() { <-videoJobAutoRepairSlots }()
	default:
		log.Printf("[VIDEO_JOB][AUTO_REPAIR] skipped because another repair is running job_id=%s", job.JobID)
		return
	}
	diagnosticDir := filepath.Join(runtimeDir, "diagnostics", firstNonBlank(job.RunID, "manual"), job.JobID)
	if err := os.MkdirAll(diagnosticDir, 0o755); err != nil {
		log.Printf("[VIDEO_JOB][AUTO_REPAIR] mkdir failed job_id=%s err=%v", job.JobID, err)
		return
	}
	payload := map[string]any{
		"job":          job,
		"stage":        stage,
		"errorClass":   errorClass,
		"errorMessage": errorMessage,
		"createdAt":    time.Now().Format(time.RFC3339),
	}
	if data, err := json.MarshalIndent(payload, "", "  "); err == nil {
		_ = os.WriteFile(filepath.Join(diagnosticDir, "context.json"), data, 0o644)
	}
	if output, err := exec.CommandContext(ctx, "journalctl", "-u", "videohub-server.service", "-n", "260", "--no-pager").CombinedOutput(); err == nil {
		_ = os.WriteFile(filepath.Join(diagnosticDir, "journal.log"), output, 0o644)
	}
	prompt := buildVideoJobAutoRepairPrompt(diagnosticDir, job, stage, errorClass, errorMessage)
	// 按 resolveAutoRepairBackends 的优先级依次尝试，首个成功的 backend 即为最终结果。
	backends := resolveAutoRepairBackends()
	var lastErr error
	var lastCombined string
	for _, backend := range backends {
		outputPath := filepath.Join(diagnosticDir, "auto_repair_report.md")
		_, combined, err := runAgentExec(ctx, backend, outputPath, prompt, "")
		if err == nil {
			log.Printf("[VIDEO_JOB][AUTO_REPAIR] finished job_id=%s backend=%s path=%s", job.JobID, backend.name, outputPath)
			return
		}
		lastErr = err
		lastCombined = combined
		kind := backend.classifyError(err, combined)
		log.Printf("[VIDEO_JOB][AUTO_REPAIR] agent exec failed job_id=%s backend=%s kind=%s err=%v", job.JobID, backend.name, kind, err)
	}
	_ = os.WriteFile(filepath.Join(diagnosticDir, "auto_repair_error.log"), []byte(lastCombined), 0o644)
	log.Printf("[VIDEO_JOB][AUTO_REPAIR] all backends failed job_id=%s lastErr=%v output=%s", job.JobID, lastErr, summarizeText(lastCombined, 500))
}

func buildVideoJobAutoRepairPrompt(diagnosticDir string, job videoProcessingJob, stage string, errorClass string, errorMessage string) string {
	return fmt.Sprintf(`你是 VideoHub 视频服务自动修复执行器。115 preMedia 剧集处理失败已经达到自动修复阈值。

目标：根据诊断目录和上下文直接修复问题，让修复在本服务端生效，测试无问题才结束修复。不要只给建议。

允许修改文件、运行必要命令和运行必要测试。必须遵守仓库的 AGENTS.md / CLAUDE.md：
- 先检查 git 状态，不要覆盖用户未提交改动。
- 做最小、聚焦的代码修改，优先修复导致本次失败的服务端流程。
- 运行相关 Go 测试；如果修改影响 Android 或项目规则要求，按项目构建要求执行验证。
- 验证通过后，运行 ./server/atomic_commit_build_notify.sh -CommitMessage "<中文提交说明>"，确认构建成功并完成本地 git commit。
- 如果修改了 server 或服务端安装脚本，commit 后用 sudo ./server/install_videohub_server.sh 安装新二进制并验证 videohub-server.service。
- 如果无法安全修复、测试失败、构建失败或无法生效，要在报告中写清楚阻塞原因和已执行命令，不要伪造完成。

诊断目录: %s
job=%s
run=%s
video=%s
source=%s
target=%s
stage=%s
errorClass=%s
error=%s`, diagnosticDir, job.JobID, job.RunID, job.VideoID, job.SourceRelative, job.TargetRelative, stage, errorClass, errorMessage)
}

func classifyAutoRepairExecError(err error, output string) string {
	text := strings.ToLower(strings.TrimSpace(output))
	errText := ""
	if err != nil {
		errText = strings.ToLower(err.Error())
	}
	combined := errText + "\n" + text
	switch {
	case strings.Contains(combined, "authentication"), strings.Contains(combined, "unauthorized"), strings.Contains(combined, "forbidden"):
		return "auth"
	case strings.Contains(combined, "context deadline exceeded"), strings.Contains(combined, "timeout"), strings.Contains(combined, "timed out"):
		return "timeout"
	default:
		return "execution_failed"
	}
}

func recoverInterruptedVideoProcessingJobs(ctx context.Context) error {
	db, err := openVideoSourceDB()
	if err != nil {
		return err
	}
	defer db.Close()
	if err := ensureVideoProcessingJobSchema(db); err != nil {
		return err
	}
	cutoff := time.Now().Add(-30 * time.Minute).Format(time.RFC3339)
	rows, err := db.Query(`SELECT manifest_json FROM video_processing_jobs WHERE status = 'running' AND updated_at < ? ORDER BY updated_at ASC`, cutoff)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var manifest string
		if err := rows.Scan(&manifest); err != nil {
			return err
		}
		var job videoProcessingJob
		if err := json.Unmarshal([]byte(manifest), &job); err != nil {
			continue
		}
		if err := rollbackVideoProcessingJob(ctx, &job); err != nil {
			upsertVideoProcessingJob(job, "recover", videoJobStatusFailed, err)
			continue
		}
		upsertVideoProcessingJob(job, "recover", videoJobStatusRolledBack, nil)
	}
	return rows.Err()
}

func rollbackVideoProcessingJob(ctx context.Context, job *videoProcessingJob) error {
	var failures []string
	if job.MovedToTarget && job.SourceRelative != "" && job.TargetRelative != "" {
		if _, _, err := alistRawURLForRelative(ctx, job.SourceRelative); isAListNotFoundError(err) {
			if err := alistMoveRelative(ctx, job.TargetRelative, job.SourceRelative); err != nil && !isAListNotFoundError(err) {
				failures = append(failures, fmt.Sprintf("restore video: %v", err))
			} else if err == nil {
				job.MovedToTarget = false
			}
		}
	}
	for _, relative := range uniqueNonBlank(append([]string{job.ThumbnailRelative, job.SubtitleRelative, job.TempRelative}, job.Published...)) {
		if err := alistDeleteRelative(ctx, relative); err != nil && !isAListNotFoundError(err) {
			failures = append(failures, fmt.Sprintf("delete %s: %v", relative, err))
		}
	}
	if len(failures) > 0 {
		return errors.New(strings.Join(failures, "; "))
	}
	return nil
}
