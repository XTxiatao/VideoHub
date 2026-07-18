package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	defaultAListBaseURL              = "http://127.0.0.1:5244"
	defaultAListRoot                 = "/115/FocusLock"
	alistRawURLCacheTTL              = 15 * time.Minute
	alistBackgroundDirectURLUseDelay = 2 * time.Second
)

var alistPostWriteVerifyRetryDelays = []time.Duration{
	0,
	200 * time.Millisecond,
	500 * time.Millisecond,
	1 * time.Second,
	2 * time.Second,
}

var errAListUnauthorized = errors.New("alist unauthorized")

var alistAuth struct {
	sync.Mutex
	token string
}

var alistRawURLCache struct {
	sync.Mutex
	entries  map[string]alistRawURLCacheEntry
	inflight map[string]*alistRawURLInflight
}

type alistRawURLCacheEntry struct {
	rawURL    string
	fileInfo  alistFileInfo
	expiresAt time.Time
}

type alistRawURLInflight struct {
	done     chan struct{}
	rawURL   string
	fileInfo alistFileInfo
	err      error
}

type alistFileInfo struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	IsDir  bool   `json:"is_dir"`
	RawURL string `json:"raw_url"`
	URL    string `json:"url"`
	Sign   string `json:"sign"`
}

type alistListEntry struct {
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	IsDir    bool   `json:"is_dir"`
	Type     int    `json:"type"`
	Modified string `json:"modified"`
}

func alistBaseURL() string {
	value := strings.TrimRight(strings.TrimSpace(os.Getenv("FOCUSLOCK_ALIST_BASE_URL")), "/")
	if value == "" {
		return defaultAListBaseURL
	}
	return value
}

func alistRootPath() string {
	value := "/" + strings.Trim(strings.TrimSpace(os.Getenv("FOCUSLOCK_ALIST_ROOT")), "/")
	if value == "/" {
		return defaultAListRoot
	}
	return value
}

func alistUsername() string {
	return firstNonBlank(strings.TrimSpace(os.Getenv("FOCUSLOCK_ALIST_USERNAME")), "admin")
}

func alistPassword() string {
	if value := strings.TrimSpace(os.Getenv("FOCUSLOCK_ALIST_PASSWORD")); value != "" {
		return value
	}
	data, err := os.ReadFile(filepath.Join(os.Getenv("HOME"), ".config", "alist", ".admin_password"))
	if err == nil {
		return strings.TrimSpace(string(data))
	}
	return ""
}

func cleanAListRelativePath(relative string) string {
	relative = filepath.ToSlash(strings.Trim(strings.TrimSpace(relative), "/"))
	clean := filepath.ToSlash(filepath.Clean(relative))
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return ""
	}
	return clean
}

func alistRemotePath(relative string) string {
	relative = cleanAListRelativePath(relative)
	if relative == "" {
		return ""
	}
	return strings.TrimRight(alistRootPath(), "/") + "/" + relative
}

func alistRawURLForRelative(ctx context.Context, relative string) (string, alistFileInfo, error) {
	return alistRawURLForRelativeWithForce(ctx, relative, false)
}

func alistRawURLForRelativeFresh(ctx context.Context, relative string) (string, alistFileInfo, error) {
	return alistRawURLForRelativeWithForce(ctx, relative, true)
}

func waitBeforeUsingAListDirectURL(stage string, relative string, rawURL string) {
	if strings.TrimSpace(rawURL) == "" || alistBackgroundDirectURLUseDelay <= 0 {
		return
	}
	log.Printf(
		"[YOUTUBE][ALIST] wait before direct url use stage=%s relative=%s delayMs=%d url=%s",
		strings.TrimSpace(stage),
		relative,
		alistBackgroundDirectURLUseDelay.Milliseconds(),
		summarizeVideoURLForLog(rawURL),
	)
	time.Sleep(alistBackgroundDirectURLUseDelay)
}

