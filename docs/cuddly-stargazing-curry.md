# Agent 自动更新功能 - 实现计划

## 概述

基于现有的手动更新机制（CLI → MinIO → Agent），添加 Agent 端的自动版本检查和更新功能。

**设计原则**：
- ✅ 自动下载和安装，但需手动重启（安全且可控）
- ✅ 单一渠道（stable），简化实现
- ✅ 配置文件 + MinIO 存储，易于管理
- ✅ 先实现核心功能，不包含 Web UI

## 关键文件清单

### 新增文件（8个）

```
pkg/version/
├── version.go              # 版本信息和常量
├── compare.go              # 语义化版本比较

pkg/updater/
├── updater.go              # 更新器核心（检查、下载、安装）
├── scheduler.go            # 定时检查调度器

relay/
├── version_api.go          # 版本检查 HTTP API
├── versions.json           # 版本元数据配置文件（示例）

agent/
├── updater.go              # Agent 端更新管理器（封装 pkg/updater）
```

### 修改文件（4个）

```
pkg/config/config.go        # 添加 AutoUpdateConfig
pkg/protocol/message.go     # 添加版本检查相关消息（可选）
agent/core/agent.go         # 集成自动更新调度器
relay/server.go             # 注册版本检查 API 路由
```

## 实现方案

### 阶段 1：版本管理基础（核心）

#### 1.1 创建版本管理模块 `pkg/version/version.go`

```go
package version

import (
    "runtime"
    "time"
)

// 通过 ldflags 在编译时注入
var (
    Version   = "1.1.0"      // 当前版本
    GitCommit = "unknown"
    BuildDate = "unknown"
)

type Info struct {
    Version   string `json:"version"`
    GitCommit string `json:"git_commit"`
    BuildDate string `json:"build_date"`
    OS        string `json:"os"`
    Arch      string `json:"arch"`
}

func GetInfo() *Info {
    return &Info{
        Version:   Version,
        GitCommit: GitCommit,
        BuildDate: BuildDate,
        OS:        runtime.GOOS,
        Arch:      runtime.GOARCH,
    }
}
```

**构建脚本修改**：在 Makefile 或构建脚本中注入版本：
```bash
go build -ldflags "-X 'remote-manager/pkg/version.Version=1.2.0' \
                   -X 'remote-manager/pkg/version.GitCommit=$(git rev-parse HEAD)' \
                   -X 'remote-manager/pkg/version.BuildDate=$(date -u +%Y-%m-%dT%H:%M:%SZ)'"
```

#### 1.2 语义化版本比较 `pkg/version/compare.go`

```go
package version

import (
    "fmt"
    "strconv"
    "strings"
)

type SemVer struct {
    Major int
    Minor int
    Patch int
}

// ParseSemVer 解析版本号（如 "1.2.3"）
func ParseSemVer(v string) (*SemVer, error) {
    v = strings.TrimPrefix(v, "v")
    parts := strings.Split(v, ".")
    if len(parts) != 3 {
        return nil, fmt.Errorf("invalid version: %s", v)
    }

    major, _ := strconv.Atoi(parts[0])
    minor, _ := strconv.Atoi(parts[1])
    patch, _ := strconv.Atoi(parts[2])

    return &SemVer{Major: major, Minor: minor, Patch: patch}, nil
}

// Compare 返回: 1(a>b), 0(a==b), -1(a<b)
func (a *SemVer) Compare(b *SemVer) int {
    if a.Major != b.Major {
        if a.Major > b.Major { return 1 }
        return -1
    }
    if a.Minor != b.Minor {
        if a.Minor > b.Minor { return 1 }
        return -1
    }
    if a.Patch != b.Patch {
        if a.Patch > b.Patch { return 1 }
        return -1
    }
    return 0
}

func (a *SemVer) IsNewer(b *SemVer) bool {
    return a.Compare(b) > 0
}
```

### 阶段 2：配置扩展

#### 2.1 修改 `pkg/config/config.go`

