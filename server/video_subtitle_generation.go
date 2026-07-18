package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

var generatedSubtitleMu sync.Mutex

const generatedSubtitleTimingNote = "NOTE FocusLock-ASR-Timing: word-v2"
const sidecarTimelineAgentNote = "NOTE FocusLock-Timeline-Agent: source-timeline-target-asr-reference-v1"

// agentBackend 把单个 agent CLI（codex/claude）的二进制路径、参数构造、错误分类、
// 超时等执行细节收归为纯数据结构，避免在调用方硬编码某个 CLI 的语法。
//
// 输出模式：
//   - outputFile: codex 风格，用 --output-last-message <file> 将结果写入文件，
//     defaultRunAgentExec 从文件读取。
//   - stdoutJSON: claude 风格，用 -p --output-format json 输出 JSON 到 stdout，
//     defaultRunAgentExec 解析 JSON 提取 result 字段。
type agentBackend struct {
	name                string
	binEnvVar           string
	defaultBin          string
	modelsEnvVar        string
	defaultModelEnvVars []string
	timeoutEnvVar       string
	defaultTimeout      time.Duration
	outputMode          string // "outputFile" 或 "stdoutJSON"
	buildArgs           func(outputName string, prompt string, model string) []string
	classifyError       func(err error, output string) string
}

// subtitleCodexBackend 是字幕纠错的 Codex backend。
var subtitleCodexBackend = &agentBackend{
	name:                "codex",
	binEnvVar:           "FOCUSLEARNING_SUBTITLE_CODEX_BIN",
	defaultBin:          "codex",
	modelsEnvVar:        "FOCUSLEARNING_SUBTITLE_CODEX_MODELS",
	defaultModelEnvVars: []string{"FOCUSLEARNING_SUBTITLE_CODEX_MODEL"},
	timeoutEnvVar:       "FOCUSLEARNING_SUBTITLE_CODEX_TIMEOUT_SECONDS",
	defaultTimeout:      20 * time.Minute,
	outputMode:          "outputFile",
	buildArgs: func(outputName string, prompt string, model string) []string {
		args := []string{"exec", "--cd", repoRoot, "--sandbox", "workspace-write"}
		if strings.TrimSpace(model) != "" {
			args = append(args, "--model", model)
		}
		return append(args, "--output-last-message", outputName, prompt)
	},
	classifyError: classifySubtitleExecError,
}

// subtitleClaudeBackend 是字幕纠错的 Claude 回退 backend。
// Claude CLI 没有 codex 的 exec 子命令和 --output-last-message，改用
// -p（print 非交互）+ --output-format json，结果以 JSON 写到 stdout，由
// defaultRunAgentExec 解析出 result 字段。
var subtitleClaudeBackend = &agentBackend{
	name:                "claude",
	binEnvVar:           "FOCUSLEARNING_SUBTITLE_CLAUDE_BIN",
	defaultBin:          "claude",
	modelsEnvVar:        "FOCUSLEARNING_SUBTITLE_CLAUDE_MODELS",
	defaultModelEnvVars: []string{"FOCUSLEARNING_SUBTITLE_CLAUDE_MODEL"},
	timeoutEnvVar:       "FOCUSLEARNING_SUBTITLE_CLAUDE_TIMEOUT_SECONDS",
	defaultTimeout:      10 * time.Minute,
	outputMode:          "stdoutJSON",
	buildArgs: func(outputName string, prompt string, model string) []string {
		args := []string{"-p", "--output-format", "json", "--dangerously-skip-permissions"}
		if strings.TrimSpace(model) != "" {
			args = append(args, "--model", model)
		}
		return append(args, prompt)
	},
	classifyError: classifySubtitleExecError,
}

// agentExecFunc 是可注入的执行函数，测试可用它替换真实 CLI 调用。
type agentExecFunc func(ctx context.Context, backend *agentBackend, outputName string, prompt string, model string) ([]byte, string, error)

var runAgentExec agentExecFunc = defaultRunAgentExec

type subtitleCueForCorrection struct {
	Index  int    `json:"index"`
	Timing string `json:"timing"`
	Text   string `json:"text"`
}

type sidecarTimelineAgentChunkInput struct {
	Title        string                     `json:"title"`
	Uploader     string                     `json:"uploader"`
	Description  string                     `json:"description"`
	Language     string                     `json:"language"`
	TimelineCues []subtitleCueForCorrection `json:"timeline_cues"`
	ASRCues      []subtitleCueForCorrection `json:"asr_cues"`
}

