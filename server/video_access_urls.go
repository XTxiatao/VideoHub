package main

import (
	"net/http"
	"os"
	"strings"
)

const (
	defaultVideoHubPublicBaseURL = ""
	defaultVideoHubLANBaseURL    = "http://192.168.8.223:8094"
)

var (
	publicBaseURL string
	lanBaseURL    string
)

func initVideoAccessURLs() {
	publicBaseURL = strings.TrimRight(strings.TrimSpace(os.Getenv("FOCUSLOCK_PUBLIC_BASE_URL")), "/")
	if publicBaseURL == "" {
		publicBaseURL = defaultVideoHubPublicBaseURL
	}
	lanBaseURL = strings.TrimRight(strings.TrimSpace(os.Getenv("FOCUSLOCK_LAN_BASE_URL")), "/")
	if lanBaseURL == "" {
		lanBaseURL = defaultVideoHubLANBaseURL
	}
}

func requestBaseURL(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if forwarded := r.Header.Get("X-Forwarded-Proto"); forwarded != "" {
		scheme = strings.TrimSpace(strings.Split(forwarded, ",")[0])
	}
	return strings.TrimRight(scheme+"://"+r.Host, "/")
}

func publicURL(path string) string {
	if publicBaseURL == "" {
		return path
	}
	return publicBaseURL + path
}

func lanURL(path string) string {
	if lanBaseURL == "" {
		return ""
	}
	return lanBaseURL + path
}

func requestURL(r *http.Request, path string) string {
	if r == nil {
		if publicBaseURL != "" {
			return publicURL(path)
		}
		if lanBaseURL != "" {
			return lanURL(path)
		}
		return path
	}
	return requestBaseURL(r) + path
}

func preferredURL(r *http.Request, path string) string {
	if r != nil && isLANRequest(r) && lanBaseURL != "" {
		return lanURL(path)
	}
	if r == nil && lanBaseURL != "" {
		return lanURL(path)
	}
	return requestURL(r, path)
}

func downloadCandidates(r *http.Request, path string) []string {
	candidates := []string{}
	if lan := lanURL(path); lan != "" {
		candidates = append(candidates, lan)
	}
	candidates = append(candidates, requestURL(r, path))
	if publicBaseURL != "" {
		candidates = append(candidates, publicURL(path))
	}
	return uniqueStrings(candidates)
}

func isLANRequest(r *http.Request) bool {
	if r == nil || lanBaseURL == "" {
		return false
	}
	return strings.EqualFold(requestBaseURL(r), lanBaseURL)
}

func uniqueStrings(values []string) []string {
	seen := map[string]bool{}
	result := []string{}
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		result = append(result, value)
	}
	return result
}
