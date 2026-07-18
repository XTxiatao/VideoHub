package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAListWebDAVWritesUseOverwriteHeader(t *testing.T) {
	var moveOverwrite string
	var uploadOverwrite string
	refreshPaths := []string{}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/auth/login":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 200,
				"data": map[string]any{"token": "test-token"},
			})
		case "/api/fs/mkdir":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 200})
		case "/api/fs/list":
			var payload struct {
				Path    string `json:"path"`
				Refresh bool   `json:"refresh"`
			}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Fatalf("decode list payload: %v", err)
			}
			if !payload.Refresh {
				t.Fatalf("refresh=%v want true", payload.Refresh)
			}
			refreshPaths = append(refreshPaths, payload.Path)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 200,
				"data": map[string]any{
					"content": []map[string]any{},
					"total":   0,
				},
			})
		case "/api/fs/get":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 200,
				"data": map[string]any{
					"name":    filepath.Base(r.URL.Path),
					"size":    1,
					"raw_url": "http://example.invalid/file",
				},
			})
		case "/dav/115/FocusLock/source.txt":
			if r.Method != "MOVE" {
				t.Fatalf("method=%s want MOVE", r.Method)
			}
			moveOverwrite = r.Header.Get("Overwrite")
			w.WriteHeader(http.StatusCreated)
		case "/dav/115/FocusLock/target/upload.txt":
			if r.Method != http.MethodPut {
				t.Fatalf("method=%s want PUT", r.Method)
			}
			uploadOverwrite = r.Header.Get("Overwrite")
			w.WriteHeader(http.StatusCreated)
		default:
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()

	t.Setenv("FOCUSLOCK_ALIST_BASE_URL", server.URL)
	t.Setenv("FOCUSLOCK_ALIST_ROOT", "/115/FocusLock")
	t.Setenv("FOCUSLOCK_ALIST_USERNAME", "tester")
	t.Setenv("FOCUSLOCK_ALIST_PASSWORD", "secret")
	alistAuth.Lock()
	alistAuth.token = ""
	alistAuth.Unlock()
	uncacheAListRawURL("/115/FocusLock/source.txt", "/115/FocusLock/target/upload.txt")

	ctx := context.Background()
	if err := alistMoveRelative(ctx, "source.txt", "target/moved.txt"); err != nil {
		t.Fatalf("alistMoveRelative: %v", err)
	}

	localPath := filepath.Join(t.TempDir(), "upload.txt")
	if err := os.WriteFile(localPath, []byte("x"), 0o644); err != nil {
		t.Fatalf("write upload fixture: %v", err)
	}
	if err := alistUploadFile(ctx, localPath, "target/upload.txt"); err != nil {
		t.Fatalf("alistUploadFile: %v", err)
	}

	if moveOverwrite != "T" {
		t.Fatalf("MOVE Overwrite=%q want T", moveOverwrite)
	}
	if uploadOverwrite != "T" {
		t.Fatalf("PUT Overwrite=%q want T", uploadOverwrite)
	}
	if len(refreshPaths) != 3 {
		t.Fatalf("refreshPaths=%v want 3 parent refreshes", refreshPaths)
	}
	if refreshPaths[0] != "/115/FocusLock" || refreshPaths[1] != "/115/FocusLock/target" || refreshPaths[2] != "/115/FocusLock/target" {
		t.Fatalf("refreshPaths=%v", refreshPaths)
	}
}