func maybeGenerateHostedSubtitleForVideo(sourceURL string, videoID string, dir string, subtitleLanguages string) {
	if !generatedSubtitlesEnabled() {
		return
	}
	videoID = strings.TrimSpace(videoID)
	dir = strings.TrimSpace(dir)
	preferredLanguage := normalizeSubtitleLanguage(subtitleLanguages)
	if videoID == "" || dir == "" || preferredLanguage == "" {
		return
	}
	if hasEmbeddedPreferredSubtitleInDir(dir, preferredLanguage) {
		return
	}
	if hasHostedPreferredSubtitleInDir(dir, preferredLanguage) {
		return
	}
	relative, hostedFile, err := findHostedVideoFileForDir(dir, videoID, videoID)
	if err != nil || hostedFile == "" {
		return
	}
	generatedSubtitleMu.Lock()
	defer generatedSubtitleMu.Unlock()
	if hasEmbeddedPreferredSubtitleInDir(dir, preferredLanguage) {
		return
	}
	if hasHostedPreferredSubtitleInDir(dir, preferredLanguage) {
		return
	}
	if err := generateHostedSubtitleForVideo(sourceURL, videoID, dir, relative, hostedFile, preferredLanguage); err != nil {
		log.Printf("[YOUTUBE][SUBTITLE] generated subtitle failed id=%s lang=%s err=%v", videoID, preferredLanguage, err)
		return
	}
	publishVideoMetadataEventFromDir(videoID, dir, sourceURL)
}

func generateHostedSubtitleForVideo(sourceURL string, videoID string, dir string, relativeVideoPath string, hostedFile string, preferredLanguage string) error {
	info := readVideoInfo(dir, videoID)
	model := generatedSubtitleModel()
	langHint := whisperLanguageHint(preferredLanguage)
	stemLanguage := subtitleFileLanguageStem(preferredLanguage)
	rawPath := filepath.Join(dir, fmt.Sprintf("%s.codex.%s.%s.raw.vtt", videoID, stemLanguage, safeFilePart(model)))
	finalPath := filepath.Join(dir, fmt.Sprintf("%s.codex.%s.clean.vtt", videoID, stemLanguage))
	if fileExists(finalPath) {
		return nil
	}
	log.Printf("[YOUTUBE][SUBTITLE] transcribe started id=%s lang=%s model=%s file=%s", videoID, preferredLanguage, model, hostedFile)
	if _, err := runGeneratedSubtitleTranscription(hostedFile, rawPath, model, langHint); err != nil {
		return err
	}
	finalSubtitle := rawPath
	corrected := false
	if generatedSubtitleCorrectionEnabled() {
		if correctedText, err := correctSubtitles(rawPath, info, preferredLanguage); err == nil && strings.TrimSpace(correctedText) != "" {
			if err := os.WriteFile(finalPath, []byte(correctedText), 0o644); err != nil {
				return err
			}
			finalSubtitle = finalPath
			corrected = true
		} else if err != nil {
			log.Printf("[YOUTUBE][SUBTITLE] subtitle correction skipped id=%s lang=%s err=%v", videoID, preferredLanguage, err)
		}
	}
	if !corrected {
		data, err := os.ReadFile(rawPath)
		if err != nil {
			return err
		}
		if err := os.WriteFile(finalPath, data, 0o644); err != nil {
			return err
		}
		finalSubtitle = finalPath
	}
	upsertVideoInfoFromKnownID(videoID, sourceURL)
	log.Printf("[YOUTUBE][SUBTITLE] generated subtitle ready id=%s lang=%s corrected=%t file=%s", videoID, preferredLanguage, corrected, filepath.Base(finalSubtitle))
	return nil
}

func runGeneratedSubtitleTranscription(inputPath string, outputPath string, model string, language string) (string, error) {
	script := filepath.Join(repoRoot, "server", "generate_video_subtitle.py")
	args := []string{
		script,
		"--input", inputPath,
		"--output", outputPath,
		"--model", model,
		"--compute-type", generatedSubtitleComputeType(),
	}
	if language != "" {
		args = append(args, "--language", language)
	}
	if threads := strings.TrimSpace(os.Getenv("FOCUSLEARNING_SUBTITLE_CPU_THREADS")); threads != "" {
		args = append(args, "--cpu-threads", threads)
	}
	ctx, cancel := context.WithTimeout(context.Background(), generatedSubtitleTimeout())
	defer cancel()
	cmd := exec.CommandContext(ctx, generatedSubtitlePythonBin(), args...)
	prepareChildCommand(cmd)
	cmd.Dir = repoRoot
	var combined bytes.Buffer
	cmd.Stdout = &combined
	cmd.Stderr = &combined
	if err := cmd.Run(); err != nil {
		return combined.String(), fmt.Errorf("subtitle transcription failed: %w: %s", err, summarizeText(combined.String(), 1000))
	}
	if !fileExists(outputPath) {
		return combined.String(), fmt.Errorf("subtitle transcription produced no output file")
	}
	return combined.String(), nil
}

type agentExecAttempt struct {
	BackendName string
	Model       string
	UsedDefault bool
}

type agentExecError struct {
	Kind    string
	Attempt agentExecAttempt
	Err     error
	Output  string
}

func (e *agentExecError) Error() string {
	if e == nil {
		return ""
	}
	label := agentExecAttemptLabel(e.Attempt)
	output := sanitizeAgentExecOutput(e.Output)
	if strings.TrimSpace(output) != "" {
		return fmt.Sprintf("%s failed kind=%s: %v: %s", label, e.Kind, e.Err, output)
	}
	return fmt.Sprintf("%s failed kind=%s: %v", label, e.Kind, e.Err)
}