func alistRawURLForRelativeWithForce(ctx context.Context, relative string, force bool) (string, alistFileInfo, error) {
	remotePath := alistRemotePath(relative)
	if remotePath == "" {
		return "", alistFileInfo{}, fmt.Errorf("empty alist path")
	}
	if force {
		log.Printf("[YOUTUBE][ALIST][raw-url-cache] force refresh path=%s", remotePath)
		uncacheAListRawURL(remotePath)
	} else if rawURL, fileInfo, ok := cachedAListRawURL(remotePath); ok {
		return rawURL, fileInfo, nil
	}
	if inflight := joinAListRawURLInflight(remotePath); inflight != nil {
		log.Printf("[YOUTUBE][ALIST][raw-url-cache] join inflight path=%s", remotePath)
		select {
		case <-inflight.done:
			return inflight.rawURL, inflight.fileInfo, inflight.err
		case <-ctx.Done():
			return "", alistFileInfo{}, ctx.Err()
		}
	}
	started := time.Now()
	rawURL, fileInfo, err := alistRawURLForRemotePath(ctx, remotePath)
	finishAListRawURLInflight(remotePath, rawURL, fileInfo, err)
	durationMs := time.Since(started).Milliseconds()
	if err != nil {
		log.Printf("[YOUTUBE][ALIST][raw-url-cache] fetch failed path=%s durationMs=%d err=%v", remotePath, durationMs, err)
	} else {
		log.Printf("[YOUTUBE][ALIST][raw-url-cache] store path=%s ttlMs=%d size=%d durationMs=%d", remotePath, alistRawURLCacheTTL.Milliseconds(), fileInfo.Size, durationMs)
	}
	return rawURL, fileInfo, err
}

func cachedAListRawURL(remotePath string) (string, alistFileInfo, bool) {
	now := time.Now()
	alistRawURLCache.Lock()
	var rawURL string
	var fileInfo alistFileInfo
	var ok bool
	var reason string
	var ttlMs int64
	if alistRawURLCache.entries == nil {
		alistRawURLCache.entries = map[string]alistRawURLCacheEntry{}
		reason = "empty"
	} else {
		entry, found := alistRawURLCache.entries[remotePath]
		switch {
		case !found:
			reason = "not_found"
		case entry.rawURL == "":
			delete(alistRawURLCache.entries, remotePath)
			reason = "blank"
		case now.After(entry.expiresAt):
			delete(alistRawURLCache.entries, remotePath)
			ttlMs = entry.expiresAt.Sub(now).Milliseconds()
			reason = "expired"
		default:
			rawURL = entry.rawURL
			fileInfo = entry.fileInfo
			ttlMs = entry.expiresAt.Sub(now).Milliseconds()
			ok = true
		}
	}
	alistRawURLCache.Unlock()
	if ok {
		log.Printf("[YOUTUBE][ALIST][raw-url-cache] hit path=%s ttlMs=%d size=%d", remotePath, ttlMs, fileInfo.Size)
		return rawURL, fileInfo, true
	}
	if reason == "" {
		reason = "not_found"
	}
	if ttlMs != 0 {
		log.Printf("[YOUTUBE][ALIST][raw-url-cache] miss path=%s reason=%s ttlMs=%d", remotePath, reason, ttlMs)
	} else {
		log.Printf("[YOUTUBE][ALIST][raw-url-cache] miss path=%s reason=%s", remotePath, reason)
	}
	return "", alistFileInfo{}, false
}

func joinAListRawURLInflight(remotePath string) *alistRawURLInflight {
	alistRawURLCache.Lock()
	defer alistRawURLCache.Unlock()
	if alistRawURLCache.inflight == nil {
		alistRawURLCache.inflight = map[string]*alistRawURLInflight{}
	}
	if existing := alistRawURLCache.inflight[remotePath]; existing != nil {
		return existing
	}
	alistRawURLCache.inflight[remotePath] = &alistRawURLInflight{done: make(chan struct{})}
	return nil
}

func finishAListRawURLInflight(remotePath string, rawURL string, fileInfo alistFileInfo, err error) {
	alistRawURLCache.Lock()
	defer alistRawURLCache.Unlock()
	if err == nil && rawURL != "" {
		if alistRawURLCache.entries == nil {
			alistRawURLCache.entries = map[string]alistRawURLCacheEntry{}
		}
		alistRawURLCache.entries[remotePath] = alistRawURLCacheEntry{
			rawURL:    rawURL,
			fileInfo:  fileInfo,
			expiresAt: time.Now().Add(alistRawURLCacheTTL),
		}
	}
	if inflight := alistRawURLCache.inflight[remotePath]; inflight != nil {
		inflight.rawURL = rawURL
		inflight.fileInfo = fileInfo
		inflight.err = err
		close(inflight.done)
		delete(alistRawURLCache.inflight, remotePath)
	}
}