```go
// AutoUpdateConfig 自动更新配置
type AutoUpdateConfig struct {
    Enabled        bool `json:"enabled"`          // 是否启用自动更新
    CheckInterval  int  `json:"check_interval"`   // 检查间隔（小时）
    AutoInstall    bool `json:"auto_install"`     // 自动安装（默认true）
    AutoRestart    bool `json:"auto_restart"`     // 自动重启（默认false）
    VerifyChecksum bool `json:"verify_checksum"`  // 验证SHA256（默认true）
}

// AgentConfig 添加字段
type AgentConfig struct {
    Server       string              `json:"server"`
    Key          string              `json:"key"`
    AgentID      string              `json:"agent_id"`
    Tag          string              `json:"tag"`
    IDFile       string              `json:"idfile"`
    ReconnectSec int                 `json:"reconnect_sec"`
    MinIO        MinIOConfig         `json:"minio"`
    ProxyTargets []ProxyTargetConfig `json:"proxy_targets"`
    AutoUpdate   AutoUpdateConfig    `json:"auto_update"`  // 新增
}

// 默认配置
func DefaultAutoUpdateConfig() AutoUpdateConfig {
    return AutoUpdateConfig{
        Enabled:        false,  // 默认关闭，需手动启用
        CheckInterval:  24,     // 每24小时检查一次
        AutoInstall:    true,   // 自动安装
        AutoRestart:    false,  // 需手动重启
        VerifyChecksum: true,   // 强制验证
    }
}
```

**配置文件示例** `agent_config.json`:
```json
{
  "server": "http://relay.example.com:8850",
  "key": "your-api-key",
  "auto_update": {
    "enabled": true,
    "check_interval": 24,
    "auto_install": true,
    "auto_restart": false,
    "verify_checksum": true
  }
}
```

### 阶段 3：Relay Server 版本 API

#### 3.1 版本元数据配置文件 `relay/versions.json`

```json
{
  "latest_version": "1.2.0",
  "min_version": "1.0.0",
  "releases": {
    "linux-amd64": {
      "version": "1.2.0",
      "minio_key": "releases/1.2.0/agent-linux-amd64",
      "checksum": "abc123def456...",
      "size": 12345678,
      "release_notes": "## v1.2.0\n- 添加自动更新功能\n- 性能优化",
      "force_update": false
    },
    "windows-amd64": {
      "version": "1.2.0",
      "minio_key": "releases/1.2.0/agent-windows-amd64.exe",
      "checksum": "def789ghi012...",
      "size": 13456789,
      "release_notes": "## v1.2.0\n- 添加自动更新功能\n- 性能优化",
      "force_update": false
    },
    "darwin-amd64": {
      "version": "1.2.0",
      "minio_key": "releases/1.2.0/agent-darwin-amd64",
      "checksum": "ghi345jkl678...",
      "size": 12789456,
      "release_notes": "## v1.2.0\n- 添加自动更新功能\n- 性能优化",
      "force_update": false
    }
  }
}
```

#### 3.2 版本检查 API `relay/version_api.go`

```go
package main

import (
    "context"
    "encoding/json"
    "fmt"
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

// VersionRegistry 版本注册表
type VersionRegistry struct {
    LatestVersion string              `json:"latest_version"`
    MinVersion    string              `json:"min_version"`
    Releases      map[string]*Release `json:"releases"` // "os-arch" -> Release
    mu            sync.RWMutex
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

    return &registry, nil
}

// GetRelease 获取指定平台的发布版本
func (vr *VersionRegistry) GetRelease(os, arch string) *Release {
    vr.mu.RLock()
    defer vr.mu.RUnlock()

    key := fmt.Sprintf("%s-%s", os, arch)
    return vr.Releases[key]
}

// handleVersionCheck 处理版本检查请求
func (s *RelayServer) handleVersionCheck(w http.ResponseWriter, r *http.Request) {
    // 解析查询参数
    currentVersion := r.URL.Query().Get("current")
    os := r.URL.Query().Get("os")
    arch := r.URL.Query().Get("arch")

    if currentVersion == "" || os == "" || arch == "" {
        http.Error(w, "Missing parameters", http.StatusBadRequest)
        return
    }

    // 获取对应平台的最新版本
    release := s.versionRegistry.GetRelease(os, arch)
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
```

#### 3.3 修改 `relay/server.go` 注册 API

```go
// RelayServer 添加字段
type RelayServer struct {
    // ... 现有字段 ...
    versionRegistry *VersionRegistry
}

// 在 NewRelayServer 或 main 中初始化
func (s *RelayServer) initVersionRegistry() error {
    registry, err := LoadVersionRegistry("versions.json")
    if err != nil {
        log.Printf("Warning: Failed to load version registry: %v", err)
        // 使用空注册表，不阻止服务启动
        s.versionRegistry = &VersionRegistry{
            Releases: make(map[string]*Release),
        }
        return nil
    }
    s.versionRegistry = registry
    log.Printf("Version registry loaded: latest=%s", registry.LatestVersion)
    return nil
}

// 注册路由（在现有路由注册处添加）
func (s *RelayServer) registerRoutes() {
    // ... 现有路由 ...

    // 版本检查 API（无需认证）
    http.HandleFunc("/api/version/check", s.handleVersionCheck)
}
```

