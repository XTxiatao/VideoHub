package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	defaultOneOneFiveOAuthBaseURL = "https://api.alistgo.com"
	defaultOneOneFiveAppID        = "100197303"
	defaultOneOneFiveQRMaxAge     = 240 * time.Second
	defaultOneOneFivePollInterval = 2 * time.Second
	maxOneOneFiveQRCodeBytes      = 2 << 20

	oneOneFiveAuthHealthy  = "healthy"
	oneOneFiveAuthWaiting  = "waiting"
	oneOneFiveAuthScanned  = "scanned"
	oneOneFiveAuthUpdating = "updating"
	oneOneFiveAuthSuccess  = "success"
	oneOneFiveAuthFailed   = "failed"
	oneOneFiveAuthExpired  = "expired"
)

var errOneOneFiveAuthSessionNotFound = errors.New("115 auth session not found")

type oneOneFiveAuthPublicStatus struct {
	Status       string `json:"status"`
	SessionID    string `json:"sessionId,omitempty"`
	Message      string `json:"message"`
	QRURL        string `json:"qrUrl,omitempty"`
	QRVersion    int64  `json:"qrVersion,omitempty"`
	CodeVerifier string `json:"-"`
	RefreshToken string `json:"-"`
	AccessToken  string `json:"-"`
}

type oneOneFiveDeviceCode struct {
	UID          string
	CodeVerifier string
	QRCode       string
	Sign         string
	Version      int64
	CreatedAt    time.Time
}

type oneOneFiveAuthSession struct {
	ID          string
	Status      string
	Message     string
	DeviceCode  oneOneFiveDeviceCode
	QRBytes     []byte
	ContentType string
}

type oneOneFiveAuthOptions struct {
	Probe           func(context.Context) (bool, error)
	Update          func(context.Context, string, string) error
	OAuthHTTPClient *http.Client
	OAuthBaseURL    string
	AppID           string
	QRMaxAge        time.Duration
	PollInterval    time.Duration
	Now             func() time.Time
	AutoPoll        bool
}

type oneOneFiveAuthManager struct {
	mu               sync.Mutex
	session          *oneOneFiveAuthSession
	probe            func(context.Context) (bool, error)
	update           func(context.Context, string, string) error
	httpClient       *http.Client
	oauthBaseURL     string
	appID            string
	qrMaxAge         time.Duration
	pollInterval     time.Duration
	now              func() time.Time
	autoPoll         bool
	createDeviceCode func(context.Context) (oneOneFiveDeviceCode, []byte, error)
}

func newOneOneFiveAuthManager(options oneOneFiveAuthOptions) *oneOneFiveAuthManager {
	manager := &oneOneFiveAuthManager{
		probe:        options.Probe,
		update:       options.Update,
		httpClient:   options.OAuthHTTPClient,
		oauthBaseURL: strings.TrimRight(strings.TrimSpace(options.OAuthBaseURL), "/"),
		appID:        strings.TrimSpace(options.AppID),
		qrMaxAge:     options.QRMaxAge,
		pollInterval: options.PollInterval,
		now:          options.Now,
		autoPoll:     options.AutoPoll,
	}
	if manager.probe == nil {
		manager.probe = probeOneOneFiveAList
	}
	if manager.update == nil {
		manager.update = updateOneOneFiveAListCredentials
	}
	if manager.httpClient == nil {
		manager.httpClient = &http.Client{Timeout: 20 * time.Second}
	}
	if manager.oauthBaseURL == "" {
		manager.oauthBaseURL = defaultOneOneFiveOAuthBaseURL
	}
	if manager.appID == "" {
		manager.appID = defaultOneOneFiveAppID
	}
	if manager.qrMaxAge <= 0 {
		manager.qrMaxAge = defaultOneOneFiveQRMaxAge
	}
	if manager.pollInterval <= 0 {
		manager.pollInterval = defaultOneOneFivePollInterval
	}
	if manager.now == nil {
		manager.now = time.Now
	}
	manager.createDeviceCode = manager.fetchDeviceCode
	return manager
}

func defaultOneOneFiveAuthManager() *oneOneFiveAuthManager {
	return newOneOneFiveAuthManager(oneOneFiveAuthOptions{
		OAuthBaseURL: firstNonBlank(strings.TrimSpace(os.Getenv("VIDEOHUB_115_OAUTH_BASE_URL")), defaultOneOneFiveOAuthBaseURL),
		AppID:        firstNonBlank(strings.TrimSpace(os.Getenv("VIDEOHUB_115_APP_ID")), defaultOneOneFiveAppID),
		AutoPoll:     true,
	})
}

var activeOneOneFiveAuthManager = defaultOneOneFiveAuthManager()