func alistRawURLForRemotePath(ctx context.Context, remotePath string) (string, alistFileInfo, error) {
	var response struct {
		Code    int           `json:"code"`
		Message string        `json:"message"`
		Data    alistFileInfo `json:"data"`
	}
	if err := alistPostJSON(ctx, "/api/fs/get", map[string]any{"path": remotePath}, &response); err != nil {
		return "", alistFileInfo{}, err
	}
	if response.Code != 200 {
		return "", alistFileInfo{}, fmt.Errorf("alist fs/get code=%d message=%s", response.Code, response.Message)
	}
	rawURL := firstNonBlank(strings.TrimSpace(response.Data.RawURL), strings.TrimSpace(response.Data.URL))
	if rawURL == "" {
		return "", response.Data, fmt.Errorf("alist fs/get returned empty raw_url path=%s", remotePath)
	}
	return rawURL, response.Data, nil
}

func alistListRelative(ctx context.Context, relative string) ([]alistListEntry, error) {
	return alistListRelativeWithRefresh(ctx, relative, false)
}

func alistListRelativeFresh(ctx context.Context, relative string) ([]alistListEntry, error) {
	return alistListRelativeWithRefresh(ctx, relative, true)
}

func alistRefreshRemoteDir(ctx context.Context, remoteDir string) error {
	remoteDir = "/" + strings.Trim(strings.TrimSpace(remoteDir), "/")
	if remoteDir == "/" {
		return nil
	}
	var response struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			Content []alistListEntry `json:"content"`
			Total   int              `json:"total"`
		} `json:"data"`
	}
	if err := alistPostJSON(ctx, "/api/fs/list", map[string]any{
		"path":     remoteDir,
		"page":     1,
		"per_page": 1,
		"refresh":  true,
	}, &response); err != nil {
		return err
	}
	if response.Code != 200 {
		return fmt.Errorf("alist fs/list refresh code=%d message=%s path=%s", response.Code, response.Message, remoteDir)
	}
	return nil
}

func alistListRelativeWithRefresh(ctx context.Context, relative string, refresh bool) ([]alistListEntry, error) {
	remotePath := alistRemotePath(relative)
	if remotePath == "" {
		return nil, fmt.Errorf("empty alist list path")
	}
	return alistListRemoteDirWithRefresh(ctx, remotePath, refresh)
}

func alistListRemoteDirWithRefresh(ctx context.Context, remotePath string, refresh bool) ([]alistListEntry, error) {
	remotePath = "/" + strings.Trim(strings.TrimSpace(remotePath), "/")
	if remotePath == "/" {
		return nil, fmt.Errorf("empty alist list path")
	}
	const pageSize = 500
	result := []alistListEntry{}
	for page := 1; ; page++ {
		var response struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
			Data    struct {
				Content []alistListEntry `json:"content"`
				Total   int              `json:"total"`
			} `json:"data"`
		}
		if err := alistPostJSON(ctx, "/api/fs/list", map[string]any{
			"path":     remotePath,
			"page":     page,
			"per_page": pageSize,
			"refresh":  refresh,
		}, &response); err != nil {
			return nil, err
		}
		if response.Code != 200 {
			return nil, fmt.Errorf("alist fs/list code=%d message=%s path=%s", response.Code, response.Message, remotePath)
		}
		result = append(result, response.Data.Content...)
		if len(response.Data.Content) == 0 || len(result) >= response.Data.Total || len(response.Data.Content) < pageSize {
			break
		}
	}
	return result, nil
}

func alistMoveRelative(ctx context.Context, sourceRelative string, targetRelative string) error {
	sourceRemote := alistRemotePath(sourceRelative)
	targetRemote := alistRemotePath(targetRelative)
	if sourceRemote == "" || targetRemote == "" {
		return fmt.Errorf("empty alist move path source=%q target=%q", sourceRelative, targetRelative)
	}
	if sourceRemote == targetRemote {
		return nil
	}
	if err := alistEnsureRemoteDir(ctx, filepath.ToSlash(filepath.Dir(targetRemote))); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, "MOVE", alistWebDAVURL(sourceRemote), nil)
	if err != nil {
		return err
	}
	req.SetBasicAuth(alistUsername(), alistPassword())
	req.Header.Set("Destination", alistWebDAVURL(targetRemote))
	req.Header.Set("Overwrite", "T")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("alist webdav move http status=%d source=%s target=%s body=%s", resp.StatusCode, sourceRemote, targetRemote, summarizeText(string(body), 500))
	}
	uncacheAListRawURL(sourceRemote, targetRemote)
	alistRefreshMovedParents(ctx, sourceRemote, targetRemote)
	return nil
}