func (e *agentExecError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

func defaultRunAgentExec(ctx context.Context, backend *agentBackend, outputName string, prompt string, model string) ([]byte, string, error) {
	execCtx, cancel := context.WithTimeout(ctx, resolveBackendTimeout(backend))
	defer cancel()
	cmd := exec.CommandContext(execCtx, resolveBackendBin(backend), backend.buildArgs(outputName, prompt, model)...)
	prepareChildCommand(cmd)
	cmd.Dir = repoRoot
	var combined bytes.Buffer
	cmd.Stderr = &combined

	switch backend.outputMode {
	case "stdoutJSON":
		// Claude 风格：stdout 输出 JSON，stderr 输出日志。
		var stdout bytes.Buffer
		cmd.Stdout = &stdout
		if err := cmd.Run(); err != nil {
			combined.WriteString(stdout.String())
			return nil, sanitizeAgentExecOutput(combined.String()), err
		}
		// 从 JSON 中提取 result 字段作为 agent 输出。
		result := extractClaudeResult(stdout.String())
		return []byte(result), combined.String(), nil

	default:
		// Codex 风格：结果写入 outputName 文件，stdout+stderr 合并为日志。
		cmd.Stdout = &combined
		if err := cmd.Run(); err != nil {
			return nil, sanitizeAgentExecOutput(combined.String()), err
		}
		data, err := os.ReadFile(outputName)
		return data, combined.String(), err
	}
}

func sanitizeAgentExecOutput(output string) string {
	text := strings.TrimSpace(output)
	if text == "" {
		return ""
	}
	lower := strings.ToLower(text)
	markers := []string{
		"\n--------\nuser\n",
		"\r\n--------\r\nuser\r\n",
		"\nuser\n",
	}
	cut := -1
	for _, marker := range markers {
		if index := strings.Index(lower, marker); index >= 0 && (cut < 0 || index < cut) {
			cut = index
		}
	}
	if cut >= 0 {
		prefix := strings.TrimSpace(text[:cut])
		if prefix == "" {
			return "[agent prompt redacted]"
		}
		return summarizeText(prefix, 1000) + "\n[agent prompt redacted]"
	}
	return text
}

// extractClaudeResult 从 claude -p --output-format json 的 stdout JSON 中提取
// result 字段。JSON 形如 {"type":"result","result":"...","is_error":false,...}。
// 解析失败时原样返回输入，便于上层报错时仍能看到原始输出。
func extractClaudeResult(stdout string) string {
	text := strings.TrimSpace(stdout)
	if text == "" {
		return ""
	}
	var parsed struct {
		Result  string `json:"result"`
		IsError bool   `json:"is_error"`
	}
	if err := json.Unmarshal([]byte(text), &parsed); err != nil {
		return text
	}
	return parsed.Result
}

func resolveBackendBin(backend *agentBackend) string {
	return firstNonBlank(strings.TrimSpace(os.Getenv(backend.binEnvVar)), backend.defaultBin)
}

func resolveBackendModels(backend *agentBackend) []string {
	if strings.TrimSpace(backend.modelsEnvVar) == "" {
		return resolveBackendDefaultModels(backend)
	}
	value := strings.TrimSpace(os.Getenv(backend.modelsEnvVar))
	if value == "" {
		return resolveBackendDefaultModels(backend)
	}
	parts := strings.Split(value, ",")
	models := make([]string, 0, len(parts))
	seen := make(map[string]bool, len(parts))
	for _, part := range parts {
		model := strings.TrimSpace(part)
		if model == "" || seen[model] {
			continue
		}
		seen[model] = true
		models = append(models, model)
	}
	return models
}

func resolveBackendDefaultModels(backend *agentBackend) []string {
	seen := map[string]bool{}
	models := make([]string, 0, len(backend.defaultModelEnvVars))
	for _, envVar := range backend.defaultModelEnvVars {
		model := strings.TrimSpace(os.Getenv(envVar))
		if model == "" || seen[model] {
			continue
		}
		seen[model] = true
		models = append(models, model)
	}
	return models
}

func resolveBackendTimeout(backend *agentBackend) time.Duration {
	return envDurationSeconds(backend.timeoutEnvVar, backend.defaultTimeout)
}

func resolveBackendAttempts(backend *agentBackend) []agentExecAttempt {
	models := resolveBackendModels(backend)
	attempts := make([]agentExecAttempt, 0, len(models)+1)
	for _, model := range models {
		attempts = append(attempts, agentExecAttempt{BackendName: backend.name, Model: model})
	}
	if len(attempts) > 0 {
		return attempts
	}
	attempts = append(attempts, agentExecAttempt{BackendName: backend.name, UsedDefault: true})
	return attempts
}

// resolveAgentBackends 按 FOCUSLEARNING_SUBTITLE_AGENT_PRIORITY 返回字幕纠错的后端顺序。
func resolveAgentBackends() []*agentBackend {
	order := strings.TrimSpace(os.Getenv("FOCUSLEARNING_SUBTITLE_AGENT_PRIORITY"))
	if order == "" {
		order = "codex,claude"
	}
	known := map[string]*agentBackend{
		"codex":  subtitleCodexBackend,
		"claude": subtitleClaudeBackend,
	}
	backends := make([]*agentBackend, 0, len(known))
	for _, name := range strings.Split(order, ",") {
		name = strings.TrimSpace(name)
		if backend, ok := known[name]; ok {
			backends = append(backends, backend)
		}
	}
	if len(backends) == 0 {
		backends = append(backends, subtitleCodexBackend)
	}
	return backends
}

func executeAgentPrompt(ctx context.Context, prompt string) ([]byte, agentExecAttempt, string, error) {
	return executeAgentPromptWithBackends(ctx, prompt, resolveAgentBackends())
}

func executeAgentPromptWithBackends(ctx context.Context, prompt string, backends []*agentBackend) ([]byte, agentExecAttempt, string, error) {
	outputPath, err := os.CreateTemp("", "focuslock-subtitle-agent-*.json")
	if err != nil {
		return nil, agentExecAttempt{}, "", err
	}
	outputName := outputPath.Name()
	_ = outputPath.Close()
	defer os.Remove(outputName)

	if len(backends) == 0 {
		backends = resolveAgentBackends()
	}
	failures := make([]string, 0)
	var lastAttempt agentExecAttempt
	var lastErr error
	var lastCombined string

	for _, backend := range backends {
		attempts := resolveBackendAttempts(backend)
		for _, attempt := range attempts {
			lastAttempt = attempt
			data, combined, runErr := runAgentExec(ctx, backend, outputName, prompt, attempt.Model)
			if runErr == nil {
				if attempt.UsedDefault {
					log.Printf("[SUBTITLE] agent exec succeeded backend=%s using default model", backend.name)
				} else {
					log.Printf("[SUBTITLE] agent exec succeeded backend=%s model=%s", backend.name, attempt.Model)
				}
				return data, attempt, combined, nil
			}
			kind := backend.classifyError(runErr, combined)
			label := agentExecAttemptLabel(attempt)
			failures = append(failures, fmt.Sprintf("%s:%s", label, kind))
			log.Printf("[SUBTITLE] agent exec failed backend=%s attempt=%s kind=%s err=%v", backend.name, label, kind, runErr)
			lastErr = &agentExecError{Kind: kind, Attempt: attempt, Err: runErr, Output: summarizeText(combined, 1000)}
			lastCombined = combined
			// 模型级错误 → 试同后端的下一个 model，否则停止当前后端继续尝试。
			if kind == "unsupported_model" || kind == "invalid_request" || kind == "unknown_model" {
				continue
			}
			break
		}
	}

	if lastErr != nil {
		return nil, lastAttempt, lastCombined, lastErr
	}
	return nil, lastAttempt, "", &agentExecError{
		Kind:    "no_supported_model",
		Attempt: lastAttempt,
		Err:     errors.New(strings.Join(failures, ", ")),
	}
}

func agentExecAttemptLabel(attempt agentExecAttempt) string {
	if attempt.UsedDefault {
		return attempt.BackendName + ":default"
	}
	return attempt.BackendName + ":" + firstNonBlank(strings.TrimSpace(attempt.Model), "explicit")
}

func classifySubtitleExecError(err error, output string) string {
	text := strings.ToLower(strings.TrimSpace(output))
	errText := ""
	if err != nil {
		errText = strings.ToLower(err.Error())
	}
	combined := errText + "\n" + text
	switch {
	case strings.Contains(combined, "not supported when using"),
		strings.Contains(combined, "\"type\":\"invalid_request_error\""),
		strings.Contains(combined, "\"type\": \"invalid_request_error\""):
		return "unsupported_model"
	case strings.Contains(combined, "unknown model"):
		return "unknown_model"
	case strings.Contains(combined, "authentication"), strings.Contains(combined, "unauthorized"), strings.Contains(combined, "forbidden"):
		return "auth"
	case strings.Contains(combined, "context deadline exceeded"), strings.Contains(combined, "timeout"), strings.Contains(combined, "timed out"):
		return "timeout"
	case strings.Contains(combined, "invalid_request"):
		return "invalid_request"
	default:
		return "execution_failed"
	}
}

func correctSubtitles(path string, info videoInfo, preferredLanguage string) (string, error) {
	corrected, _, err := correctSubtitlesWithSource(path, info, preferredLanguage)
	return corrected, err
}

func correctSubtitlesWithSource(path string, info videoInfo, preferredLanguage string) (string, string, error) {
	cues, err := readSubtitleCuesForCorrection(path)
	if err != nil {
		return "", "", err
	}
	if len(cues) == 0 {
		return "", "", fmt.Errorf("no subtitle cues to correct")
	}
	chunkSize := generatedSubtitleCorrectionChunkSize()
	type correctionChunk struct {
		Index int
		Start int
		End   int
	}
	chunks := []correctionChunk{}
	for start := 0; start < len(cues); start += chunkSize {
		end := start + chunkSize
		if end > len(cues) {
			end = len(cues)
		}
		chunks = append(chunks, correctionChunk{Index: len(chunks), Start: start, End: end})
	}
	concurrency := generatedSubtitleCorrectionConcurrency()
	if concurrency > len(chunks) {
		concurrency = len(chunks)
	}
	log.Printf("[SUBTITLE] correction started cues=%d chunks=%d concurrency=%d", len(cues), len(chunks), concurrency)

	results := make([][]subtitleCueForCorrection, len(chunks))
	sources := make([]string, len(chunks))
	jobs := make(chan correctionChunk)
	var wg sync.WaitGroup
	var mu sync.Mutex
	var firstErr error
	for worker := 0; worker < concurrency; worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for chunk := range jobs {
				mu.Lock()
				cancelled := firstErr != nil
				mu.Unlock()
				if cancelled {
					continue
				}
				correctedChunk, sourceKind, err := correctSubtitleCueChunk(cues[chunk.Start:chunk.End], info, preferredLanguage)
				if err != nil {
					mu.Lock()
					if firstErr == nil {
						firstErr = fmt.Errorf("subtitle correction chunk %d-%d failed: %w", chunk.Start+1, chunk.End, err)
					}
					mu.Unlock()
					continue
				}
				mu.Lock()
				results[chunk.Index] = correctedChunk
				sources[chunk.Index] = sourceKind
				mu.Unlock()
			}
		}()
	}
	for _, chunk := range chunks {
		jobs <- chunk
	}
	close(jobs)
	wg.Wait()
	if firstErr != nil {
		return "", "", firstErr
	}

	corrected := make([]subtitleCueForCorrection, 0, len(cues))
	for _, chunk := range results {
		corrected = append(corrected, chunk...)
	}
	if len(corrected) != len(cues) {
		return "", "", fmt.Errorf("corrected cue count=%d want %d", len(corrected), len(cues))
	}
	sourceKind := "asr"
	for _, source := range sources {
		source = normalizeSubtitleSourceKind(source)
		if source != "" && source != "asr" {
			sourceKind = source
			break
		}
	}
	var out strings.Builder
	out.WriteString("WEBVTT\n\n")
	out.WriteString(generatedSubtitleTimingNote)
	out.WriteString("\n\n")
	for index, cue := range corrected {
		if cue.Timing != cues[index].Timing || cue.Index != cues[index].Index {
			return "", "", fmt.Errorf("corrected cue timing mismatch at index=%d", cues[index].Index)
		}
		text := strings.TrimSpace(cue.Text)
		if text == "" {
			text = strings.TrimSpace(cues[index].Text)
		}
		out.WriteString(cue.Timing)
		out.WriteByte('\n')
		out.WriteString(html.EscapeString(text))
		out.WriteString("\n\n")
	}
	return out.String(), sourceKind, nil
}

