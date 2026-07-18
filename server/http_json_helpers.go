package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"time"
)

func genID() string {
	return fmt.Sprintf("%x", time.Now().UnixNano())[:12]
}

// ── HTTP Helpers ──

func sendJSON(w http.ResponseWriter, statusCode int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.WriteHeader(statusCode)
	json.NewEncoder(w).Encode(data)
}

func requireQueryDeviceID(w http.ResponseWriter, r *http.Request, endpoint string) (string, bool) {
	deviceId := strings.TrimSpace(r.URL.Query().Get("deviceId"))
	if deviceId == "" {
		log.Printf("%s rejected: missing deviceId remote=%s", endpoint, r.RemoteAddr)
		sendJSON(w, 400, map[string]string{"status": "error", "message": "Missing deviceId"})
		return "", false
	}
	return deviceId, true
}

func readJSON(r *http.Request) (map[string]any, error) {
	var data map[string]any
	if err := json.NewDecoder(r.Body).Decode(&data); err != nil {
		return nil, err
	}
	return data, nil
}

func getString(data map[string]any, key, def string) string {
	if v, ok := data[key].(string); ok {
		return v
	}
	return def
}

func getInt(data map[string]any, key string, def int) int {
	switch v := data[key].(type) {
	case float64:
		return int(v)
	case int:
		return v
	case int64:
		return int(v)
	}
	return def
}

func getBool(data map[string]any, key string, def bool) bool {
	if v, ok := data[key].(bool); ok {
		return v
	}
	return def
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func eventDeviceID(event map[string]any) string {
	return strings.TrimSpace(fmt.Sprint(event["deviceId"]))
}

func trimPreview(s string, n int) string {
	s = strings.ToValidUTF8(s, "")
	if len(s) > n {
		return strings.ToValidUTF8(s[:n], "")
	}
	return s
}

func handleHealth(w http.ResponseWriter, r *http.Request) {
	sendJSON(w, 200, map[string]any{
		"status":    "ok",
		"module":    "videohub_server",
		"pid":       os.Getpid(),
		"timestamp": time.Now().UnixMilli(),
	})
}