### 阶段 4：更新器核心

#### 4.1 更新器实现 `pkg/updater/updater.go`

```go
package updater

import (
    "context"
    "crypto/sha256"
    "encoding/hex"
    "encoding/json"
    "fmt"
    "io"
    "net/http"
    "os"
    "path/filepath"
    "runtime"
    "time"

    "remote-manager/pkg/version"
)

// Release 发布信息（与 relay 保持一致）
type Release struct {
    Version      string `json:"version"`
    DownloadURL  string `json:"download_url"`
    Checksum     string `json:"checksum"`
    Size         int64  `json:"size"`
    ReleaseNotes string `json:"release_notes"`
    ForceUpdate  bool   `json:"force_update"`
}

// Updater 更新器
type Updater struct {
    serverURL      string
    currentVersion *version.SemVer
    verifyChecksum bool
}

// NewUpdater 创建更新器
func NewUpdater(serverURL string) (*Updater, error) {
    current, err := version.ParseSemVer(version.Version)
    if err != nil {
        return nil, fmt.Errorf("parse current version failed: %w", err)
    }

    return &Updater{
        serverURL:      serverURL,
        currentVersion: current,
        verifyChecksum: true,
    }, nil
}

// CheckForUpdate 检查更新
func (u *Updater) CheckForUpdate(ctx context.Context) (*Release, error) {
    url := fmt.Sprintf("%s/api/version/check?current=%s&os=%s&arch=%s",
        u.serverURL, version.Version, runtime.GOOS, runtime.GOARCH)

    req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
    if err != nil {
        return nil, err
    }

    client := &http.Client{Timeout: 10 * time.Second}
    resp, err := client.Do(req)
    if err != nil {
        return nil, fmt.Errorf("request failed: %w", err)
    }
    defer resp.Body.Close()

    if resp.StatusCode != http.StatusOK {
        return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
    }

    var result struct {
        UpdateAvailable bool     `json:"update_available"`
        LatestVersion   string   `json:"latest_version"`
        Release         *Release `json:"release,omitempty"`
    }

    if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
        return nil, err
    }

    if !result.UpdateAvailable {
        return nil, nil
    }

    return result.Release, nil
}

// DownloadUpdate 下载更新
func (u *Updater) DownloadUpdate(ctx context.Context, release *Release) (string, error) {
    tempFile := filepath.Join(os.TempDir(),
        fmt.Sprintf("agent-update-%s", release.Version))

    // 下载文件
    if err := u.downloadFile(ctx, release.DownloadURL, tempFile); err != nil {
        return "", fmt.Errorf("download failed: %w", err)
    }

    // 验证校验和
    if u.verifyChecksum {
        if err := u.verifyFileChecksum(tempFile, release.Checksum); err != nil {
            os.Remove(tempFile)
            return "", fmt.Errorf("checksum verification failed: %w", err)
        }
    }

    return tempFile, nil
}

// InstallUpdate 安装更新（不重启）
func (u *Updater) InstallUpdate(updateFile string) (string, error) {
    exePath, err := os.Executable()
    if err != nil {
        return "", fmt.Errorf("get executable failed: %w", err)
    }
    exePath, _ = filepath.EvalSymlinks(exePath)

    backupPath := exePath + ".backup"
    newPath := exePath + ".new"

    // 1. 复制更新文件到 .new
    if err := u.copyFile(updateFile, newPath); err != nil {
        return "", fmt.Errorf("copy update failed: %w", err)
    }
    os.Chmod(newPath, 0755)

    // 2. 备份当前版本
    os.Remove(backupPath)
    if err := os.Rename(exePath, backupPath); err != nil {
        os.Remove(newPath)
        return "", fmt.Errorf("backup failed: %w", err)
    }

    // 3. 安装新版本
    if err := os.Rename(newPath, exePath); err != nil {
        // 回滚
        os.Rename(backupPath, exePath)
        return "", fmt.Errorf("install failed: %w", err)
    }

    return backupPath, nil
}

// downloadFile 下载文件
func (u *Updater) downloadFile(ctx context.Context, url, dest string) error {
    req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
    if err != nil {
        return err
    }

    client := &http.Client{Timeout: 10 * time.Minute}
    resp, err := client.Do(req)
    if err != nil {
        return err
    }
    defer resp.Body.Close()

    if resp.StatusCode != http.StatusOK {
        return fmt.Errorf("HTTP %d", resp.StatusCode)
    }

    file, err := os.Create(dest)
    if err != nil {
        return err
    }
    defer file.Close()

    _, err = io.Copy(file, resp.Body)
    return err
}

// verifyFileChecksum 验证文件 SHA256
func (u *Updater) verifyFileChecksum(filePath, expected string) error {
    file, err := os.Open(filePath)
    if err != nil {
        return err
    }
    defer file.Close()

    hash := sha256.New()
    if _, err := io.Copy(hash, file); err != nil {
        return err
    }

    actual := hex.EncodeToString(hash.Sum(nil))
    if actual != expected {
        return fmt.Errorf("checksum mismatch: expected %s, got %s",
            expected, actual)
    }

    return nil
}

// copyFile 复制文件
func (u *Updater) copyFile(src, dst string) error {
    source, err := os.Open(src)
    if err != nil {
        return err
    }
    defer source.Close()

    destination, err := os.Create(dst)
    if err != nil {
        return err
    }
    defer destination.Close()

    _, err = io.Copy(destination, source)
    return err
}
```