func correctSubtitleCueChunk(cues []subtitleCueForCorrection, info videoInfo, preferredLanguage string) ([]subtitleCueForCorrection, string, error) {
	input := struct {
		Title       string                     `json:"title"`
		Uploader    string                     `json:"uploader"`
		Description string                     `json:"description"`
		Language    string                     `json:"language"`
		Cues        []subtitleCueForCorrection `json:"cues"`
	}{
		Title:       info.Title,
		Uploader:    info.Uploader,
		Description: summarizeText(info.Description, 900),
		Language:    preferredLanguage,
		Cues:        cues,
	}
	payload, err := json.Marshal(input)
	if err != nil {
		return nil, "", err
	}
	prompt := buildSubtitleCorrectionPrompt(string(payload))
	ctx, cancel := context.WithTimeout(context.Background(), generatedSubtitleCorrectionTimeout())
	defer cancel()
	data, attempt, _, err := executeAgentPrompt(ctx, prompt)
	if err != nil {
		return nil, "", fmt.Errorf("subtitle correction failed: %w", err)
	}
	parsed, err := parseCorrectedSubtitleCues(data)
	if err != nil {
		return nil, "", fmt.Errorf("parse subtitle correction failed: %w output=%s", err, summarizeText(string(data), 1000))
	}
	if len(parsed) != len(cues) {
		return nil, "", fmt.Errorf("subtitle cue count=%d want %d", len(parsed), len(cues))
	}
	for i := range parsed {
		if parsed[i].Index != cues[i].Index || parsed[i].Timing != cues[i].Timing {
			return nil, "", fmt.Errorf("subtitle correction changed cue identity at chunk offset=%d", i)
		}
	}
	return parsed, normalizeSubtitleSourceKind("asr_" + attempt.BackendName), nil
}