func alistRefreshMovedParents(ctx context.Context, sourceRemote string, targetRemote string) {
	parents := []string{path.Dir(sourceRemote), path.Dir(targetRemote)}
	seen := map[string]bool{}
	for _, parent := range parents {
		if parent == "." || parent == "" || seen[parent] {
			continue
		}
		seen[parent] = true
		if err := alistRefreshRemoteDir(ctx, parent); err != nil {
			log.Printf("[YOUTUBE][ALIST] post-move parent refresh failed parent=%s err=%v", parent, err)
		} else {
			log.Printf("[YOUTUBE][ALIST] post-move parent refreshed parent=%s", parent)
		}
	}
}

func alistDeleteRelative(ctx context.Context, relative string) error {
	remotePath := alistRemotePath(relative)
	if remotePath == "" {
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, alistWebDAVURL(remotePath), nil)
	if err != nil {
		return err
	}
	req.SetBasicAuth(alistUsername(), alistPassword())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusAccepted {
		webdavErr := fmt.Errorf("alist webdav delete http status=%d path=%s body=%s", resp.StatusCode, remotePath, summarizeText(string(body), 500))
		if resp.StatusCode == http.StatusMethodNotAllowed {
			if err := alistRemoveRemotePath(ctx, remotePath); err != nil {
				return fmt.Errorf("%w; alist fs/remove fallback failed: %v", webdavErr, err)
			}
			uncacheAListRawURL(remotePath)
			return nil
		}
		return webdavErr
	}
	uncacheAListRawURL(remotePath)
	return nil
}

func alistRemoveRemotePath(ctx context.Context, remotePath string) error {
	remotePath = "/" + strings.Trim(strings.TrimSpace(remotePath), "/")
	if remotePath == "/" {
		return nil
	}
	parent := path.Dir(remotePath)
	name := path.Base(remotePath)
	if parent == "." || parent == "" || name == "." || name == "/" {
		return fmt.Errorf("invalid alist remove path=%s", remotePath)
	}
	var response struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	if err := alistPostJSON(ctx, "/api/fs/remove", map[string]any{
		"dir":   parent,
		"names": []string{name},
	}, &response); err != nil {
		return err
	}
	if response.Code != 200 {
		return fmt.Errorf("alist fs/remove code=%d message=%s path=%s", response.Code, response.Message, remotePath)
	}
	return nil
}

func uncacheAListRawURL(remotePaths ...string) {
	alistRawURLCache.Lock()
	defer alistRawURLCache.Unlock()
	for _, remotePath := range remotePaths {
		delete(alistRawURLCache.entries, remotePath)
	}
}

func alistPostJSON(ctx context.Context, apiPath string, payload any, out any) error {
	return alistRequestJSON(ctx, http.MethodPost, apiPath, payload, out)
}

func alistRequestJSON(ctx context.Context, method string, apiPath string, payload any, out any) error {
	token, err := alistToken(ctx)
	if err != nil {
		return err
	}
	if err := alistRequestJSONWithToken(ctx, method, apiPath, payload, token, out); err != nil {
		invalidateAListToken(token)
		token, tokenErr := alistToken(ctx)
		if tokenErr != nil {
			return err
		}
		return alistRequestJSONWithToken(ctx, method, apiPath, payload, token, out)
	}
	return nil
}

func alistPostJSONWithToken(ctx context.Context, apiPath string, payload any, token string, out any) error {
	return alistRequestJSONWithToken(ctx, http.MethodPost, apiPath, payload, token, out)
}

