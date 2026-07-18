package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestOneOneFiveAuthStartSkipsQRCodeWhenStorageIsHealthy(t *testing.T) {
	oauthCalls := 0
	manager := newOneOneFiveAuthManager(oneOneFiveAuthOptions{
		Probe:           func(context.Context) (bool, error) { return true, nil },
		OAuthHTTPClient: http.DefaultClient,
		OAuthBaseURL:    "http://unused.invalid",
		AutoPoll:        false,
	})
	manager.createDeviceCode = func(context.Context) (oneOneFiveDeviceCode, []byte, error) {
		oauthCalls++
		return oneOneFiveDeviceCode{}, nil, nil
	}

	status, err := manager.Start(context.Background())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if status.Status != oneOneFiveAuthHealthy {
		t.Fatalf("status=%q want %q", status.Status, oneOneFiveAuthHealthy)
	}
	if status.SessionID != "" || status.QRURL != "" {
		t.Fatalf("healthy response leaked session data: %+v", status)
	}
	if oauthCalls != 0 {
		t.Fatalf("oauthCalls=%d want 0", oauthCalls)
	}
}

func TestOneOneFiveAuthReusesSessionAndCompletesCredentialUpdate(t *testing.T) {
	var mu sync.Mutex
	deviceCodeCalls := 0
	tokenCalls := 0
	oauth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/alist/115/auth_device_code":
			deviceCodeCalls++
			if got := r.URL.Query().Get("app_id"); got != defaultOneOneFiveAppID {
				t.Fatalf("app_id=%q want %q", got, defaultOneOneFiveAppID)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code_verifier": "secret-verifier",
				"resp": map[string]any{
					"uid":    "device-uid",
					"time":   12345,
					"sign":   "device-sign",
					"qrcode": "https://115.com/scan/dg-test",
				},
			})
		case "/qr":
			if got := r.URL.Query().Get("text"); got != "https://115.com/scan/dg-test" {
				t.Fatalf("qr text=%q", got)
			}
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write([]byte("png-image"))
		case "/alist/115/get_token":
			tokenCalls++
			var payload map[string]string
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Fatalf("decode token payload: %v", err)
			}
			if payload["uid"] != "device-uid" || payload["code_verifier"] != "secret-verifier" {
				t.Fatalf("token payload=%v", payload)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"resp": map[string]any{
					"refresh_token": "new-refresh-token",
					"access_token":  "new-access-token",
				},
			})
		default:
			t.Fatalf("unexpected OAuth request %s %s", r.Method, r.URL.String())
		}
	}))
	defer oauth.Close()

	updatedRefresh := ""
	updatedAccess := ""
	manager := newOneOneFiveAuthManager(oneOneFiveAuthOptions{
		Probe: func(context.Context) (bool, error) { return false, nil },
		Update: func(_ context.Context, refreshToken string, accessToken string) error {
			mu.Lock()
			defer mu.Unlock()
			updatedRefresh = refreshToken
			updatedAccess = accessToken
			return nil
		},
		OAuthHTTPClient: oauth.Client(),
		OAuthBaseURL:    oauth.URL,
		AutoPoll:        false,
	})

	first, err := manager.Start(context.Background())
	if err != nil {
		t.Fatalf("first Start: %v", err)
	}
	second, err := manager.Start(context.Background())
	if err != nil {
		t.Fatalf("second Start: %v", err)
	}
	if first.Status != oneOneFiveAuthWaiting || first.SessionID == "" || first.QRURL == "" {
		t.Fatalf("first status=%+v", first)
	}
	if second.SessionID != first.SessionID {
		t.Fatalf("session was not reused: first=%q second=%q", first.SessionID, second.SessionID)
	}
	if deviceCodeCalls != 1 {
		t.Fatalf("deviceCodeCalls=%d want 1", deviceCodeCalls)
	}

	contentType, qr, err := manager.QRCode(first.SessionID)
	if err != nil {
		t.Fatalf("QRCode: %v", err)
	}
	if contentType != "image/png" || string(qr) != "png-image" {
		t.Fatalf("QR contentType=%q body=%q", contentType, string(qr))
	}
	if err := manager.pollOnce(context.Background(), first.SessionID); err != nil {
		t.Fatalf("pollOnce: %v", err)
	}
	completed, err := manager.Status(first.SessionID)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if completed.Status != oneOneFiveAuthSuccess {
		t.Fatalf("completed=%+v", completed)
	}
	if completed.CodeVerifier != "" || completed.RefreshToken != "" || completed.AccessToken != "" {
		t.Fatalf("public status leaked secrets: %+v", completed)
	}
	mu.Lock()
	defer mu.Unlock()
	if updatedRefresh != "new-refresh-token" || updatedAccess != "new-access-token" {
		t.Fatalf("updated refresh=%q access=%q", updatedRefresh, updatedAccess)
	}
	if tokenCalls != 1 {
		t.Fatalf("tokenCalls=%d want 1", tokenCalls)
	}
}