func rebuildSidecarTimelineSubtitleWithASR(sidecarPath string, asrPath string, info videoInfo, preferredLanguage string) (string, string, error) {
	timelineCues, err := readSubtitleCuesForCorrection(sidecarPath)
	if err != nil {
		return "", "", err
	}
	if len(timelineCues) == 0 {
		return "", "", fmt.Errorf("no sidecar subtitle cues to rebuild")
	}
	asrCues, err := readSubtitleCuesForCorrection(asrPath)
	if err != nil {
		return "", "", err
	}
	if len(asrCues) == 0 {
		return "", "", fmt.Errorf("no ASR subtitle cues to reference")
	}
	chunkSize := generatedSubtitleCorrectionChunkSize()
	type rebuildChunk struct {
		Index int
		Start int
		End   int
	}
	chunks := []rebuildChunk{}
	for start := 0; start < len(timelineCues); start += chunkSize {
		end := start + chunkSize
		if end > len(timelineCues) {
			end = len(timelineCues)
		}
		chunks = append(chunks, rebuildChunk{Index: len(chunks), Start: start, End: end})
	}
	concurrency := generatedSubtitleCorrectionConcurrency()
	if concurrency > len(chunks) {
		concurrency = len(chunks)
	}
	log.Printf("[SUBTITLE] timeline rebuild started cues=%d chunks=%d concurrency=%d", len(timelineCues), len(chunks), concurrency)

	results := make([][]subtitleCueForCorrection, len(chunks))
	jobs := make(chan rebuildChunk)
	var wg sync.WaitGroup
	var mu sync.Mutex
	var firstErr error
	for worker := 0; worker < concurrency; worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for chunk := range jobs {
				timelineChunk := timelineCues[chunk.Start:chunk.End]
				asrContext := selectASRCuesForTimelineChunk(timelineChunk, asrCues)
				rewritten, err := rebuildSidecarTimelineCueChunk(timelineChunk, asrContext, info, preferredLanguage)
				mu.Lock()
				if err != nil && firstErr == nil {
					firstErr = fmt.Errorf("sidecar timeline chunk %d-%d failed: %w", chunk.Start+1, chunk.End, err)
				}
				results[chunk.Index] = rewritten
				mu.Unlock()
			}
		}()
	}
	for _, chunk := range chunks {
		jobs <- chunk
	}
	close(jobs)
	wg.Wait()
	if firstErr != nil {
		return "", "", firstErr
	}

	rebuilt := make([]subtitleCueForCorrection, 0, len(timelineCues))
	for _, rewritten := range results {
		rebuilt = append(rebuilt, rewritten...)
	}
	if len(rebuilt) != len(timelineCues) {
		return "", "", fmt.Errorf("rebuilt cue count=%d want %d", len(rebuilt), len(timelineCues))
	}
	var out strings.Builder
	out.WriteString("WEBVTT\n\n")
	out.WriteString(sidecarTimelineAgentNote)
	out.WriteString("\n\n")
	for index, cue := range rebuilt {
		original := timelineCues[index]
		if cue.Index != original.Index || cue.Timing != original.Timing {
			return "", "", fmt.Errorf("rebuilt cue identity mismatch at index=%d", original.Index)
		}
		text := strings.TrimSpace(cue.Text)
		if text == "" {
			text = fallbackTimelineAgentCueText(original, asrCues)
			if text == "" {
				text = "…"
			}
			log.Printf("[SUBTITLE] timeline rebuild empty cue fallback index=%d text=%s", original.Index, summarizeText(text, 80))
		}
		out.WriteString(cue.Timing)
		out.WriteByte('\n')
		out.WriteString(html.EscapeString(text))
		out.WriteString("\n\n")
	}
	return out.String(), "timeline_agent", nil
}