func alistRequestJSONWithToken(ctx context.Context, method string, apiPath string, payload any, token string, out any) error {
	var requestBody io.Reader
	if payload != nil {
		body, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		requestBody = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, alistBaseURL()+apiPath, requestBody)
	if err != nil {
		return err
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if strings.TrimSpace(token) != "" {
		req.Header.Set("Authorization", token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return errAListUnauthorized
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("alist http status=%d", resp.StatusCode)
	}
	var responseBody json.RawMessage
	if err := json.NewDecoder(resp.Body).Decode(&responseBody); err != nil {
		return err
	}
	var envelope struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(responseBody, &envelope); err != nil {
		return err
	}
	if envelope.Code == http.StatusUnauthorized {
		return fmt.Errorf("%w: %s", errAListUnauthorized, strings.TrimSpace(envelope.Message))
	}
	return json.Unmarshal(responseBody, out)
}

type alistStorageRecord struct {
	ID              int    `json:"id"`
	MountPath       string `json:"mount_path"`
	Order           int    `json:"order"`
	Driver          string `json:"driver"`
	CacheExpiration int    `json:"cache_expiration"`
	Addition        string `json:"addition"`
	Remark          string `json:"remark"`
	Disabled        bool   `json:"disabled"`
	DisableIndex    bool   `json:"disable_index"`
	EnableSign      bool   `json:"enable_sign"`
	OrderBy         string `json:"order_by"`
	OrderDirection  string `json:"order_direction"`
	ExtractFolder   string `json:"extract_folder"`
	WebProxy        bool   `json:"web_proxy"`
	WebDAVPolicy    string `json:"webdav_policy"`
	ProxyRange      bool   `json:"proxy_range"`
	DownProxyURL    string `json:"down_proxy_url"`
	DownProxySign   bool   `json:"down_proxy_sign"`
}

func probeOneOneFiveAList(ctx context.Context) (bool, error) {
	var response struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	err := alistPostJSON(ctx, "/api/fs/list", map[string]any{
		"path":     alistRootPath(),
		"page":     1,
		"per_page": 1,
		"refresh":  true,
	}, &response)
	if err != nil {
		return false, err
	}
	if response.Code != http.StatusOK {
		if isOneOneFiveAuthorizationFailure(response.Message) {
			log.Printf("[ALIST][115_AUTH] storage probe requires authorization code=%d message=%s", response.Code, summarizeText(response.Message, 300))
			return false, nil
		}
		return false, fmt.Errorf("AList 115 storage probe code=%d message=%s", response.Code, response.Message)
	}
	return true, nil
}

func isOneOneFiveAuthorizationFailure(message string) bool {
	normalized := strings.ToLower(strings.TrimSpace(message))
	markers := []string{
		"401401",
		"no auth",
		"unauthor",
		"refresh token",
		"refresh 115 token",
		"refresh_token",
		"access token",
		"access_token",
		"token expired",
		"invalid token",
	}
	for _, marker := range markers {
		if strings.Contains(normalized, marker) {
			return true
		}
	}
	return false
}

func updateOneOneFiveAListCredentials(ctx context.Context, refreshToken string, accessToken string) error {
	refreshToken = strings.TrimSpace(refreshToken)
	accessToken = strings.TrimSpace(accessToken)
	if refreshToken == "" {
		return fmt.Errorf("115 refresh token is empty")
	}
	var listResponse struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			Content []alistStorageRecord `json:"content"`
		} `json:"data"`
	}
	if err := alistRequestJSON(ctx, http.MethodGet, "/api/admin/storage/list", nil, &listResponse); err != nil {
		return fmt.Errorf("list AList storage: %w", err)
	}
	if listResponse.Code != http.StatusOK {
		return fmt.Errorf("list AList storage code=%d message=%s", listResponse.Code, listResponse.Message)
	}
	storage, ok := selectOneOneFiveAListStorage(listResponse.Data.Content)
	if !ok {
		return fmt.Errorf("AList 115 Open storage not found")
	}
	addition := map[string]any{}
	if err := json.Unmarshal([]byte(storage.Addition), &addition); err != nil {
		return fmt.Errorf("decode AList 115 storage addition: %w", err)
	}
	addition["refresh_token"] = refreshToken
	if accessToken != "" {
		addition["AccessToken"] = accessToken
	}
	additionJSON, err := json.Marshal(addition)
	if err != nil {
		return err
	}
	payload := map[string]any{
		"id":               storage.ID,
		"mount_path":       storage.MountPath,
		"order":            storage.Order,
		"driver":           storage.Driver,
		"cache_expiration": storage.CacheExpiration,
		"addition":         string(additionJSON),
		"remark":           storage.Remark,
		"disabled":         storage.Disabled,
		"disable_index":    storage.DisableIndex,
		"enable_sign":      storage.EnableSign,
		"order_by":         storage.OrderBy,
		"order_direction":  storage.OrderDirection,
		"extract_folder":   storage.ExtractFolder,
		"web_proxy":        storage.WebProxy,
		"webdav_policy":    storage.WebDAVPolicy,
		"proxy_range":      storage.ProxyRange,
		"down_proxy_url":   storage.DownProxyURL,
		"down_proxy_sign":  storage.DownProxySign,
	}
	var updateResponse struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	if err := alistPostJSON(ctx, "/api/admin/storage/update", payload, &updateResponse); err != nil {
		return fmt.Errorf("update AList 115 storage: %w", err)
	}
	if updateResponse.Code != http.StatusOK {
		return fmt.Errorf("update AList 115 storage code=%d message=%s", updateResponse.Code, updateResponse.Message)
	}
	var loadResponse struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	if err := alistPostJSON(ctx, "/api/admin/storage/load_all", map[string]any{}, &loadResponse); err != nil {
		return fmt.Errorf("reload AList storage: %w", err)
	}
	if loadResponse.Code != http.StatusOK {
		return fmt.Errorf("reload AList storage code=%d message=%s", loadResponse.Code, loadResponse.Message)
	}
	for attempt, delay := range []time.Duration{0, 500 * time.Millisecond, time.Second, 2 * time.Second, 3 * time.Second} {
		if delay > 0 {
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
		}
		healthy, probeErr := probeOneOneFiveAList(ctx)
		if probeErr == nil && healthy {
			log.Printf("[ALIST][115_AUTH] credential update verified storage=%d mount=%s attempt=%d", storage.ID, storage.MountPath, attempt+1)
			return nil
		}
		if probeErr != nil {
			log.Printf("[ALIST][115_AUTH] post-update verification failed storage=%d attempt=%d err=%v", storage.ID, attempt+1, probeErr)
		}
	}
	return fmt.Errorf("AList 115 directory verification failed after credential update")
}