#### 4.2 定时调度器 `pkg/updater/scheduler.go`

```go
package updater

import (
    "context"
    "fmt"
    "os"
    "time"
)

// Scheduler 自动更新调度器
type Scheduler struct {
    updater       *Updater
    checkInterval time.Duration
    autoInstall   bool
    stopCh        chan struct{}
}

// NewScheduler 创建调度器
func NewScheduler(updater *Updater, interval time.Duration, autoInstall bool) *Scheduler {
    return &Scheduler{
        updater:       updater,
        checkInterval: interval,
        autoInstall:   autoInstall,
        stopCh:        make(chan struct{}),
    }
}

// Start 启动定时检查（阻塞）
func (s *Scheduler) Start() {
    ticker := time.NewTicker(s.checkInterval)
    defer ticker.Stop()

    fmt.Printf("[AutoUpdate] Scheduler started, check interval: %s\n",
        s.checkInterval)

    // 启动后延迟5分钟再首次检查（避免启动时网络问题）
    time.Sleep(5 * time.Minute)
    s.checkAndUpdate()

    for {
        select {
        case <-ticker.C:
            s.checkAndUpdate()
        case <-s.stopCh:
            fmt.Println("[AutoUpdate] Scheduler stopped")
            return
        }
    }
}

// Stop 停止调度器
func (s *Scheduler) Stop() {
    close(s.stopCh)
}

// checkAndUpdate 检查并更新
func (s *Scheduler) checkAndUpdate() {
    ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
    defer cancel()

    fmt.Println("[AutoUpdate] Checking for updates...")

    // 检查更新
    release, err := s.updater.CheckForUpdate(ctx)
    if err != nil {
        fmt.Printf("[AutoUpdate] Check failed: %v\n", err)
        return
    }

    if release == nil {
        fmt.Println("[AutoUpdate] Already up to date")
        return
    }

    fmt.Printf("[AutoUpdate] New version available: %s\n", release.Version)
    fmt.Printf("[AutoUpdate] Release notes:\n%s\n", release.ReleaseNotes)

    // 如果不自动安装且非强制更新，只记录日志
    if !s.autoInstall && !release.ForceUpdate {
        fmt.Println("[AutoUpdate] Auto-install disabled, skipping update")
        fmt.Println("[AutoUpdate] Please update manually using CLI")
        return
    }

    // 下载更新
    fmt.Printf("[AutoUpdate] Downloading update (%.2f MB)...\n",
        float64(release.Size)/1024/1024)

    updateFile, err := s.updater.DownloadUpdate(ctx, release)
    if err != nil {
        fmt.Printf("[AutoUpdate] Download failed: %v\n", err)
        return
    }
    defer os.Remove(updateFile)

    fmt.Println("[AutoUpdate] Download completed")

    // 安装更新
    fmt.Println("[AutoUpdate] Installing update...")
    backupPath, err := s.updater.InstallUpdate(updateFile)
    if err != nil {
        fmt.Printf("[AutoUpdate] Install failed: %v\n", err)
        return
    }

    fmt.Printf("[AutoUpdate] Update installed successfully!\n")
    fmt.Printf("[AutoUpdate] Backup: %s\n", backupPath)
    fmt.Println("[AutoUpdate] ⚠️  Please restart the agent to use the new version")

    // 注意：不自动重启，需要用户手动重启
}
```

