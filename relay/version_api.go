package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"sync"
	"time"

	"remote-manager/pkg/version"
)

// Release 发布信息
type Release struct {
	Version      string `json:"version"`
	MinIOKey     string `json:"minio_key"`
	DownloadURL  string `json:"download_url,omitempty"`
	Checksum     string `json:"checksum"`
	Size         int64  `json:"size"`
	ReleaseNotes string `json:"release_notes"`
	ForceUpdate  bool   `json:"force_update"`
}

// ComponentRegistry 组件版本信息
type ComponentRegistry struct {
	LatestVersion string              `json:"latest_version"`
	MinVersion    string              `json:"min_version"`
	Releases      map[string]*Release `json:"releases"`
}

// VersionRegistry 版本注册表
type VersionRegistry struct {
	ComponentRegistry                     // 默认 (Agent)
	CLI               *ComponentRegistry  `json:"cli,omitempty"`
	mu                sync.RWMutex
}

// LoadVersionRegistry 从文件加载版本信息
func LoadVersionRegistry(filepath string) (*VersionRegistry, error) {
	data, err := os.ReadFile(filepath)
	if err != nil {
		return nil, err
	}

	var registry VersionRegistry
	if err := json.Unmarshal(data, &registry); err != nil {
		return nil, err
	}

	// 确保 Map 初始化
	if registry.Releases == nil {
		registry.Releases = make(map[string]*Release)
	}

	return &registry, nil
}

// GetRelease 获取指定平台的发布版本
func (vr *VersionRegistry) GetRelease(component, os, arch string) *Release {
	vr.mu.RLock()
	defer vr.mu.RUnlock()

	var target *ComponentRegistry
	if component == "cli" {
		target = vr.CLI
	} else {
		target = &vr.ComponentRegistry
	}

	if target == nil || target.Releases == nil {
		return nil
	}

	key := fmt.Sprintf("%s-%s", os, arch)
	return target.Releases[key]
}

// ReloadVersionRegistry 重新加载版本注册表
func (s *RelayServer) ReloadVersionRegistry() error {
	registry, err := LoadVersionRegistry("versions.json")
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.versionRegistry = registry
	s.mu.Unlock()
	s.log.Info("Version registry reloaded", map[string]interface{}{"latest": registry.LatestVersion})
	return nil
}

// handleVersionReload 处理重新加载请求
func (s *RelayServer) handleVersionReload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// 验证 API Key (简单验证)
	authHeader := r.Header.Get("Authorization")
	if authHeader != "Bearer "+s.apiKey {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	if err := s.ReloadVersionRegistry(); err != nil {
		s.log.Error("Failed to reload registry", map[string]interface{}{"error": err.Error()})
		http.Error(w, "Failed to reload registry: "+err.Error(), http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusOK)
	w.Write([]byte("Registry reloaded successfully"))
}

func (s *RelayServer) handleVersionUpdate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// Check Auth
	authHeader := r.Header.Get("Authorization")
	if authHeader != "Bearer "+s.apiKey {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	// Read Body
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "Failed to read body: "+err.Error(), http.StatusBadRequest)
		return
	}
	defer r.Body.Close()

	// Validate JSON
	var registry VersionRegistry
	if err := json.Unmarshal(body, &registry); err != nil {
		http.Error(w, "Invalid JSON: "+err.Error(), http.StatusBadRequest)
		return
	}

	// Write to file
	if err := os.WriteFile("versions.json", body, 0644); err != nil {
		s.log.Error("Failed to write versions.json", map[string]interface{}{"error": err.Error()})
		http.Error(w, "Failed to save registry: "+err.Error(), http.StatusInternalServerError)
		return
	}

	// Reload
	if err := s.ReloadVersionRegistry(); err != nil {
		s.log.Error("Failed to reload registry", map[string]interface{}{"error": err.Error()})
		http.Error(w, "Failed to reload registry: "+err.Error(), http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusOK)
	w.Write([]byte("Registry updated and reloaded successfully"))
}

// handleVersionCheck 处理版本检查请求
func (s *RelayServer) handleVersionCheck(w http.ResponseWriter, r *http.Request) {
	// 解析查询参数
	currentVersion := r.URL.Query().Get("current")
	os := r.URL.Query().Get("os")
	arch := r.URL.Query().Get("arch")
	component := r.URL.Query().Get("component")

	if currentVersion == "" || os == "" || arch == "" {
		http.Error(w, "Missing parameters", http.StatusBadRequest)
		return
	}

	if component == "" {
		component = "agent"
	}

	// 获取对应平台的最新版本
	release := s.versionRegistry.GetRelease(component, os, arch)
	if release == nil {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"update_available": false,
			"message":          "No release for your platform",
		})
		return
	}

	// 版本比较
	current, err := version.ParseSemVer(currentVersion)
	if err != nil {
		http.Error(w, "Invalid current version", http.StatusBadRequest)
		return
	}

	latest, err := version.ParseSemVer(release.Version)
	if err != nil {
		http.Error(w, "Invalid latest version", http.StatusInternalServerError)
		return
	}

	updateAvailable := latest.IsNewer(current)

	// 生成预签名下载 URL（30分钟有效期）
	var downloadURL string
	if updateAvailable && s.minioClient != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()

		presignedURL, err := s.minioClient.GetPresignedDownloadURL(
			ctx, release.MinIOKey, 30*time.Minute)
		if err == nil {
			downloadURL = presignedURL
		}
	}

	// 构建响应
	response := map[string]interface{}{
		"update_available": updateAvailable,
		"current_version":  currentVersion,
		"latest_version":   release.Version,
	}

	if updateAvailable {
		response["release"] = map[string]interface{}{
			"version":       release.Version,
			"download_url":  downloadURL,
			"checksum":      release.Checksum,
			"size":          release.Size,
			"release_notes": release.ReleaseNotes,
			"force_update":  release.ForceUpdate,
		}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response)
}