func selectOneOneFiveAListStorage(storages []alistStorageRecord) (alistStorageRecord, bool) {
	rootParts := strings.Split(strings.Trim(alistRootPath(), "/"), "/")
	mountPath := ""
	if len(rootParts) > 0 && strings.TrimSpace(rootParts[0]) != "" {
		mountPath = "/" + rootParts[0]
	}
	for _, storage := range storages {
		if strings.EqualFold(strings.TrimSpace(storage.Driver), "115 Open") && strings.TrimRight(strings.TrimSpace(storage.MountPath), "/") == mountPath {
			return storage, true
		}
	}
	for _, storage := range storages {
		if strings.EqualFold(strings.TrimSpace(storage.Driver), "115 Open") {
			return storage, true
		}
	}
	return alistStorageRecord{}, false
}

func invalidateAListToken(token string) {
	alistAuth.Lock()
	defer alistAuth.Unlock()
	if alistAuth.token == token {
		alistAuth.token = ""
	}
}

func alistMkdir(ctx context.Context, remoteDir string) error {
	remoteDir = "/" + strings.Trim(strings.TrimSpace(remoteDir), "/")
	if remoteDir == "/" {
		return nil
	}
	var response struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	if err := alistPostJSON(ctx, "/api/fs/mkdir", map[string]any{"path": remoteDir}, &response); err != nil {
		return err
	}
	if response.Code != 200 {
		return fmt.Errorf("alist mkdir code=%d message=%s path=%s", response.Code, response.Message, remoteDir)
	}
	return nil
}

func alistEnsureRemoteDir(ctx context.Context, remoteDir string) error {
	remoteDir = "/" + strings.Trim(strings.TrimSpace(remoteDir), "/")
	if remoteDir == "/" {
		return nil
	}
	parts := strings.Split(strings.Trim(remoteDir, "/"), "/")
	current := ""
	for _, part := range parts {
		if strings.TrimSpace(part) == "" {
			continue
		}
		current += "/" + part
		if err := alistMkdir(ctx, current); err != nil && !strings.Contains(strings.ToLower(err.Error()), "exist") {
			return err
		}
	}
	return nil
}

func alistUploadFile(ctx context.Context, localPath string, relative string) error {
	remotePath := alistRemotePath(relative)
	if remotePath == "" {
		return fmt.Errorf("empty alist upload path")
	}
	if err := alistEnsureRemoteDir(ctx, filepath.ToSlash(filepath.Dir(remotePath))); err != nil {
		return err
	}
	file, err := os.Open(localPath)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, alistWebDAVURL(remotePath), file)
	if err != nil {
		return err
	}
	req.ContentLength = info.Size()
	req.SetBasicAuth(alistUsername(), alistPassword())
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Overwrite", "T")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("alist webdav upload http status=%d path=%s body=%s", resp.StatusCode, remotePath, summarizeText(string(body), 500))
	}
	if _, err := alistRefreshAndVerifyUploadedFile(ctx, relative); err != nil {
		return err
	}
	return nil
}