func TestAListUploadReplacingSameNamePurgesDuplicatesAndVerifiesUniqueSize(t *testing.T) {
	entries := []alistListEntry{
		{Name: "app-debug.apk", Size: 10},
		{Name: "app-debug.apk", Size: 20},
		{Name: "readme.txt", Size: 1},
	}
	removeCount := 0
	putCount := 0

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/auth/login":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 200,
				"data": map[string]any{"token": "test-token"},
			})
		case "/api/fs/mkdir":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 200})
		case "/api/fs/list":
			var payload struct {
				Path    string `json:"path"`
				Refresh bool   `json:"refresh"`
			}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Fatalf("decode list payload: %v", err)
			}
			if payload.Path != "/115/FocusLock" || !payload.Refresh {
				t.Fatalf("list payload=%+v", payload)
			}
			content := make([]map[string]any, 0, len(entries))
			for _, entry := range entries {
				content = append(content, map[string]any{
					"name":   entry.Name,
					"size":   entry.Size,
					"is_dir": entry.IsDir,
				})
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 200,
				"data": map[string]any{
					"content": content,
					"total":   len(content),
				},
			})
		case "/api/fs/remove":
			var payload struct {
				Dir   string   `json:"dir"`
				Names []string `json:"names"`
			}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Fatalf("decode remove payload: %v", err)
			}
			if payload.Dir != "/115/FocusLock" || len(payload.Names) != 1 || payload.Names[0] != "app-debug.apk" {
				t.Fatalf("remove payload=%+v", payload)
			}
			removeCount++
			entries = []alistListEntry{{Name: "readme.txt", Size: 1}}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 200})
		case "/api/fs/get":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 200,
				"data": map[string]any{
					"name":    "app-debug.apk",
					"size":    len("new apk"),
					"raw_url": "http://example.invalid/app-debug.apk",
				},
			})
		case "/dav/115/FocusLock/app-debug.apk":
			if r.Method != http.MethodPut {
				t.Fatalf("method=%s want PUT", r.Method)
			}
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Fatalf("read upload body: %v", err)
			}
			if string(body) != "new apk" {
				t.Fatalf("upload body=%q", string(body))
			}
			putCount++
			entries = []alistListEntry{
				{Name: "readme.txt", Size: 1},
				{Name: "app-debug.apk", Size: int64(len(body))},
			}
			w.WriteHeader(http.StatusCreated)
		default:
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()

	t.Setenv("FOCUSLOCK_ALIST_BASE_URL", server.URL)
	t.Setenv("FOCUSLOCK_ALIST_ROOT", "/115/FocusLock")
	t.Setenv("FOCUSLOCK_ALIST_USERNAME", "tester")
	t.Setenv("FOCUSLOCK_ALIST_PASSWORD", "secret")
	alistAuth.Lock()
	alistAuth.token = ""
	alistAuth.Unlock()
	uncacheAListRawURL("/115/FocusLock/app-debug.apk")

	localPath := filepath.Join(t.TempDir(), "app-debug.apk")
	if err := os.WriteFile(localPath, []byte("new apk"), 0o644); err != nil {
		t.Fatalf("write apk fixture: %v", err)
	}

	if err := alistUploadFileReplacingSameName(context.Background(), localPath, "app-debug.apk"); err != nil {
		t.Fatalf("alistUploadFileReplacingSameName: %v", err)
	}
	if removeCount != 1 {
		t.Fatalf("removeCount=%d want 1", removeCount)
	}
	if putCount != 1 {
		t.Fatalf("putCount=%d want 1", putCount)
	}
}

