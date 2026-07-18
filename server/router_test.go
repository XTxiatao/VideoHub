package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRouterExposesOnlyVideoServiceRoutes(t *testing.T) {
	runtimeDir = t.TempDir()

	health := httptest.NewRecorder()
	router(health, httptest.NewRequest(http.MethodGet, "/api/health", nil))
	if health.Code != http.StatusOK {
		t.Fatalf("health status=%d body=%s", health.Code, health.Body.String())
	}
	var payload map[string]any
	if err := json.Unmarshal(health.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode health: %v", err)
	}
	if payload["module"] != "videohub_server" {
		t.Fatalf("health module=%v want videohub_server", payload["module"])
	}

	videoStatus := httptest.NewRecorder()
	router(videoStatus, httptest.NewRequest(http.MethodGet, "/api/videos/sync-status", nil))
	if videoStatus.Code == http.StatusNotFound {
		t.Fatalf("video sync status route is not registered: %s", videoStatus.Body.String())
	}

	focusLockOTA := httptest.NewRecorder()
	router(focusLockOTA, httptest.NewRequest(http.MethodGet, "/api/version/latest", nil))
	if focusLockOTA.Code != http.StatusNotFound {
		t.Fatalf("FocusLock OTA status=%d want 404 body=%s", focusLockOTA.Code, focusLockOTA.Body.String())
	}
}