func fallbackTimelineAgentCueText(timelineCue subtitleCueForCorrection, asrCues []subtitleCueForCorrection) string {
	timelineStart, timelineEnd, ok := subtitleCueTimeRange(timelineCue)
	if !ok {
		return ""
	}
	var bestText string
	var bestOverlap int64
	for _, cue := range asrCues {
		asrStart, asrEnd, ok := subtitleCueTimeRange(cue)
		if !ok {
			continue
		}
		overlap := minInt64(timelineEnd, asrEnd) - maxInt64(timelineStart, asrStart)
		if overlap <= 0 || overlap <= bestOverlap {
			continue
		}
		text := strings.TrimSpace(cue.Text)
		if text == "" {
			continue
		}
		bestOverlap = overlap
		bestText = text
	}
	return bestText
}

func minInt64(left int64, right int64) int64 {
	if left < right {
		return left
	}
	return right
}

func selectASRCuesForTimelineChunk(timelineCues []subtitleCueForCorrection, asrCues []subtitleCueForCorrection) []subtitleCueForCorrection {
	if len(timelineCues) == 0 || len(asrCues) == 0 {
		return nil
	}
	startMs := int64(0)
	endMs := int64(0)
	for index, cue := range timelineCues {
		start, end, ok := subtitleCueTimeRange(cue)
		if !ok {
			continue
		}
		if index == 0 || start < startMs {
			startMs = start
		}
		if end > endMs {
			endMs = end
		}
	}
	if endMs <= 0 {
		return asrCues
	}
	const marginMs int64 = 1500
	startMs = maxInt64(0, startMs-marginMs)
	endMs += marginMs
	selected := make([]subtitleCueForCorrection, 0)
	for _, cue := range asrCues {
		start, end, ok := subtitleCueTimeRange(cue)
		if !ok {
			continue
		}
		if end >= startMs && start <= endMs {
			selected = append(selected, cue)
		}
	}
	if len(selected) == 0 {
		return asrCues
	}
	return selected
}

func subtitleCueTimeRange(cue subtitleCueForCorrection) (int64, int64, bool) {
	parts := strings.SplitN(cue.Timing, "-->", 2)
	if len(parts) != 2 {
		return 0, 0, false
	}
	startFields := strings.Fields(strings.TrimSpace(parts[0]))
	endFields := strings.Fields(strings.TrimSpace(parts[1]))
	if len(startFields) == 0 || len(endFields) == 0 {
		return 0, 0, false
	}
	start, startOK := parseSubtitleTimeMs(startFields[0])
	end, endOK := parseSubtitleTimeMs(endFields[0])
	if !startOK || !endOK {
		return 0, 0, false
	}
	return start, end, true
}

