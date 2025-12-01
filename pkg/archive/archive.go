// Package archive 提供压缩解压功能，集成 7-Zip 命令行工具
package archive

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/transform"
	"io"
)

// 7za.exe 在 MinIO 的存储路径
const (
	SevenZipMinIOKey = "tools/7za.exe"
	SevenZipExeName  = "7za.exe"
)

// Archiver 压缩解压工具管理器
type Archiver struct {
	toolPath string // 7za.exe 路径
}

// MinIODownloader MinIO 下载接口
type MinIODownloader interface {
	DownloadFile(ctx context.Context, objectKey, localPath string, showProgress bool) error
}

// NewArchiver 创建压缩解压工具实例
func NewArchiver() *Archiver {
	return &Archiver{}
}

// GetToolDir 获取工具目录
func GetToolDir() string {
	exeDir := getExeDir()
	return filepath.Join(exeDir, "tools")
}

// GetToolPath 获取 7za.exe 路径
func GetToolPath() string {
	return filepath.Join(GetToolDir(), SevenZipExeName)
}

// getExeDir 获取可执行文件所在目录
func getExeDir() string {
	exe, err := os.Executable()
	if err != nil {
		return "."
	}
	exe, _ = filepath.EvalSymlinks(exe)
	return filepath.Dir(exe)
}

// EnsureTool 确保解压工具可用
// 优先使用本地已有的 7za.exe，如果不存在则从 MinIO 下载
func (a *Archiver) EnsureTool(ctx context.Context, downloader MinIODownloader) error {
	toolPath := GetToolPath()
	
	// 检查本地是否已存在
	if _, err := os.Stat(toolPath); err == nil {
		a.toolPath = toolPath
		return nil
	}

	// 创建工具目录
	toolDir := GetToolDir()
	if err := os.MkdirAll(toolDir, 0755); err != nil {
		return fmt.Errorf("create tool dir failed: %v", err)
	}

	// 从 MinIO 下载
	if downloader != nil {
		fmt.Println("Downloading 7za.exe from MinIO...")
		if err := downloader.DownloadFile(ctx, SevenZipMinIOKey, toolPath, true); err != nil {
			return fmt.Errorf("download 7za.exe failed: %v (please manually place 7za.exe in %s)", err, toolDir)
		}
		fmt.Println("7za.exe downloaded successfully")
	} else {
		return fmt.Errorf("7za.exe not found, please place it in %s", toolDir)
	}

	a.toolPath = toolPath
	return nil
}

// SetToolPath 手动设置工具路径
func (a *Archiver) SetToolPath(path string) error {
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("tool not found: %s", path)
	}
	a.toolPath = path
	return nil
}

// IsToolAvailable 检查工具是否可用
func (a *Archiver) IsToolAvailable() bool {
	if a.toolPath == "" {
		a.toolPath = GetToolPath()
	}
	_, err := os.Stat(a.toolPath)
	return err == nil
}

// GetToolVersion 获取工具版本信息
func (a *Archiver) GetToolVersion() (string, error) {
	if !a.IsToolAvailable() {
		return "", fmt.Errorf("7za.exe not available")
	}
	
	cmd := exec.Command(a.toolPath)
	output, _ := cmd.Output()
	lines := strings.Split(string(output), "\n")
	if len(lines) > 1 {
		return strings.TrimSpace(lines[1]), nil
	}
	return "unknown", nil
}

// Extract 解压文件
// archivePath: 压缩包路径
// destDir: 目标目录（为空则解压到压缩包所在目录）
// password: 密码（可选）
func (a *Archiver) Extract(archivePath, destDir, password string) (*Result, error) {
	if !a.IsToolAvailable() {
		return nil, fmt.Errorf("7za.exe not available, please run 'extract --init' first")
	}

	// 检查压缩包是否存在
	if _, err := os.Stat(archivePath); err != nil {
		return nil, fmt.Errorf("archive not found: %s", archivePath)
	}

	// 默认解压到压缩包所在目录
	if destDir == "" {
		destDir = filepath.Dir(archivePath)
	}

	// 创建目标目录
	if err := os.MkdirAll(destDir, 0755); err != nil {
		return nil, fmt.Errorf("create dest dir failed: %v", err)
	}

	// 构建命令参数
	// x = 解压并保持目录结构
	// -y = 自动确认所有问题
	// -o = 输出目录
	args := []string{"x", archivePath, "-o" + destDir, "-y"}
	if password != "" {
		args = append(args, "-p"+password)
	}

	return a.runCommand(args, 300) // 5分钟超时
}