func TestOneOneFiveAuthRouterReturnsSecretFreeStatusAndQRCode(t *testing.T) {
	manager := newOneOneFiveAuthManager(oneOneFiveAuthOptions{
		Probe:    func(context.Context) (bool, error) { return false, nil },
		AutoPoll: false,
	})
	manager.createDeviceCode = func(context.Context) (oneOneFiveDeviceCode, []byte, error) {
		return oneOneFiveDeviceCode{
			UID:          "uid",
			CodeVerifier: "must-not-leak",
			QRCode:       "https://115.com/scan/dg-router",
			Version:      88,
			CreatedAt:    time.Now(),
		}, []byte("router-png"), nil
	}
	original := activeOneOneFiveAuthManager
	activeOneOneFiveAuthManager = manager
	t.Cleanup(func() { activeOneOneFiveAuthManager = original })

	start := httptest.NewRecorder()
	router(start, httptest.NewRequest(http.MethodPost, "/api/alist/115/auth/start", nil))
	if start.Code != http.StatusOK {
		t.Fatalf("start status=%d body=%s", start.Code, start.Body.String())
	}
	var status oneOneFiveAuthPublicStatus
	if err := json.Unmarshal(start.Body.Bytes(), &status); err != nil {
		t.Fatalf("decode start: %v", err)
	}
	if status.SessionID == "" || strings.Contains(start.Body.String(), "must-not-leak") {
		t.Fatalf("invalid start response: %s", start.Body.String())
	}

	getStatus := httptest.NewRecorder()
	router(getStatus, httptest.NewRequest(http.MethodGet, "/api/alist/115/auth/status?sessionId="+status.SessionID, nil))
	if getStatus.Code != http.StatusOK || strings.Contains(getStatus.Body.String(), "must-not-leak") {
		t.Fatalf("status code=%d body=%s", getStatus.Code, getStatus.Body.String())
	}

	qr := httptest.NewRecorder()
	router(qr, httptest.NewRequest(http.MethodGet, "/api/alist/115/auth/qr?sessionId="+status.SessionID, nil))
	if qr.Code != http.StatusOK || qr.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("qr code=%d contentType=%q body=%s", qr.Code, qr.Header().Get("Content-Type"), qr.Body.String())
	}
	body, _ := io.ReadAll(qr.Body)
	if string(body) != "router-png" {
		t.Fatalf("qr body=%q", string(body))
	}
}

func TestOneOneFiveAuthRenewsExpiredQRCodeInsideSameSession(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	manager := newOneOneFiveAuthManager(oneOneFiveAuthOptions{
		Probe:    func(context.Context) (bool, error) { return false, nil },
		Now:      func() time.Time { return now },
		QRMaxAge: 4 * time.Minute,
		AutoPoll: false,
	})
	created := 0
	manager.createDeviceCode = func(context.Context) (oneOneFiveDeviceCode, []byte, error) {
		created++
		return oneOneFiveDeviceCode{
			UID:          "uid-" + fmt.Sprint(created),
			CodeVerifier: "verifier-" + fmt.Sprint(created),
			QRCode:       "https://115.com/scan/dg-" + fmt.Sprint(created),
			Version:      int64(created),
			CreatedAt:    now,
		}, []byte("png-" + fmt.Sprint(created)), nil
	}

	first, err := manager.Start(context.Background())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	now = now.Add(4*time.Minute + time.Second)
	if err := manager.pollOnce(context.Background(), first.SessionID); err != nil {
		t.Fatalf("pollOnce: %v", err)
	}
	renewed, err := manager.Status(first.SessionID)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if renewed.SessionID != first.SessionID || renewed.QRVersion == first.QRVersion || renewed.Status != oneOneFiveAuthWaiting {
		t.Fatalf("renewed=%+v first=%+v", renewed, first)
	}
	_, qr, err := manager.QRCode(first.SessionID)
	if err != nil || string(qr) != "png-2" {
		t.Fatalf("renewed QR body=%q err=%v", string(qr), err)
	}
	if created != 2 {
		t.Fatalf("created=%d want 2", created)
	}
}