### 阶段 5：Agent 集成

#### 5.1 Agent 更新管理器 `agent/updater.go`

```go
package main

import (
    "time"

    "remote-manager/agent/core"
    "remote-manager/pkg/updater"
)

// StartAutoUpdater 启动自动更新器
func StartAutoUpdater(agent *core.Agent, cfg AutoUpdateConfig) {
    if !cfg.Enabled {
        return
    }

    u, err := updater.NewUpdater(agent.Config.ServerURL)
    if err != nil {
        fmt.Printf("[AutoUpdate] Failed to create updater: %v\n", err)
        return
    }

    interval := time.Duration(cfg.CheckInterval) * time.Hour
    scheduler := updater.NewScheduler(u, interval, cfg.AutoInstall)

    // 在单独的 goroutine 中运行
    go scheduler.Start()
}
```

#### 5.2 修改 `agent/core/agent.go` 集成

在 `agent/main.go` 的 `main()` 函数中添加：

```go
func main() {
    // ... 现有的初始化代码 ...

    // 创建 Agent
    agent := core.NewAgent(runtimeCfg, proxyTargets)

    // 启动自动更新器（如果启用）
    if cfg.AutoUpdate.Enabled {
        StartAutoUpdater(agent, cfg.AutoUpdate)
    }

    // 运行 Agent 主循环
    agent.Run(handler.HandleMessage)
}
```

## 测试方案

### 1. 单元测试

```go
// pkg/version/compare_test.go
func TestVersionCompare(t *testing.T) {
    tests := []struct {
        a, b     string
        expected int
    }{
        {"1.0.0", "1.0.1", -1},
        {"2.0.0", "1.9.9", 1},
        {"1.2.3", "1.2.3", 0},
    }

    for _, tt := range tests {
        va, _ := ParseSemVer(tt.a)
        vb, _ := ParseSemVer(tt.b)
        if got := va.Compare(vb); got != tt.expected {
            t.Errorf("Compare(%s, %s) = %d, want %d",
                tt.a, tt.b, got, tt.expected)
        }
    }
}

// pkg/updater/updater_test.go
func TestChecksumVerification(t *testing.T) {
    // 创建测试文件
    testFile := "test.bin"
    testData := []byte("test content")
    os.WriteFile(testFile, testData, 0644)
    defer os.Remove(testFile)

    // 计算预期校验和
    hash := sha256.Sum256(testData)
    expected := hex.EncodeToString(hash[:])

    // 验证
    u := &Updater{verifyChecksum: true}
    err := u.verifyFileChecksum(testFile, expected)
    if err != nil {
        t.Errorf("Checksum verification failed: %v", err)
    }
}
```

### 2. 集成测试步骤

#### 准备工作
1. 构建旧版本 Agent（版本 1.1.0）
2. 构建新版本 Agent（版本 1.2.0）
3. 上传新版本到 MinIO：`releases/1.2.0/agent-{os}-{arch}`
4. 计算 SHA256：`sha256sum agent-linux-amd64`
5. 更新 `relay/versions.json`

#### 测试场景

**场景 1：正常更新流程**
```bash
# 1. 启动旧版本 Agent（1.1.0）
./agent -config agent_config.json

# 2. 查看日志确认版本检查
[AutoUpdate] Checking for updates...
[AutoUpdate] New version available: 1.2.0
[AutoUpdate] Downloading update...
[AutoUpdate] Download completed
[AutoUpdate] Installing update...
[AutoUpdate] Update installed successfully!
[AutoUpdate] ⚠️  Please restart the agent to use the new version

# 3. 重启 Agent
pkill agent
./agent -config agent_config.json

# 4. 验证新版本
[Agent] Connected to relay server (version: 1.2.0)
```

**场景 2：校验和验证失败**
- 修改 versions.json 中的 checksum 为错误值
- Agent 应拒绝安装并保持旧版本
- 日志应显示 "checksum verification failed"

**场景 3：网络失败重试**
- 关闭 MinIO 或 Relay Server
- Agent 应记录错误并在下次调度时重试
- 不应崩溃或影响正常功能

**场景 4：手动重启测试**
- 更新安装后不自动重启
- 手动重启后应使用新版本
- 备份文件 `.backup` 应存在

