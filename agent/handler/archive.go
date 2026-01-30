// Package handler 提供消息处理功能
package handler

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"remote-manager/agent/core"
	"remote-manager/pkg/archive"
)

// HandleExtract 处理解压命令
func HandleExtract(a *core.Agent, cmd string, parts []string) map[string]interface{} {
	if len(parts) < 2 {
		return map[string]interface{}{
			"stderr":     "Usage: extract <archive> [dest] [--password=xxx]\n",
			"returncode": 1,
		}
	}

	archivePath := a.ResolvePath(parts[1])
	destDir := ""
	password := ""

	for i := 2; i < len(parts); i++ {
		arg := parts[i]
		if strings.HasPrefix(arg, "--password=") {
			password = strings.TrimPrefix(arg, "--password=")
		} else if strings.HasPrefix(arg, "-p") {
			password = strings.TrimPrefix(arg, "-p")
		} else if !strings.HasPrefix(arg, "-") {
			destDir = a.ResolvePath(arg)
		}
	}

	if !a.Archiver.IsToolAvailable() {
		fmt.Println("  7za.exe not found. Attempting to auto-download...")
		res := InitArchiveTool(a)
		if rc, ok := res["returncode"].(int); !ok || rc != 0 {
			if stderr, ok := res["stderr"].(string); ok {
				return map[string]interface{}{
					"stderr":     fmt.Sprintf("Auto-download failed: %s", stderr),
					"returncode": 1,
				}
			}
			return res
		}
		fmt.Println("  Auto-download success.")
	}

	fmt.Printf("  Extracting: %s\n", archivePath)
	result, err := a.Archiver.Extract(archivePath, destDir, password)
	if err != nil {
		return map[string]interface{}{
			"stderr":     fmt.Sprintf("Extract failed: %v\n", err),
			"returncode": 1,
		}
	}

	if result.Success {
		output := result.Output
		if destDir != "" {
			output = fmt.Sprintf("Extracted to: %s\n%s", destDir, output)
		}
		return map[string]interface{}{
			"success":    true,
			"stdout":     output,
			"returncode": 0,
		}
	}
	return map[string]interface{}{
		"stderr":     result.Output + result.Error,
		"returncode": result.ReturnCode,
	}
}

// HandleCompress 处理压缩命令
func HandleCompress(a *core.Agent, cmd string, parts []string) map[string]interface{} {
	if len(parts) < 3 {
		return map[string]interface{}{
			"stderr":     "Usage: compress <src> <dest> [--format=zip] [--password=xxx] [--level=5]\n",
			"returncode": 1,
		}
	}

	srcPath := a.ResolvePath(parts[1])
	destPath := a.ResolvePath(parts[2])
	format := "zip"
	password := ""
	level := 5

	for i := 3; i < len(parts); i++ {
		arg := parts[i]
		if strings.HasPrefix(arg, "--format=") {
			format = strings.TrimPrefix(arg, "--format=")
		} else if strings.HasPrefix(arg, "-t") {
			format = strings.TrimPrefix(arg, "-t")
		} else if strings.HasPrefix(arg, "--password=") {
			password = strings.TrimPrefix(arg, "--password=")
		} else if strings.HasPrefix(arg, "-p") {
			password = strings.TrimPrefix(arg, "-p")
		} else if strings.HasPrefix(arg, "--level=") {
			fmt.Sscanf(strings.TrimPrefix(arg, "--level="), "%d", &level)
		} else if strings.HasPrefix(arg, "-mx") {
			fmt.Sscanf(strings.TrimPrefix(arg, "-mx"), "%d", &level)
		}
	}

	if !a.Archiver.IsToolAvailable() {
		fmt.Println("  7za.exe not found. Attempting to auto-download...")
		res := InitArchiveTool(a)
		if rc, ok := res["returncode"].(int); !ok || rc != 0 {
			if stderr, ok := res["stderr"].(string); ok {
				return map[string]interface{}{
					"stderr":     fmt.Sprintf("Auto-download failed: %s", stderr),
					"returncode": 1,
				}
			}
			return res
		}
		fmt.Println("  Auto-download success.")
	}

	fmt.Printf("  Compressing: %s -> %s\n", srcPath, destPath)
	result, err := a.Archiver.Compress(srcPath, destPath, format, password, level)
	if err != nil {
		return map[string]interface{}{
			"stderr":     fmt.Sprintf("Compress failed: %v\n", err),
			"returncode": 1,
		}
	}

	if result.Success {
		return map[string]interface{}{
			"success":    true,
			"stdout":     result.Output,
			"returncode": 0,
		}
	}
	return map[string]interface{}{
		"stderr":     result.Output + result.Error,
		"returncode": result.ReturnCode,
	}
}

// InitArchiveTool 初始化解压工具
func InitArchiveTool(a *core.Agent) map[string]interface{} {
	if a.Archiver.IsToolAvailable() {
		version, _ := a.Archiver.GetToolVersion()
		return map[string]interface{}{
			"success":    true,
			"stdout":     fmt.Sprintf("7za.exe already available.\nVersion: %s\nPath: %s\n", version, archive.GetToolPath()),
			"returncode": 0,
		}
	}

	// 向 CLI 请求工具下载地址
	fmt.Println("  Requesting 7za.exe download URL from CLI...")
	presignedURL, err := a.RequestResource("tool", "7za", 30*time.Second)
	if err != nil {
		return map[string]interface{}{
			"stderr":     fmt.Sprintf("Request download URL failed: %v\nPlease manually place 7za.exe in: %s\n", err, archive.GetToolDir()),
			"returncode": 1,
		}
	}

	// 下载工具
	fmt.Println("  Downloading 7za.exe...")
	toolPath := archive.GetToolPath()
	if err := downloadFile(presignedURL, toolPath); err != nil {
		return map[string]interface{}{
			"stderr":     fmt.Sprintf("Download failed: %v\n", err),
			"returncode": 1,
		}
	}

	version, _ := a.Archiver.GetToolVersion()
	return map[string]interface{}{
		"success":    true,
		"stdout":     fmt.Sprintf("7za.exe downloaded successfully.\nVersion: %s\nPath: %s\n", version, archive.GetToolPath()),
		"returncode": 0,
	}
}

// downloadFile 下载文件到本地
func downloadFile(url, destPath string) error {
	os.MkdirAll(filepath.Dir(destPath), 0755)

	resp, err := http.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	file, err := os.Create(destPath)
	if err != nil {
		return err
	}
	defer file.Close()

	_, err = io.Copy(file, resp.Body)
	return err
}

// CheckArchiveTool 检查解压工具状态
func CheckArchiveTool(a *core.Agent) map[string]interface{} {
	if !a.Archiver.IsToolAvailable() {
		return map[string]interface{}{
			"stderr":     fmt.Sprintf("7za.exe not found.\nExpected path: %s\nRun 'extract --init' to download.\n", archive.GetToolPath()),
			"returncode": 1,
		}
	}

	version, err := a.Archiver.GetToolVersion()
	if err != nil {
		return map[string]interface{}{
			"stderr":     fmt.Sprintf("Failed to get version: %v\n", err),
			"returncode": 1,
		}
	}

	return map[string]interface{}{
		"success":    true,
		"stdout":     fmt.Sprintf("7-Zip (7za) is available.\nVersion: %s\nPath: %s\nSupported formats: %v\n", version, archive.GetToolPath(), archive.GetSupportedFormats()),
		"returncode": 0,
	}
}