func TestAListUploadRefreshesParentAndRetriesDirectURL(t *testing.T) {
	originalDelays := alistPostWriteVerifyRetryDelays
	alistPostWriteVerifyRetryDelays = []time.Duration{0, 0}
	t.Cleanup(func() {
		alistPostWriteVerifyRetryDelays = originalDelays
	})

	listRefreshCount := 0
	getCount := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/auth/login":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 200,
				"data": map[string]any{"token": "test-token"},
			})
		case "/api/fs/mkdir":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 200})
		case "/api/fs/list":
			var payload struct {
				Path    string `json:"path"`
				Refresh bool   `json:"refresh"`
			}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Fatalf("decode list payload: %v", err)
			}
			if payload.Path != "/115/FocusLock/target" || !payload.Refresh {
				t.Fatalf("list payload=%+v", payload)
			}
			listRefreshCount++
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 200,
				"data": map[string]any{
					"content": []map[string]any{},
					"total":   0,
				},
			})
		case "/api/fs/get":
			getCount++
			w.Header().Set("Content-Type", "application/json")
			if getCount == 1 {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"code":    500,
					"message": "not ready",
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 200,
				"data": map[string]any{
					"name":    "upload.txt",
					"size":    3,
					"raw_url": "http://example.invalid/upload.txt",
				},
			})
		case "/dav/115/FocusLock/target/upload.txt":
			if r.Method != http.MethodPut {
				t.Fatalf("method=%s want PUT", r.Method)
			}
			w.WriteHeader(http.StatusCreated)
		default:
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()

	t.Setenv("FOCUSLOCK_ALIST_BASE_URL", server.URL)
	t.Setenv("FOCUSLOCK_ALIST_ROOT", "/115/FocusLock")
	t.Setenv("FOCUSLOCK_ALIST_USERNAME", "tester")
	t.Setenv("FOCUSLOCK_ALIST_PASSWORD", "secret")
	alistAuth.Lock()
	alistAuth.token = ""
	alistAuth.Unlock()
	uncacheAListRawURL("/115/FocusLock/target/upload.txt")

	localPath := filepath.Join(t.TempDir(), "upload.txt")
	if err := os.WriteFile(localPath, []byte("new"), 0o644); err != nil {
		t.Fatalf("write upload fixture: %v", err)
	}
	if err := alistUploadFile(context.Background(), localPath, "target/upload.txt"); err != nil {
		t.Fatalf("alistUploadFile: %v", err)
	}
	if listRefreshCount != 2 {
		t.Fatalf("listRefreshCount=%d want 2", listRefreshCount)
	}
	if getCount != 2 {
		t.Fatalf("getCount=%d want 2", getCount)
	}
	if rawURL, fileInfo, ok := cachedAListRawURL("/115/FocusLock/target/upload.txt"); !ok || rawURL == "" || fileInfo.Size != 3 {
		t.Fatalf("cached raw url ok=%v rawURL=%q fileInfo=%+v", ok, rawURL, fileInfo)
	}
}

func TestAListDeleteFallsBackToFsRemoveOnMethodNotAllowed(t *testing.T) {
	removeCalled := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/auth/login":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 200,
				"data": map[string]any{"token": "test-token"},
			})
		case "/dav/115/FocusLock/legacy":
			if r.Method != http.MethodDelete {
				t.Fatalf("method=%s want DELETE", r.Method)
			}
			w.WriteHeader(http.StatusMethodNotAllowed)
		case "/api/fs/remove":
			var payload struct {
				Dir   string   `json:"dir"`
				Names []string `json:"names"`
			}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Fatalf("decode remove payload: %v", err)
			}
			if payload.Dir != "/115/FocusLock" || len(payload.Names) != 1 || payload.Names[0] != "legacy" {
				t.Fatalf("payload=%+v", payload)
			}
			removeCalled = true
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 200})
		default:
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()

	t.Setenv("FOCUSLOCK_ALIST_BASE_URL", server.URL)
	t.Setenv("FOCUSLOCK_ALIST_ROOT", "/115/FocusLock")
	t.Setenv("FOCUSLOCK_ALIST_USERNAME", "tester")
	t.Setenv("FOCUSLOCK_ALIST_PASSWORD", "secret")
	alistAuth.Lock()
	alistAuth.token = ""
	alistAuth.Unlock()

	if err := alistDeleteRelative(context.Background(), "legacy"); err != nil {
		t.Fatalf("alistDeleteRelative: %v", err)
	}
	if !removeCalled {
		t.Fatal("fs/remove fallback was not called")
	}
}