func alistUploadFileReplacingSameName(ctx context.Context, localPath string, relative string) error {
	cleanRelative := cleanAListRelativePath(relative)
	remotePath := alistRemotePath(cleanRelative)
	if remotePath == "" {
		return fmt.Errorf("empty alist upload path")
	}
	info, err := os.Stat(localPath)
	if err != nil {
		return err
	}
	if info.IsDir() {
		return fmt.Errorf("alist upload local path is directory: %s", localPath)
	}
	remoteDir := path.Dir(remotePath)
	fileName := path.Base(remotePath)
	if err := alistEnsureRemoteDir(ctx, remoteDir); err != nil {
		return err
	}
	if err := alistDeleteAllRemoteDirEntriesNamed(ctx, remoteDir, fileName); err != nil {
		return err
	}
	if err := alistUploadFile(ctx, localPath, cleanRelative); err != nil {
		return err
	}
	return alistRefreshAndVerifyUniqueUploadedFile(ctx, cleanRelative, info.Size())
}

func alistDeleteAllRemoteDirEntriesNamed(ctx context.Context, remoteDir string, fileName string) error {
	remoteDir = "/" + strings.Trim(strings.TrimSpace(remoteDir), "/")
	fileName = strings.TrimSpace(fileName)
	if remoteDir == "/" || fileName == "" || fileName == "." || strings.Contains(fileName, "/") {
		return fmt.Errorf("invalid alist same-name delete target dir=%q name=%q", remoteDir, fileName)
	}
	var lastErr error
	for attempt, delay := range alistPostWriteVerifyRetryDelays {
		if delay > 0 {
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
		}
		entries, err := alistListRemoteDirWithRefresh(ctx, remoteDir, true)
		if err != nil {
			lastErr = err
			log.Printf("[YOUTUBE][ALIST] same-name pre-upload list failed dir=%s name=%s attempt=%d/%d err=%v", remoteDir, fileName, attempt+1, len(alistPostWriteVerifyRetryDelays), err)
			continue
		}
		matches := 0
		for _, entry := range entries {
			if entry.Name == fileName {
				matches++
			}
		}
		if matches == 0 {
			return nil
		}
		log.Printf("[YOUTUBE][ALIST] deleting same-name remote entries dir=%s name=%s count=%d attempt=%d/%d", remoteDir, fileName, matches, attempt+1, len(alistPostWriteVerifyRetryDelays))
		if err := alistRemoveRemotePath(ctx, path.Join(remoteDir, fileName)); err != nil {
			return err
		}
		uncacheAListRawURL(path.Join(remoteDir, fileName))
		lastErr = fmt.Errorf("same-name remote entries still existed dir=%s name=%s count=%d", remoteDir, fileName, matches)
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("same-name delete verification did not run")
	}
	return fmt.Errorf("alist same-name delete verification failed: %w", lastErr)
}

func alistRefreshAndVerifyUploadedFile(ctx context.Context, relative string) (alistFileInfo, error) {
	remotePath := alistRemotePath(relative)
	if remotePath == "" {
		return alistFileInfo{}, fmt.Errorf("empty alist upload verification path")
	}
	parent := path.Dir(remotePath)
	var lastErr error
	for attempt, delay := range alistPostWriteVerifyRetryDelays {
		if delay > 0 {
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return alistFileInfo{}, ctx.Err()
			case <-timer.C:
			}
		}
		uncacheAListRawURL(remotePath)
		if err := alistRefreshRemoteDir(ctx, parent); err != nil {
			lastErr = fmt.Errorf("refresh parent failed: %w", err)
			log.Printf("[YOUTUBE][ALIST] post-upload parent refresh failed path=%s parent=%s attempt=%d/%d err=%v", remotePath, parent, attempt+1, len(alistPostWriteVerifyRetryDelays), err)
			continue
		}
		rawURL, fileInfo, err := alistRawURLForRelativeFresh(ctx, relative)
		if err == nil {
			log.Printf("[YOUTUBE][ALIST] post-upload verified path=%s attempt=%d/%d size=%d url=%s", remotePath, attempt+1, len(alistPostWriteVerifyRetryDelays), fileInfo.Size, summarizeVideoURLForLog(rawURL))
			return fileInfo, nil
		}
		lastErr = err
		log.Printf("[YOUTUBE][ALIST] post-upload verification failed path=%s attempt=%d/%d err=%v", remotePath, attempt+1, len(alistPostWriteVerifyRetryDelays), err)
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("verification did not run")
	}
	return alistFileInfo{}, fmt.Errorf("alist webdav upload verification failed path=%s: %w", remotePath, lastErr)
}