func rebuildSidecarTimelineCueChunk(timelineCues []subtitleCueForCorrection, asrCues []subtitleCueForCorrection, info videoInfo, preferredLanguage string) ([]subtitleCueForCorrection, error) {
	input := sidecarTimelineAgentChunkInput{
		Title:        info.Title,
		Uploader:     info.Uploader,
		Description:  summarizeText(info.Description, 900),
		Language:     preferredLanguage,
		TimelineCues: timelineCues,
		ASRCues:      asrCues,
	}
	payload, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	prompt := buildSidecarTimelineAgentPrompt(string(payload))
	ctx, cancel := context.WithTimeout(context.Background(), generatedSubtitleCorrectionTimeout())
	defer cancel()
	data, _, _, err := executeAgentPrompt(ctx, prompt)
	if err != nil {
		return nil, fmt.Errorf("sidecar timeline agent failed: %w", err)
	}
	parsed, err := parseCorrectedSubtitleCues(data)
	if err != nil {
		return nil, fmt.Errorf("parse sidecar timeline agent output failed: %w output=%s", err, summarizeText(string(data), 1000))
	}
	if len(parsed) != len(timelineCues) {
		return nil, fmt.Errorf("sidecar timeline cue count=%d want %d", len(parsed), len(timelineCues))
	}
	for i := range parsed {
		if parsed[i].Index != timelineCues[i].Index || parsed[i].Timing != timelineCues[i].Timing {
			return nil, fmt.Errorf("sidecar timeline agent changed cue identity at chunk offset=%d", i)
		}
	}
	return parsed, nil
}

func buildSidecarTimelineAgentPrompt(payload string) string {
	return "你是影视剧字幕重建器。任务是以现成字幕的时间轴为准，生成目标语言字幕文本。\n" +
		"输入 JSON 包含 title、uploader、description、language、timeline_cues 和 asr_cues。\n" +
		"timeline_cues 来自任意语言的外挂或内嵌字幕，它的 index 和 timing 是最终字幕必须保留的时间轴；text 只作为含义和分段参考。\n" +
		"asr_cues 来自同一视频的目标语言 ASR，只作为目标语言台词、语气、人名、专有名词和原片表达参考。\n" +
		"严格规则：\n" +
		"1. 输出必须只包含 timeline_cues 的 index 和 timing，数量、顺序、index、timing 完全不变，时间轴完全不变，且不得改写 cue 数量。\n" +
		"2. 每条 text 必须是 language 指定的目标语言，不要保留非目标语言台词。\n" +
		"3. 以 asr_cues 为主要目标语言台词依据，以 timeline_cues 的含义辅助理解。\n" +
		"4. 如果 ASR 与现成字幕含义冲突，优先保持目标语言自然台词，不要逐字硬翻现成字幕。\n" +
		"5. 不确定时输出简短自然的目标语言台词，不要编造不存在的长台词。\n" +
		"6. 只返回 JSON 数组，每项包含 index、timing、text，禁止 Markdown 和解释。\n\n" +
		payload
}

func buildSubtitleCorrectionPrompt(payload string) string {
	return "你是影视剧字幕校对器。任务是把 ASR 生成的字幕纠正成更接近原片台词/正式字幕的文本。\n" +
		"可用背景：输入 JSON 里的 title、uploader、description、language 通常包含作品名、季集、频道/系列和简介；请优先利用这些背景判断角色名、地名、作品专有名词、技术词、固定梗和上下文。\n" +
		"如果你能根据作品名、集数、人物关系、已知台词或常见官方字幕判断正确说法，请用更准确的台词修正 ASR 误听；但没有把握时少改，不要臆造新剧情。\n" +
		"如果作品、剧集或歌曲/片尾曲/插曲较明确，可以参考你已知的公开资料、正式字幕、歌词或常见台词来增强纠错；这些资料只能用于修正 ASR 文本，不得凭空补全 ASR 没有识别出的长段内容。\n" +
		"只纠正明显错字、误听、断句、大小写、标点、人名、地名、术语、外来语、假名/汉字转换和常见口语识别错误；保持原语言，不要翻译成另一种语言。\n" +
		"日语字幕要保持日语口语风格，注意人名/称呼、助词、片假名外来语、汉字假名用法和作品专有名词；英语字幕注意角色名、缩写、专名大小写和自然台词。\n" +
		"必须只返回 JSON 数组，每个元素包含 index、timing、text。禁止增删条目，禁止修改 index 和 timing，禁止解释，禁止 Markdown。\n" +
		"保留原语言和口语风格；不确定时保留原文或只做最小改动。\n\n" +
		payload
}

func parseCorrectedSubtitleCues(data []byte) ([]subtitleCueForCorrection, error) {
	text := strings.TrimSpace(string(data))
	text = strings.TrimPrefix(text, "```json")
	text = strings.TrimPrefix(text, "```")
	text = strings.TrimSpace(text)
	text = strings.TrimSuffix(text, "```")
	text = strings.TrimSpace(text)
	var cues []subtitleCueForCorrection
	if err := json.Unmarshal([]byte(text), &cues); err != nil {
		start := strings.Index(text, "[")
		end := strings.LastIndex(text, "]")
		if start < 0 || end <= start {
			return nil, err
		}
		if retryErr := json.Unmarshal([]byte(text[start:end+1]), &cues); retryErr != nil {
			return nil, retryErr
		}
	}
	return cues, nil
}