func TestProbeOneOneFiveAListTreatsDriverFailureAsAuthorizationRequired(t *testing.T) {
	fsCode := 500
	fsMessage := "failed to refresh 115 token"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/auth/login":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 200,
				"data": map[string]string{"token": "admin-token"},
			})
		case "/api/fs/list":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code":    fsCode,
				"message": map[bool]string{true: "success", false: fsMessage}[fsCode == 200],
				"data":    map[string]any{"content": []any{}, "total": 0},
			})
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()
	configureAListAuthTest(t, server.URL)

	healthy, err := probeOneOneFiveAList(context.Background())
	if err != nil {
		t.Fatalf("probe driver failure: %v", err)
	}
	if healthy {
		t.Fatal("driver failure reported healthy")
	}

	fsMessage = "object not found"
	healthy, err = probeOneOneFiveAList(context.Background())
	if err == nil || healthy {
		t.Fatalf("non-auth AList failure healthy=%v err=%v", healthy, err)
	}

	fsCode = 200
	healthy, err = probeOneOneFiveAList(context.Background())
	if err != nil {
		t.Fatalf("probe healthy: %v", err)
	}
	if !healthy {
		t.Fatal("healthy 115 directory reported unavailable")
	}
}

func TestUpdateOneOneFiveAListCredentialsPreservesStorageAndVerifiesDirectory(t *testing.T) {
	updated := map[string]any{}
	loadAllCalls := 0
	verifyCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/auth/login":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 200,
				"data": map[string]string{"token": "admin-token"},
			})
		case "/api/admin/storage/list":
			if r.Method != http.MethodGet {
				t.Fatalf("storage list method=%s", r.Method)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 200,
				"data": map[string]any{
					"content": []map[string]any{
						{
							"id":         7,
							"mount_path": "/other",
							"driver":     "Local",
							"addition":   "{}",
						},
						{
							"id":               9,
							"mount_path":       "/115",
							"order":            3,
							"driver":           "115 Open",
							"cache_expiration": 45,
							"remark":           "keep-me",
							"disabled":         false,
							"disable_index":    true,
							"enable_sign":      true,
							"order_by":         "size",
							"order_direction":  "desc",
							"extract_folder":   "backend",
							"web_proxy":        true,
							"webdav_policy":    "302_redirect",
							"proxy_range":      true,
							"down_proxy_url":   "http://proxy.invalid",
							"down_proxy_sign":  false,
							"addition":         `{"root_folder_id":"0","refresh_token":"old-refresh","AccessToken":"old-access","limit_rate":1}`,
						},
					},
					"total": 2,
				},
			})
		case "/api/admin/storage/update":
			if err := json.NewDecoder(r.Body).Decode(&updated); err != nil {
				t.Fatalf("decode update: %v", err)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 200, "message": "success"})
		case "/api/admin/storage/load_all":
			loadAllCalls++
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 200, "message": "success"})
		case "/api/fs/list":
			verifyCalls++
			var payload map[string]any
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Fatalf("decode verify: %v", err)
			}
			if payload["path"] != "/115/FocusLock" || payload["refresh"] != true {
				t.Fatalf("verify payload=%v", payload)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 200,
				"data": map[string]any{"content": []any{}, "total": 0},
			})
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()
	configureAListAuthTest(t, server.URL)

	if err := updateOneOneFiveAListCredentials(context.Background(), "new-refresh", "new-access"); err != nil {
		t.Fatalf("update credentials: %v", err)
	}
	if updated["id"] != float64(9) || updated["mount_path"] != "/115" || updated["driver"] != "115 Open" {
		t.Fatalf("wrong storage selected: %v", updated)
	}
	if updated["remark"] != "keep-me" || updated["cache_expiration"] != float64(45) || updated["disable_index"] != true || updated["down_proxy_sign"] != false {
		t.Fatalf("storage fields not preserved: %v", updated)
	}
	var addition map[string]any
	if err := json.Unmarshal([]byte(updated["addition"].(string)), &addition); err != nil {
		t.Fatalf("decode addition: %v", err)
	}
	if addition["refresh_token"] != "new-refresh" || addition["AccessToken"] != "new-access" || addition["root_folder_id"] != "0" || addition["limit_rate"] != float64(1) {
		t.Fatalf("addition=%v", addition)
	}
	if loadAllCalls != 1 || verifyCalls != 1 {
		t.Fatalf("loadAllCalls=%d verifyCalls=%d", loadAllCalls, verifyCalls)
	}
}

func configureAListAuthTest(t *testing.T, baseURL string) {
	t.Helper()
	t.Setenv("FOCUSLOCK_ALIST_BASE_URL", baseURL)
	t.Setenv("FOCUSLOCK_ALIST_ROOT", "/115/FocusLock")
	t.Setenv("FOCUSLOCK_ALIST_USERNAME", "admin")
	t.Setenv("FOCUSLOCK_ALIST_PASSWORD", "secret")
	alistAuth.Lock()
	alistAuth.token = ""
	alistAuth.Unlock()
	t.Cleanup(func() {
		alistAuth.Lock()
		alistAuth.token = ""
		alistAuth.Unlock()
	})
}
