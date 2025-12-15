// Package handler 提供消息处理功能
package handler

import (
	"context"
	"fmt"
	"strings"

	"remote-manager/agent/core"
	"remote-manager/pkg/archive"
	"remote-manager/pkg/tools"
)

// HandleToolsList 列出可用的部署工具
func HandleToolsList(a *core.Agent) map[string]interface{} {
	if err := a.InitMinIO(); err != nil {
		return map[string]interface{}{
			"stderr":     fmt.Sprintf("MinIO init failed: %v\n", err),
			"returncode": 1,
		}
	}

	mgr := tools.NewManager(tools.GetToolsDir(), a.MinioClient)
	ctx := context.Background()

	available, err := mgr.ListAvailable(ctx)
	if err != nil {
		return map[string]interface{}{
			"stderr":     fmt.Sprintf("Load tools config failed: %v\n", err),
			"returncode": 1,
		}
	}

	var sb strings.Builder
	sb.WriteString("Available Tools:\n")
	sb.WriteString("----------------\n")
	for _, t := range available {
		installed := ""
		if mgr.IsInstalled(t.Name) {
			installed = " [installed]"
		}
		sb.WriteString(fmt.Sprintf("  %-12s %s (v%s)%s\n", t.Name, t.Description, t.Version, installed))
	}
	sb.WriteString("\nUsage: tools install <name>\n")

	return map[string]interface{}{
		"success":    true,
		"stdout":     sb.String(),
		"returncode": 0,
	}
}

// HandleToolsStatus 显示已安装工具状态
func HandleToolsStatus(a *core.Agent) map[string]interface{} {
	mgr := tools.NewManager(tools.GetToolsDir(), nil)

	installed, err := mgr.ListInstalled()
	if err != nil {
		return map[string]interface{}{
			"stderr":     fmt.Sprintf("Load installed config failed: %v\n", err),
			"returncode": 1,
		}
	}

	if len(installed) == 0 {
		return map[string]interface{}{
			"success":    true,
			"stdout":     "No tools installed.\nRun 'tools list' to see available tools.\n",
			"returncode": 0,
		}
	}

	var sb strings.Builder
	sb.WriteString("Installed Tools:\n")
	sb.WriteString("----------------\n")
	for _, t := range installed {
		sb.WriteString(fmt.Sprintf("  %-12s v%-8s  %s\n", t.Name, t.Version, t.Path))
		sb.WriteString(fmt.Sprintf("               installed: %s\n", t.Installed))
	}

	return map[string]interface{}{
		"success":    true,
		"stdout":     sb.String(),
		"returncode": 0,
	}
}

// HandleToolsInstall 安装部署工具
func HandleToolsInstall(a *core.Agent, parts []string) map[string]interface{} {
	if len(parts) < 3 {
		return map[string]interface{}{
			"stderr":     "Usage: tools install <name>\n",
			"returncode": 1,
		}
	}

	toolName := parts[2]

	if err := a.InitMinIO(); err != nil {
		return map[string]interface{}{
			"stderr":     fmt.Sprintf("MinIO init failed: %v\n", err),
			"returncode": 1,
		}
	}

	mgr := tools.NewManager(tools.GetToolsDir(), a.MinioClient)
	ctx := context.Background()

	var archiver tools.Archiver
	if a.Archiver.IsToolAvailable() {
		archiver = &archiverAdapter{a.Archiver}
	}

	if err := mgr.Install(ctx, toolName, archiver); err != nil {
		return map[string]interface{}{
			"stderr":     fmt.Sprintf("Install failed: %v\n", err),
			"returncode": 1,
		}
	}

	return map[string]interface{}{
		"success":    true,
		"stdout":     fmt.Sprintf("%s installed successfully.\n", toolName),
		"returncode": 0,
	}
}

// HandleToolsRemove 删除已安装的工具
func HandleToolsRemove(a *core.Agent, parts []string) map[string]interface{} {
	if len(parts) < 3 {
		return map[string]interface{}{
			"stderr":     "Usage: tools remove <name>\n",
			"returncode": 1,
		}
	}

	toolName := parts[2]
	mgr := tools.NewManager(tools.GetToolsDir(), nil)

	if err := mgr.Remove(toolName); err != nil {
		return map[string]interface{}{
			"stderr":     fmt.Sprintf("Remove failed: %v\n", err),
			"returncode": 1,
		}
	}

	return map[string]interface{}{
		"success":    true,
		"stdout":     fmt.Sprintf("%s removed successfully.\n", toolName),
		"returncode": 0,
	}
}

// archiverAdapter 适配 archive.Archiver 到 tools.Archiver 接口
type archiverAdapter struct {
	archiver *archive.Archiver
}

func (a *archiverAdapter) Extract(archivePath, destDir, password string) (*tools.ArchiveResult, error) {
	result, err := a.archiver.Extract(archivePath, destDir, password)
	if err != nil {
		return nil, err
	}
	return &tools.ArchiveResult{
		Success:    result.Success,
		Output:     result.Output,
		Error:      result.Error,
		ReturnCode: result.ReturnCode,
	}, nil
}

func (a *archiverAdapter) IsToolAvailable() bool {
	return a.archiver.IsToolAvailable()
}