var subtitleTimingPattern = regexp.MustCompile(`^\d\d:\d\d:\d\d[.,]\d\d\d\s+-->\s+\d\d:\d\d:\d\d[.,]\d\d\d`)

func readSubtitleCuesForCorrection(path string) ([]subtitleCueForCorrection, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	cues := []subtitleCueForCorrection{}
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 1024), 1024*1024)
	var current *subtitleCueForCorrection
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.EqualFold(line, "WEBVTT") {
			continue
		}
		if subtitleTimingPattern.MatchString(line) {
			if current != nil {
				cues = append(cues, *current)
			}
			current = &subtitleCueForCorrection{Index: len(cues) + 1, Timing: strings.ReplaceAll(line, ",", ".")}
			continue
		}
		if current != nil {
			if current.Text != "" {
				current.Text += " "
			}
			current.Text += html.UnescapeString(line)
		}
	}
	if current != nil {
		cues = append(cues, *current)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return cues, nil
}

func generatedSubtitlesEnabled() bool {
	return !envBoolFalse("FOCUSLEARNING_GENERATE_MISSING_SUBTITLES")
}

func generatedSubtitleCorrectionEnabled() bool {
	return !envBoolFalse("FOCUSLEARNING_GENERATED_SUBTITLE_CODEX_CORRECTION")
}

func generatedSubtitlePythonBin() string {
	return firstNonBlank(strings.TrimSpace(os.Getenv("FOCUSLEARNING_SUBTITLE_PYTHON_BIN")), "python3")
}

func generatedSubtitleModel() string {
	return firstNonBlank(strings.TrimSpace(os.Getenv("FOCUSLEARNING_SUBTITLE_WHISPER_MODEL")), "large-v3-turbo")
}

func generatedSubtitleComputeType() string {
	return firstNonBlank(strings.TrimSpace(os.Getenv("FOCUSLEARNING_SUBTITLE_COMPUTE_TYPE")), "int8")
}

func generatedSubtitleTimeout() time.Duration {
	return envDurationSeconds("FOCUSLEARNING_SUBTITLE_TIMEOUT_SECONDS", 4*time.Hour)
}

func generatedSubtitleCorrectionTimeout() time.Duration {
	return envDurationSeconds("FOCUSLEARNING_SUBTITLE_CODEX_TIMEOUT_SECONDS", 20*time.Minute)
}

func generatedSubtitleCorrectionChunkSize() int {
	value := envInt("FOCUSLEARNING_SUBTITLE_CODEX_CHUNK_CUES", 80)
	if value < 10 {
		return 10
	}
	if value > 160 {
		return 160
	}
	return value
}

func generatedSubtitleCorrectionConcurrency() int {
	value := envInt("FOCUSLEARNING_SUBTITLE_CODEX_CONCURRENCY", 4)
	if value < 1 {
		return 1
	}
	if value > 8 {
		return 8
	}
	return value
}

func hasHostedPreferredSubtitleInDir(dir string, preferredLanguage string) bool {
	preferredLanguage = normalizeSubtitleLanguage(preferredLanguage)
	if preferredLanguage == "" {
		return false
	}
	for _, file := range findSubtitleFiles(dir) {
		if normalizeSubtitleLanguage(subtitleLanguage(filepath.Base(file))) == preferredLanguage {
			return true
		}
	}
	return false
}

func hasEmbeddedPreferredSubtitleInDir(dir string, preferredLanguage string) bool {
	preferredLanguage = normalizeSubtitleLanguage(preferredLanguage)
	if preferredLanguage == "" {
		return false
	}
	for _, file := range findSubtitleFiles(dir) {
		if normalizeSubtitleLanguage(subtitleLanguage(filepath.Base(file))) != preferredLanguage {
			continue
		}
		return true
	}
	return false
}

func whisperLanguageHint(language string) string {
	switch normalizeSubtitleLanguage(language) {
	case "zh", "zh-hans", "zh-hant":
		return "zh"
	case "ja":
		return "ja"
	case "en":
		return "en"
	default:
		return ""
	}
}

func subtitleFileLanguageStem(language string) string {
	switch normalizeSubtitleLanguage(language) {
	case "zh", "zh-hans", "zh-hant":
		return "zh-Hans"
	case "ja":
		return "ja"
	case "en":
		return "en"
	default:
		return "und"
	}
}

func safeFilePart(value string) string {
	value = strings.TrimSpace(value)
	var b strings.Builder
	for _, r := range value {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else if b.Len() == 0 || !strings.HasSuffix(b.String(), "-") {
			b.WriteByte('-')
		}
	}
	return strings.Trim(strings.TrimSpace(b.String()), "-")
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func envBoolFalse(name string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(name))) {
	case "0", "false", "no", "off", "disabled":
		return true
	default:
		return false
	}
}

func envDurationSeconds(name string, fallback time.Duration) time.Duration {
	value := envInt(name, 0)
	if value <= 0 {
		return fallback
	}
	return time.Duration(value) * time.Second
}

func envInt(name string, fallback int) int {
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		return fallback
	}
	var parsed int
	if _, err := fmt.Sscanf(value, "%d", &parsed); err != nil || parsed <= 0 {
		return fallback
	}
	return parsed
}
