// Package tools 提供部署工具管理功能
package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// MinIO 配置路径
const (
	ToolsConfigKey = "tools/tools.json"
)

// ToolType 工具类型
type ToolType string

const (
	TypeBinary  ToolType = "binary"  // 单个可执行文件
	TypeArchive ToolType = "archive" // 压缩包，需要解压
)

// Tool 工具定义
type Tool struct {
	Name        string   `json:"name"`         // 工具名称
	DisplayName string   `json:"display_name"` // 显示名称
	MinIOKey    string   `json:"minio_key"`    // MinIO 存储路径
	Type        ToolType `json:"type"`         // 工具类型
	Version     string   `json:"version"`      // 版本号
	Description string   `json:"description"`  // 描述
	Category    string   `json:"category"`     // 分类
}

// ToolsConfig 工具配置文件
type ToolsConfig struct {
	Tools []Tool `json:"tools"`
}

// InstalledTool 已安装的工具信息
type InstalledTool struct {
	Name      string `json:"name"`
	Version   string `json:"version"`
	Path      string `json:"path"`
	Installed string `json:"installed"` // 安装时间
}

// InstalledConfig 已安装工具配置
type InstalledConfig struct {
	Tools []InstalledTool `json:"tools"`
}

// MinIOClient MinIO 客户端接口
type MinIOClient interface {
	DownloadFile(ctx context.Context, objectKey, localPath string, showProgress bool) error
	DownloadToMemory(ctx context.Context, objectKey string) ([]byte, error)
}

// Manager 工具管理器
type Manager struct {
	toolsDir      string       // 工具安装目录
	minioClient   MinIOClient  // MinIO 客户端
	config        *ToolsConfig // 可用工具配置
	installedFile string       // 已安装工具配置文件路径
}

// NewManager 创建工具管理器
func NewManager(toolsDir string, minioClient MinIOClient) *Manager {
	return &Manager{
		toolsDir:      toolsDir,
		minioClient:   minioClient,
		installedFile: filepath.Join(toolsDir, "installed.json"),
	}
}

// GetToolsDir 获取工具目录（基于可执行文件位置）
func GetToolsDir() string {
	exe, err := os.Executable()
	if err != nil {
		return filepath.Join(".", "tools")
	}
	exe, _ = filepath.EvalSymlinks(exe)
	return filepath.Join(filepath.Dir(exe), "tools")
}

// LoadConfig 从 MinIO 加载工具配置
func (m *Manager) LoadConfig(ctx context.Context) error {
	if m.minioClient == nil {
		return fmt.Errorf("MinIO client not initialized")
	}

	data, err := m.minioClient.DownloadToMemory(ctx, ToolsConfigKey)
	if err != nil {
		return fmt.Errorf("download tools config failed: %v", err)
	}

	var config ToolsConfig
	if err := json.Unmarshal(data, &config); err != nil {
		return fmt.Errorf("parse tools config failed: %v", err)
	}

	m.config = &config
	return nil
}

// ListAvailable 列出可用工具
func (m *Manager) ListAvailable(ctx context.Context) ([]Tool, error) {
	if m.config == nil {
		if err := m.LoadConfig(ctx); err != nil {
			return nil, err
		}
	}
	return m.config.Tools, nil
}

// ListInstalled 列出已安装工具
func (m *Manager) ListInstalled() ([]InstalledTool, error) {
	data, err := os.ReadFile(m.installedFile)
	if err != nil {
		if os.IsNotExist(err) {
			return []InstalledTool{}, nil
		}
		return nil, err
	}

	var config InstalledConfig
	if err := json.Unmarshal(data, &config); err != nil {
		return nil, err
	}
	return config.Tools, nil
}