// Compress 压缩文件/目录
// srcPath: 源文件或目录
// archivePath: 目标压缩包路径
// format: 压缩格式 (zip, 7z, tar, gzip)
// password: 密码（可选）
// level: 压缩级别 0-9 (0=存储, 9=最高压缩)
func (a *Archiver) Compress(srcPath, archivePath, format, password string, level int) (*Result, error) {
	if !a.IsToolAvailable() {
		return nil, fmt.Errorf("7za.exe not available, please run 'compress --init' first")
	}

	// 检查源文件是否存在
	if _, err := os.Stat(srcPath); err != nil {
		return nil, fmt.Errorf("source not found: %s", srcPath)
	}

	// 默认格式
	if format == "" {
		format = "zip"
	}

	// 自动添加扩展名
	if !strings.HasSuffix(strings.ToLower(archivePath), "."+format) {
		archivePath = archivePath + "." + format
	}

	// 压缩级别验证
	if level < 0 {
		level = 0
	}
	if level > 9 {
		level = 9
	}

	// 构建命令参数
	// a = 添加到压缩包
	// -t = 压缩格式
	// -mx = 压缩级别
	args := []string{"a", "-t" + format, fmt.Sprintf("-mx%d", level), archivePath, srcPath, "-y"}
	if password != "" {
		args = append(args, "-p"+password)
	}

	return a.runCommand(args, 600) // 10分钟超时
}

// List 列出压缩包内容
func (a *Archiver) List(archivePath, password string) (*Result, error) {
	if !a.IsToolAvailable() {
		return nil, fmt.Errorf("7za.exe not available")
	}

	args := []string{"l", archivePath}
	if password != "" {
		args = append(args, "-p"+password)
	}

	return a.runCommand(args, 60)
}

// Test 测试压缩包完整性
func (a *Archiver) Test(archivePath, password string) (*Result, error) {
	if !a.IsToolAvailable() {
		return nil, fmt.Errorf("7za.exe not available")
	}

	args := []string{"t", archivePath}
	if password != "" {
		args = append(args, "-p"+password)
	}

	return a.runCommand(args, 300)
}

// Result 命令执行结果
type Result struct {
	Success    bool
	Output     string
	Error      string
	ReturnCode int
}

// runCommand 执行 7za 命令
func (a *Archiver) runCommand(args []string, timeoutSec int) (*Result, error) {
	cmd := exec.Command(a.toolPath, args...)
	
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	done := make(chan error, 1)
	go func() {
		done <- cmd.Run()
	}()

	select {
	case err := <-done:
		result := &Result{
			Success:    err == nil,
			Output:     convertToUTF8(stdout.Bytes()),
			Error:      convertToUTF8(stderr.Bytes()),
			ReturnCode: 0,
		}
		if err != nil {
			if exitErr, ok := err.(*exec.ExitError); ok {
				result.ReturnCode = exitErr.ExitCode()
			}
		}
		return result, nil
	case <-time.After(time.Duration(timeoutSec) * time.Second):
		cmd.Process.Kill()
		return nil, fmt.Errorf("command timed out after %d seconds", timeoutSec)
	}
}

// convertToUTF8 将输出转换为 UTF-8（处理 Windows GBK 编码）
func convertToUTF8(data []byte) string {
	if runtime.GOOS == "windows" {
		reader := transform.NewReader(bytes.NewReader(data), simplifiedchinese.GBK.NewDecoder())
		result, err := io.ReadAll(reader)
		if err == nil {
			return string(result)
		}
	}
	return string(data)
}

// GetSupportedFormats 获取支持的压缩格式
func GetSupportedFormats() []string {
	return []string{"zip", "7z", "tar", "gzip", "bzip2", "xz"}
}