func alistRefreshAndVerifyUniqueUploadedFile(ctx context.Context, relative string, expectedSize int64) error {
	cleanRelative := cleanAListRelativePath(relative)
	remotePath := alistRemotePath(cleanRelative)
	if remotePath == "" {
		return fmt.Errorf("empty alist upload unique verification path")
	}
	parent := path.Dir(remotePath)
	fileName := path.Base(remotePath)
	var lastErr error
	for attempt, delay := range alistPostWriteVerifyRetryDelays {
		if delay > 0 {
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
		}
		uncacheAListRawURL(remotePath)
		entries, err := alistListRemoteDirWithRefresh(ctx, parent, true)
		if err != nil {
			lastErr = err
			log.Printf("[YOUTUBE][ALIST] post-upload unique list failed path=%s attempt=%d/%d err=%v", remotePath, attempt+1, len(alistPostWriteVerifyRetryDelays), err)
			continue
		}
		matches := []alistListEntry{}
		for _, entry := range entries {
			if entry.Name == fileName {
				matches = append(matches, entry)
			}
		}
		switch {
		case len(matches) == 1 && !matches[0].IsDir && matches[0].Size == expectedSize:
			log.Printf("[YOUTUBE][ALIST] post-upload unique verified path=%s attempt=%d/%d size=%d", remotePath, attempt+1, len(alistPostWriteVerifyRetryDelays), matches[0].Size)
			return nil
		case len(matches) == 1 && matches[0].IsDir:
			lastErr = fmt.Errorf("remote path is directory")
		case len(matches) == 1:
			lastErr = fmt.Errorf("remote size=%d want %d", matches[0].Size, expectedSize)
		default:
			lastErr = fmt.Errorf("same-name count=%d want 1", len(matches))
		}
		log.Printf("[YOUTUBE][ALIST] post-upload unique verification failed path=%s attempt=%d/%d err=%v", remotePath, attempt+1, len(alistPostWriteVerifyRetryDelays), lastErr)
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("unique verification did not run")
	}
	return fmt.Errorf("alist upload unique verification failed path=%s: %w", remotePath, lastErr)
}

func alistWebDAVURL(remotePath string) string {
	parts := []string{}
	for _, part := range strings.Split(strings.Trim(remotePath, "/"), "/") {
		if part != "" {
			parts = append(parts, url.PathEscape(part))
		}
	}
	return alistBaseURL() + "/dav/" + strings.Join(parts, "/")
}

func alistWebDAVURLForRelative(relative string) (string, error) {
	remotePath := alistRemotePath(relative)
	if remotePath == "" {
		return "", fmt.Errorf("empty alist webdav path")
	}
	return alistWebDAVURL(remotePath), nil
}

func alistWebDAVAuthorizationHeader() string {
	password := alistPassword()
	if password == "" {
		return ""
	}
	token := base64.StdEncoding.EncodeToString([]byte(alistUsername() + ":" + password))
	return "Authorization: Basic " + token + "\r\n"
}

func alistToken(ctx context.Context) (string, error) {
	alistAuth.Lock()
	defer alistAuth.Unlock()
	if alistAuth.token != "" {
		return alistAuth.token, nil
	}
	password := alistPassword()
	if password == "" {
		return "", fmt.Errorf("alist password is empty")
	}
	var response struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			Token string `json:"token"`
		} `json:"data"`
	}
	loginCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := alistPostJSONWithToken(loginCtx, "/api/auth/login", map[string]string{
		"username": alistUsername(),
		"password": password,
	}, "", &response); err != nil {
		return "", err
	}
	if response.Code != 200 || strings.TrimSpace(response.Data.Token) == "" {
		return "", fmt.Errorf("alist login failed code=%d message=%s", response.Code, response.Message)
	}
	alistAuth.token = response.Data.Token
	return response.Data.Token, nil
}