// saveInstalled 保存已安装工具配置
func (m *Manager) saveInstalled(tools []InstalledTool) error {
	data, err := json.MarshalIndent(InstalledConfig{Tools: tools}, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(m.installedFile, data, 0644)
}

// GetTool 获取工具定义
func (m *Manager) GetTool(ctx context.Context, name string) (*Tool, error) {
	tools, err := m.ListAvailable(ctx)
	if err != nil {
		return nil, err
	}

	nameLower := strings.ToLower(name)
	for _, t := range tools {
		if strings.ToLower(t.Name) == nameLower {
			return &t, nil
		}
	}
	return nil, fmt.Errorf("tool not found: %s", name)
}

// IsInstalled 检查工具是否已安装
func (m *Manager) IsInstalled(name string) bool {
	installed, err := m.ListInstalled()
	if err != nil {
		return false
	}

	nameLower := strings.ToLower(name)
	for _, t := range installed {
		if strings.ToLower(t.Name) == nameLower {
			return true
		}
	}
	return false
}

// GetInstalledPath 获取已安装工具的路径
func (m *Manager) GetInstalledPath(name string) string {
	installed, err := m.ListInstalled()
	if err != nil {
		return ""
	}

	nameLower := strings.ToLower(name)
	for _, t := range installed {
		if strings.ToLower(t.Name) == nameLower {
			return t.Path
		}
	}
	return ""
}

// Install 安装工具
func (m *Manager) Install(ctx context.Context, name string, archiver Archiver) error {
	tool, err := m.GetTool(ctx, name)
	if err != nil {
		return err
	}

	// 确保工具目录存在
	if err := os.MkdirAll(m.toolsDir, 0755); err != nil {
		return fmt.Errorf("create tools dir failed: %v", err)
	}

	var installPath string

	switch tool.Type {
	case TypeBinary:
		// 直接下载可执行文件
		fileName := filepath.Base(tool.MinIOKey)
		installPath = filepath.Join(m.toolsDir, fileName)
		fmt.Printf("Downloading %s...\n", tool.DisplayName)
		if err := m.minioClient.DownloadFile(ctx, tool.MinIOKey, installPath, true); err != nil {
			return fmt.Errorf("download failed: %v", err)
		}

	case TypeArchive:
		// 下载并解压
		tempFile := filepath.Join(m.toolsDir, filepath.Base(tool.MinIOKey))
		fmt.Printf("Downloading %s...\n", tool.DisplayName)
		if err := m.minioClient.DownloadFile(ctx, tool.MinIOKey, tempFile, true); err != nil {
			return fmt.Errorf("download failed: %v", err)
		}

		// 解压到工具目录下的子目录
		installPath = filepath.Join(m.toolsDir, tool.Name)
		fmt.Printf("Extracting to %s...\n", installPath)

		if archiver == nil {
			return fmt.Errorf("archiver not available, cannot extract")
		}

		result, err := archiver.Extract(tempFile, installPath, "")
		if err != nil {
			return fmt.Errorf("extract failed: %v", err)
		}
		if !result.Success {
			return fmt.Errorf("extract failed: %s", result.Error)
		}

		// 删除临时压缩包
		os.Remove(tempFile)

	default:
		return fmt.Errorf("unknown tool type: %s", tool.Type)
	}

	// 记录已安装
	installed, _ := m.ListInstalled()

	// 更新或添加
	found := false
	for i, t := range installed {
		if strings.ToLower(t.Name) == strings.ToLower(tool.Name) {
			installed[i] = InstalledTool{
				Name:      tool.Name,
				Version:   tool.Version,
				Path:      installPath,
				Installed: timeNow(),
			}
			found = true
			break
		}
	}
	if !found {
		installed = append(installed, InstalledTool{
			Name:      tool.Name,
			Version:   tool.Version,
			Path:      installPath,
			Installed: timeNow(),
		})
	}

	if err := m.saveInstalled(installed); err != nil {
		return fmt.Errorf("save installed config failed: %v", err)
	}

	fmt.Printf("%s installed successfully to %s\n", tool.DisplayName, installPath)
	return nil
}

// Remove 删除已安装的工具
func (m *Manager) Remove(name string) error {
	installed, err := m.ListInstalled()
	if err != nil {
		return err
	}

	nameLower := strings.ToLower(name)
	var newInstalled []InstalledTool
	var targetPath string

	for _, t := range installed {
		if strings.ToLower(t.Name) == nameLower {
			targetPath = t.Path
		} else {
			newInstalled = append(newInstalled, t)
		}
	}

	if targetPath == "" {
		return fmt.Errorf("tool not installed: %s", name)
	}

	// 删除文件/目录
	if err := os.RemoveAll(targetPath); err != nil {
		return fmt.Errorf("remove failed: %v", err)
	}

	// 更新已安装配置
	if err := m.saveInstalled(newInstalled); err != nil {
		return fmt.Errorf("save installed config failed: %v", err)
	}

	fmt.Printf("%s removed successfully\n", name)
	return nil
}

// Archiver 解压接口
type Archiver interface {
	Extract(archivePath, destDir, password string) (*ArchiveResult, error)
	IsToolAvailable() bool
}

// ArchiveResult 解压结果
type ArchiveResult struct {
	Success    bool
	Output     string
	Error      string
	ReturnCode int
}

// timeNow 获取当前时间字符串
func timeNow() string {
	return fmt.Sprintf("%s", time.Now().Format("2006-01-02 15:04:05"))
}