func TestAListRawURLCacheUsesFifteenMinuteTTLAndForceRefresh(t *testing.T) {
	if alistRawURLCacheTTL != 15*time.Minute {
		t.Fatalf("alistRawURLCacheTTL=%s want 15m", alistRawURLCacheTTL)
	}

	getCount := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/auth/login":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 200,
				"data": map[string]any{"token": "test-token"},
			})
		case "/api/fs/get":
			getCount++
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 200,
				"data": map[string]any{
					"name":    "video.mp4",
					"size":    123,
					"raw_url": "http://example.invalid/video-" + string(rune('0'+getCount)) + ".mp4",
				},
			})
		default:
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()

	t.Setenv("FOCUSLOCK_ALIST_BASE_URL", server.URL)
	t.Setenv("FOCUSLOCK_ALIST_ROOT", "/115/FocusLock")
	t.Setenv("FOCUSLOCK_ALIST_USERNAME", "tester")
	t.Setenv("FOCUSLOCK_ALIST_PASSWORD", "secret")
	alistAuth.Lock()
	alistAuth.token = ""
	alistAuth.Unlock()
	uncacheAListRawURL("/115/FocusLock/videos/video.mp4")

	ctx := context.Background()
	first, _, err := alistRawURLForRelative(ctx, "videos/video.mp4")
	if err != nil {
		t.Fatalf("first raw url: %v", err)
	}
	second, _, err := alistRawURLForRelative(ctx, "videos/video.mp4")
	if err != nil {
		t.Fatalf("second raw url: %v", err)
	}
	if first != second {
		t.Fatalf("cached raw url changed first=%s second=%s", first, second)
	}
	if getCount != 1 {
		t.Fatalf("getCount=%d want 1 after cache hit", getCount)
	}

	fresh, _, err := alistRawURLForRelativeFresh(ctx, "videos/video.mp4")
	if err != nil {
		t.Fatalf("fresh raw url: %v", err)
	}
	if fresh == first {
		t.Fatalf("fresh raw url=%s want different from cached %s", fresh, first)
	}
	if getCount != 2 {
		t.Fatalf("getCount=%d want 2 after force refresh", getCount)
	}
}

func TestAListPostJSONRelogsInAfterBusinessUnauthorizedResponse(t *testing.T) {
	loginCount := 0
	getCount := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/auth/login":
			loginCount++
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 200,
				"data": map[string]any{"token": "fresh-token"},
			})
		case "/api/fs/get":
			getCount++
			if r.Header.Get("Authorization") == "expired-token" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"code":    401,
					"message": "token is expired",
				})
				return
			}
			if r.Header.Get("Authorization") != "fresh-token" {
				t.Fatalf("Authorization=%q want fresh-token", r.Header.Get("Authorization"))
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 200,
				"data": map[string]any{
					"name":    "video.mp4",
					"size":    123,
					"raw_url": "https://cdn.example.invalid/video.mp4",
				},
			})
		default:
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()

	t.Setenv("FOCUSLOCK_ALIST_BASE_URL", server.URL)
	t.Setenv("FOCUSLOCK_ALIST_ROOT", "/115/FocusLock")
	t.Setenv("FOCUSLOCK_ALIST_USERNAME", "tester")
	t.Setenv("FOCUSLOCK_ALIST_PASSWORD", "secret")
	alistAuth.Lock()
	alistAuth.token = "expired-token"
	alistAuth.Unlock()
	uncacheAListRawURL("/115/FocusLock/videos/video.mp4")

	rawURL, _, err := alistRawURLForRelativeFresh(context.Background(), "videos/video.mp4")
	if err != nil {
		t.Fatalf("alistRawURLForRelativeFresh: %v", err)
	}
	if rawURL != "https://cdn.example.invalid/video.mp4" {
		t.Fatalf("rawURL=%q", rawURL)
	}
	if loginCount != 1 || getCount != 2 {
		t.Fatalf("loginCount=%d getCount=%d want 1 login and 2 gets", loginCount, getCount)
	}
}