func (manager *oneOneFiveAuthManager) Start(ctx context.Context) (oneOneFiveAuthPublicStatus, error) {
	healthy, err := manager.probe(ctx)
	if err != nil {
		return oneOneFiveAuthPublicStatus{}, fmt.Errorf("check AList 115 storage: %w", err)
	}
	if healthy {
		return oneOneFiveAuthPublicStatus{
			Status:  oneOneFiveAuthHealthy,
			Message: "115 存储连接正常，无需重新授权",
		}, nil
	}

	manager.mu.Lock()
	defer manager.mu.Unlock()
	if manager.session != nil && isOneOneFiveAuthActive(manager.session.Status) {
		return manager.publicStatusLocked(manager.session), nil
	}
	deviceCode, qrBytes, err := manager.createDeviceCode(ctx)
	if err != nil {
		return oneOneFiveAuthPublicStatus{}, err
	}
	manager.session = &oneOneFiveAuthSession{
		ID:          genID(),
		Status:      oneOneFiveAuthWaiting,
		Message:     "请使用 115 App 扫描二维码并在手机上确认",
		DeviceCode:  deviceCode,
		QRBytes:     append([]byte(nil), qrBytes...),
		ContentType: "image/png",
	}
	status := manager.publicStatusLocked(manager.session)
	if manager.autoPoll {
		go manager.runSession(manager.session.ID)
	}
	return status, nil
}

func (manager *oneOneFiveAuthManager) Status(sessionID string) (oneOneFiveAuthPublicStatus, error) {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	if manager.session == nil || manager.session.ID != strings.TrimSpace(sessionID) {
		return oneOneFiveAuthPublicStatus{}, errOneOneFiveAuthSessionNotFound
	}
	return manager.publicStatusLocked(manager.session), nil
}

func (manager *oneOneFiveAuthManager) QRCode(sessionID string) (string, []byte, error) {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	if manager.session == nil || manager.session.ID != strings.TrimSpace(sessionID) {
		return "", nil, errOneOneFiveAuthSessionNotFound
	}
	return manager.session.ContentType, append([]byte(nil), manager.session.QRBytes...), nil
}

func (manager *oneOneFiveAuthManager) publicStatusLocked(session *oneOneFiveAuthSession) oneOneFiveAuthPublicStatus {
	status := oneOneFiveAuthPublicStatus{
		Status:    session.Status,
		SessionID: session.ID,
		Message:   session.Message,
		QRVersion: session.DeviceCode.Version,
	}
	if isOneOneFiveAuthActive(session.Status) {
		status.QRURL = "/api/alist/115/auth/qr?sessionId=" + url.QueryEscape(session.ID) + "&version=" + fmt.Sprint(session.DeviceCode.Version)
	}
	return status
}

func isOneOneFiveAuthActive(status string) bool {
	return status == oneOneFiveAuthWaiting || status == oneOneFiveAuthScanned || status == oneOneFiveAuthUpdating
}

func (manager *oneOneFiveAuthManager) fetchDeviceCode(ctx context.Context) (oneOneFiveDeviceCode, []byte, error) {
	endpoint := manager.oauthBaseURL + "/alist/115/auth_device_code?app_id=" + url.QueryEscape(manager.appID)
	var response struct {
		Error        any    `json:"error"`
		CodeVerifier string `json:"code_verifier"`
		Resp         struct {
			UID    string `json:"uid"`
			Time   int64  `json:"time"`
			Sign   string `json:"sign"`
			QRCode string `json:"qrcode"`
		} `json:"resp"`
	}
	if err := manager.requestJSON(ctx, http.MethodGet, endpoint, nil, &response); err != nil {
		return oneOneFiveDeviceCode{}, nil, fmt.Errorf("create 115 device code: %w", err)
	}
	if strings.TrimSpace(response.CodeVerifier) == "" || strings.TrimSpace(response.Resp.UID) == "" || strings.TrimSpace(response.Resp.QRCode) == "" {
		return oneOneFiveDeviceCode{}, nil, fmt.Errorf("create 115 device code returned incomplete response")
	}
	qrEndpoint := manager.oauthBaseURL + "/qr?text=" + url.QueryEscape(response.Resp.QRCode)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, qrEndpoint, nil)
	if err != nil {
		return oneOneFiveDeviceCode{}, nil, err
	}
	resp, err := manager.httpClient.Do(req)
	if err != nil {
		return oneOneFiveDeviceCode{}, nil, fmt.Errorf("download 115 QR code: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return oneOneFiveDeviceCode{}, nil, fmt.Errorf("download 115 QR code http status=%d", resp.StatusCode)
	}
	qrBytes, err := io.ReadAll(io.LimitReader(resp.Body, maxOneOneFiveQRCodeBytes+1))
	if err != nil {
		return oneOneFiveDeviceCode{}, nil, err
	}
	if len(qrBytes) == 0 || len(qrBytes) > maxOneOneFiveQRCodeBytes {
		return oneOneFiveDeviceCode{}, nil, fmt.Errorf("invalid 115 QR image size=%d", len(qrBytes))
	}
	version := response.Resp.Time
	if version <= 0 {
		version = manager.now().UnixMilli()
	}
	return oneOneFiveDeviceCode{
		UID:          response.Resp.UID,
		CodeVerifier: response.CodeVerifier,
		QRCode:       response.Resp.QRCode,
		Sign:         response.Resp.Sign,
		Version:      version,
		CreatedAt:    manager.now(),
	}, qrBytes, nil
}