### 3. 验证清单

- [ ] 版本号正确注入到二进制
- [ ] API `/api/version/check` 返回正确的版本信息
- [ ] 预签名 URL 有效且可下载
- [ ] SHA256 校验和验证通过
- [ ] 更新安装后旧版本备份为 `.backup`
- [ ] 重启后运行新版本
- [ ] 定时检查按配置间隔执行
- [ ] auto_install=false 时只记录不安装
- [ ] 强制更新（force_update=true）时忽略 auto_install
- [ ] 跨平台支持（Linux、Windows、macOS）

## 部署流程

### 1. 发布新版本

```bash
#!/bin/bash
# scripts/release.sh

VERSION="1.2.0"
COMMIT=$(git rev-parse HEAD)
DATE=$(date -u +%Y-%m-%dT%H:%M:%SZ)

# 为每个平台构建
for GOOS in linux windows darwin; do
  for GOARCH in amd64 arm64; do
    OUTPUT="agent-${GOOS}-${GOARCH}"
    [ "$GOOS" = "windows" ] && OUTPUT="${OUTPUT}.exe"

    echo "Building ${OUTPUT}..."
    GOOS=$GOOS GOARCH=$GOARCH go build \
      -ldflags "-X 'remote-manager/pkg/version.Version=${VERSION}' \
                -X 'remote-manager/pkg/version.GitCommit=${COMMIT}' \
                -X 'remote-manager/pkg/version.BuildDate=${DATE}'" \
      -o "build/${OUTPUT}" ./agent

    # 计算校验和
    SHA256=$(sha256sum "build/${OUTPUT}" | awk '{print $1}')
    echo "${OUTPUT}: ${SHA256}"

    # 上传到 MinIO
    mc cp "build/${OUTPUT}" \
      "myminio/remote-manager/releases/${VERSION}/${OUTPUT}"
  done
done
```

### 2. 更新版本配置

编辑 `relay/versions.json`：
```json
{
  "latest_version": "1.2.0",
  "min_version": "1.0.0",
  "releases": {
    "linux-amd64": {
      "version": "1.2.0",
      "minio_key": "releases/1.2.0/agent-linux-amd64",
      "checksum": "<计算出的SHA256>",
      "size": 12345678,
      "release_notes": "## v1.2.0\n...",
      "force_update": false
    }
  }
}
```

### 3. 重启 Relay Server

```bash
systemctl restart remote-manager-relay
# 或
pkill relay && ./relay
```

### 4. 监控更新进度

```bash
# 查看 Agent 日志
tail -f /var/log/remote-manager-agent.log | grep AutoUpdate
```

## 实现时间估算

- **阶段 1** (版本管理基础): 4小时
- **阶段 2** (配置扩展): 2小时
- **阶段 3** (Relay API): 6小时
- **阶段 4** (更新器核心): 8小时
- **阶段 5** (Agent 集成): 4小时
- **测试和调试**: 8小时
- **文档编写**: 2小时

**总计**: 约 34 小时（4-5 个工作日）

## 注意事项

1. **权限问题**: Agent 必须有权限替换自身可执行文件（Linux 可能需要 sudo）
2. **Windows 特殊处理**: 运行中的 exe 无法直接替换，需要先备份再替换
3. **配置兼容性**: 新版本配置应向后兼容，避免旧配置失效
4. **灰度发布**: 可通过 `force_update=false` 和 `auto_install=false` 控制更新节奏
5. **回滚策略**: 保留 `.backup` 文件，如有问题可手动回滚

## 安全检查清单

- [x] SHA256 校验和强制验证
- [x] MinIO 预签名 URL（30分钟有效期）
- [x] 版本比较逻辑（防止降级）
- [x] 备份机制（更新失败自动回滚）
- [x] 文件权限检查（0755）
- [ ] 可选：GPG 签名验证（未来增强）
- [ ] 可选：下载速率限制（未来增强）

## 后续增强（可选）

1. **下载进度显示**: 在下载时显示进度条
2. **断点续传**: 支持大文件下载中断后继续
3. **多渠道支持**: 添加 beta/nightly 渠道
4. **更新历史**: 记录每次更新的时间和结果
5. **Web UI**: 在 Relay Web 界面显示 Agent 版本和可用更新
6. **通知机制**: 更新成功/失败时发送通知（邮件/Webhook）
7. **健康检查**: 更新后验证新版本运行正常
8. **更新窗口**: 配置允许更新的时间段