func TestAListListRelativeFreshUsesRefresh(t *testing.T) {
	refreshValues := []bool{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/auth/login":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 200,
				"data": map[string]any{"token": "test-token"},
			})
		case "/api/fs/list":
			var payload struct {
				Path    string `json:"path"`
				Refresh bool   `json:"refresh"`
			}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Fatalf("decode list payload: %v", err)
			}
			if payload.Path != "/115/FocusLock/videos" {
				t.Fatalf("path=%q", payload.Path)
			}
			refreshValues = append(refreshValues, payload.Refresh)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 200,
				"data": map[string]any{
					"content": []map[string]any{},
					"total":   0,
				},
			})
		default:
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()

	t.Setenv("FOCUSLOCK_ALIST_BASE_URL", server.URL)
	t.Setenv("FOCUSLOCK_ALIST_ROOT", "/115/FocusLock")
	t.Setenv("FOCUSLOCK_ALIST_USERNAME", "tester")
	t.Setenv("FOCUSLOCK_ALIST_PASSWORD", "secret")
	alistAuth.Lock()
	alistAuth.token = ""
	alistAuth.Unlock()

	if _, err := alistListRelative(context.Background(), "videos"); err != nil {
		t.Fatalf("alistListRelative: %v", err)
	}
	if _, err := alistListRelativeFresh(context.Background(), "videos"); err != nil {
		t.Fatalf("alistListRelativeFresh: %v", err)
	}
	if len(refreshValues) != 2 || refreshValues[0] || !refreshValues[1] {
		t.Fatalf("refreshValues=%v want [false true]", refreshValues)
	}
}

func TestAListRawURLUsesOnlyUpstreamDirectURL(t *testing.T) {
	getCount := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/auth/login":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 200,
				"data": map[string]any{"token": "test-token"},
			})
		case "/api/fs/get":
			getCount++
			w.Header().Set("Content-Type", "application/json")
			data := map[string]any{
				"name": "video.mp4",
				"size": 123,
				"sign": "alist-sign",
			}
			if getCount == 1 {
				data["raw_url"] = "https://cdn.example.invalid/direct/video.mp4"
				data["url"] = "https://cdn.example.invalid/fallback/video.mp4"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 200,
				"data": data,
			})
		default:
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()

	t.Setenv("FOCUSLOCK_ALIST_BASE_URL", server.URL)
	t.Setenv("FOCUSLOCK_ALIST_ROOT", "/115/FocusLock")
	t.Setenv("FOCUSLOCK_ALIST_USERNAME", "tester")
	t.Setenv("FOCUSLOCK_ALIST_PASSWORD", "secret")
	t.Setenv("FOCUSLOCK_ALIST_DOWNLOAD_BASE_URL", "http://192.168.8.223:5244")
	alistAuth.Lock()
	alistAuth.token = ""
	alistAuth.Unlock()
	uncacheAListRawURL("/115/FocusLock/videos/video.mp4")

	ctx := context.Background()
	rawURL, _, err := alistRawURLForRelativeFresh(ctx, "videos/video.mp4")
	if err != nil {
		t.Fatalf("raw url with direct url: %v", err)
	}
	if rawURL != "https://cdn.example.invalid/direct/video.mp4" {
		t.Fatalf("rawURL=%q want upstream raw_url", rawURL)
	}
	if strings.Contains(rawURL, "192.168.") || strings.Contains(rawURL, "/d/") || strings.Contains(rawURL, "sign=") {
		t.Fatalf("rawURL=%q should not expose alist signed download URL", rawURL)
	}

	_, _, err = alistRawURLForRelativeFresh(ctx, "videos/video.mp4")
	if err == nil {
		t.Fatalf("raw url with only sign succeeded; want failure")
	}
	if !strings.Contains(err.Error(), "empty raw_url") {
		t.Fatalf("err=%v want empty raw_url failure", err)
	}
}