func (manager *oneOneFiveAuthManager) pollOnce(ctx context.Context, sessionID string) error {
	manager.mu.Lock()
	if manager.session == nil || manager.session.ID != sessionID {
		manager.mu.Unlock()
		return errOneOneFiveAuthSessionNotFound
	}
	if !isOneOneFiveAuthActive(manager.session.Status) {
		manager.mu.Unlock()
		return nil
	}
	deviceCode := manager.session.DeviceCode
	expired := manager.now().Sub(deviceCode.CreatedAt) >= manager.qrMaxAge
	manager.mu.Unlock()
	if expired {
		renewed, qrBytes, err := manager.createDeviceCode(ctx)
		if err != nil {
			return fmt.Errorf("renew 115 QR code: %w", err)
		}
		manager.mu.Lock()
		if manager.session != nil && manager.session.ID == sessionID && isOneOneFiveAuthActive(manager.session.Status) {
			manager.session.DeviceCode = renewed
			manager.session.QRBytes = append([]byte(nil), qrBytes...)
			manager.session.ContentType = "image/png"
			manager.session.Status = oneOneFiveAuthWaiting
			manager.session.Message = "二维码已自动更新，请使用 115 App 扫码确认"
		}
		manager.mu.Unlock()
		return nil
	}

	var response struct {
		Error any `json:"error"`
		Resp  struct {
			RefreshToken string `json:"refresh_token"`
			AccessToken  string `json:"access_token"`
		} `json:"resp"`
	}
	payload := map[string]string{
		"uid":           deviceCode.UID,
		"code_verifier": deviceCode.CodeVerifier,
	}
	endpoint := manager.oauthBaseURL + "/alist/115/get_token"
	if err := manager.requestJSON(ctx, http.MethodPost, endpoint, payload, &response); err != nil {
		return nil
	}
	if strings.TrimSpace(response.Resp.RefreshToken) == "" {
		return nil
	}

	manager.setSessionState(sessionID, oneOneFiveAuthUpdating, "扫码确认成功，正在更新 AList 的 115 存储")
	if err := manager.update(ctx, response.Resp.RefreshToken, response.Resp.AccessToken); err != nil {
		manager.setSessionState(sessionID, oneOneFiveAuthFailed, "授权已确认，但更新 AList 失败，请重试")
		return fmt.Errorf("update AList 115 credentials: %w", err)
	}
	manager.setSessionState(sessionID, oneOneFiveAuthSuccess, "115 授权已更新，视频访问已恢复")
	return nil
}

func (manager *oneOneFiveAuthManager) setSessionState(sessionID string, status string, message string) {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	if manager.session == nil || manager.session.ID != sessionID {
		return
	}
	manager.session.Status = status
	manager.session.Message = message
}

func (manager *oneOneFiveAuthManager) runSession(sessionID string) {
	ticker := time.NewTicker(manager.pollInterval)
	defer ticker.Stop()
	for range ticker.C {
		status, err := manager.Status(sessionID)
		if err != nil || !isOneOneFiveAuthActive(status.Status) {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		err = manager.pollOnce(ctx, sessionID)
		cancel()
		if err != nil {
			log.Printf("[ALIST][115_AUTH] poll failed session=%s err=%v", sessionID, err)
		}
	}
}

func (manager *oneOneFiveAuthManager) requestJSON(ctx context.Context, method string, endpoint string, payload any, out any) error {
	var body io.Reader
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		body = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return err
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := manager.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("http status=%d", resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(out)
}

func handleOneOneFiveAuthStart(w http.ResponseWriter, r *http.Request) {
	status, err := activeOneOneFiveAuthManager.Start(r.Context())
	if err != nil {
		sendJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "error", "message": err.Error()})
		return
	}
	sendJSON(w, http.StatusOK, status)
}

func handleOneOneFiveAuthStatus(w http.ResponseWriter, r *http.Request) {
	status, err := activeOneOneFiveAuthManager.Status(r.URL.Query().Get("sessionId"))
	if err != nil {
		sendJSON(w, http.StatusNotFound, map[string]string{"status": "error", "message": "扫码会话不存在或已失效"})
		return
	}
	sendJSON(w, http.StatusOK, status)
}

func handleOneOneFiveAuthQRCode(w http.ResponseWriter, r *http.Request) {
	contentType, data, err := activeOneOneFiveAuthManager.QRCode(r.URL.Query().Get("sessionId"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}
