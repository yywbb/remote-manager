// Remote Agent
// 远程命令代理，接收并执行来自中转服务器的命令

package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/gorilla/websocket"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/transform"

	"remote-manager/pkg/archive"
	"remote-manager/pkg/command"
	"remote-manager/pkg/config"
	"remote-manager/pkg/crypto"
	minioutil "remote-manager/pkg/minio"
	"remote-manager/pkg/protocol"
	"remote-manager/pkg/proxy"
	"remote-manager/pkg/tools"
)

// 使用公共协议定义
type Message = protocol.Message

// RuntimeConfig 运行时配置
type RuntimeConfig struct {
	ServerURL    string
	APIKey       string
	ClientKey    string
	AgentID      string
	ReconnectSec int
}

// ChunkInfo 分片信息
type ChunkInfo struct {
	TotalChunks int
	TotalSize   int64
	Filename    string
	DestPath    string
	Chunks      map[int][]byte
	ReceivedAt  time.Time
}

// Agent WebSocket 代理
type Agent struct {
	config       *RuntimeConfig
	conn         *websocket.Conn
	connMu       sync.Mutex
	cwd          string
	chunks       map[string]*ChunkInfo // 分片缓存 key=transferID
	chunksMu     sync.Mutex
	minioClient  *minioutil.Client
	minioCfg     config.MinIOConfig
	archiver     *archive.Archiver             // 压缩解压工具
	proxyMgr     *proxy.Manager                // 代理连接管理器
	proxyTargets map[string]*proxy.ProxyTarget // 配置的代理目标
	cmdHandler   *command.Handler              // 跨平台命令处理器
}

// NewAgent 创建代理实例
func NewAgent(cfg *RuntimeConfig, minioCfg config.MinIOConfig, proxyTargets map[string]*proxy.ProxyTarget) *Agent {
	hostname, _ := os.Hostname()
	cwd, _ := os.Getwd()
	return &Agent{
		config:       cfg,
		cwd:          cwd,
		chunks:       make(map[string]*ChunkInfo),
		minioCfg:     minioCfg,
		archiver:     archive.NewArchiver(),
		proxyMgr:     proxy.NewManager(cfg.AgentID, hostname),
		proxyTargets: proxyTargets,
		cmdHandler:   command.NewHandler(cwd),
	}
}

// initMinIO 初始化 MinIO 客户端
func (a *Agent) initMinIO() error {
	if a.minioClient != nil {
		return nil
	}
	client, err := minioutil.NewClient(a.minioCfg)
	if err != nil {
		return err
	}
	a.minioClient = client
	return nil
}

// downloadFromMinIO 从 MinIO 下载文件
func (a *Agent) downloadFromMinIO(msg *Message) map[string]interface{} {
	objectKey := msg.MinioKey
	destPath := msg.DestPath

	if destPath == "" {
		destPath = msg.Filename
	}
	destPath = a.resolvePath(destPath)

	// 初始化 MinIO 客户端
	if err := a.initMinIO(); err != nil {
		return map[string]interface{}{"error": err.Error(), "returncode": 1}
	}

	// 如果目标是目录，使用原文件名
	if info, err := os.Stat(destPath); err == nil && info.IsDir() {
		destPath = filepath.Join(destPath, msg.Filename)
	}

	// 从 MinIO 下载（带进度）
	ctx := context.Background()
	fmt.Printf("  Downloading: %s\n", objectKey)

	err := a.minioClient.DownloadFile(ctx, objectKey, destPath, true)
	if err != nil {
		return map[string]interface{}{"error": fmt.Sprintf("MinIO download failed: %v", err), "returncode": 1}
	}

	// 获取文件大小
	fileInfo, _ := os.Stat(destPath)
	size := int64(0)
	if fileInfo != nil {
		size = fileInfo.Size()
	}

	fmt.Printf("  Saved: %s (%.2f MB)\n", destPath, float64(size)/1024/1024)
	return map[string]interface{}{
		"success":    true,
		"stdout":     fmt.Sprintf("Saved: %s (%.2f MB)\n", destPath, float64(size)/1024/1024),
		"returncode": 0,
	}
}

// uploadToMinIO 上传文件到 MinIO
func (a *Agent) uploadToMinIO(msg *Message) map[string]interface{} {
	objectKey := msg.MinioKey
	srcPath := msg.Cmd // 源文件路径

	srcPath = a.resolvePath(srcPath)

	// 检查文件是否存在
	fileInfo, err := os.Stat(srcPath)
	if err != nil {
		return map[string]interface{}{"error": fmt.Sprintf("File not found: %v", err), "returncode": 1}
	}

	// 初始化 MinIO 客户端
	if err := a.initMinIO(); err != nil {
		return map[string]interface{}{"error": err.Error(), "returncode": 1}
	}

	// 上传到 MinIO（带进度）
	ctx := context.Background()
	fmt.Printf("  Uploading: %s (%.2f MB)\n", srcPath, float64(fileInfo.Size())/1024/1024)

	err = a.minioClient.UploadFile(ctx, srcPath, objectKey, true)
	if err != nil {
		return map[string]interface{}{"error": fmt.Sprintf("MinIO upload failed: %v", err), "returncode": 1}
	}

	fmt.Printf("  Uploaded: %s\n", objectKey)
	return map[string]interface{}{
		"success":    true,
		"stdout":     fmt.Sprintf("Uploaded: %s (%.2f MB)\n", filepath.Base(srcPath), float64(fileInfo.Size())/1024/1024),
		"returncode": 0,
	}
}

// updateAgent 更新 Agent 自身
func (a *Agent) updateAgent(msg *Message) map[string]interface{} {
	objectKey := msg.MinioKey

	// 初始化 MinIO 客户端
	if err := a.initMinIO(); err != nil {
		return map[string]interface{}{"error": err.Error(), "returncode": 1}
	}

	// 获取当前可执行文件路径
	exePath, err := os.Executable()
	if err != nil {
		return map[string]interface{}{"error": fmt.Sprintf("Get executable path failed: %v", err), "returncode": 1}
	}
	exePath, _ = filepath.EvalSymlinks(exePath)

	// 下载新版本到临时文件
	newPath := exePath + ".new"
	backupPath := exePath + ".bak"

	ctx := context.Background()
	fmt.Printf("  Downloading update: %s\n", objectKey)

	err = a.minioClient.DownloadFile(ctx, objectKey, newPath, true)
	if err != nil {
		return map[string]interface{}{"error": fmt.Sprintf("Download update failed: %v", err), "returncode": 1}
	}

	// 设置可执行权限 (Linux/Mac)
	os.Chmod(newPath, 0755)

	// 备份当前版本
	os.Remove(backupPath)
	if err := os.Rename(exePath, backupPath); err != nil {
		os.Remove(newPath)
		return map[string]interface{}{"error": fmt.Sprintf("Backup current version failed: %v", err), "returncode": 1}
	}

	// 替换为新版本
	if err := os.Rename(newPath, exePath); err != nil {
		// 恢复备份
		os.Rename(backupPath, exePath)
		return map[string]interface{}{"error": fmt.Sprintf("Replace with new version failed: %v", err), "returncode": 1}
	}

	fmt.Println("  Update downloaded, restarting...")

	// 启动新版本（使用相同参数）
	cmd := exec.Command(exePath)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Start()

	// 返回成功消息后退出当前进程
	go func() {
		time.Sleep(500 * time.Millisecond)
		os.Exit(0)
	}()

	return map[string]interface{}{
		"success":    true,
		"stdout":     "Update successful, agent restarting...\n",
		"returncode": 0,
	}
}

// writeJSON 安全写入 JSON 消息
func (a *Agent) writeJSON(msg interface{}) error {
	a.connMu.Lock()
	defer a.connMu.Unlock()
	if a.conn == nil {
		return fmt.Errorf("connection closed")
	}
	// 设置写入超时，避免阻塞
	a.conn.SetWriteDeadline(time.Now().Add(30 * time.Second))
	err := a.conn.WriteJSON(msg)
	a.conn.SetWriteDeadline(time.Time{}) // 清除超时
	return err
}

// gbkToUtf8 GBK 编码转 UTF-8
func gbkToUtf8(s []byte) string {
	reader := transform.NewReader(bytes.NewReader(s), simplifiedchinese.GBK.NewDecoder())
	d, _ := io.ReadAll(reader)
	return string(d)
}

// executeCommand 执行系统命令（跨平台）
func (a *Agent) executeCommand(cmd string, cwd string, timeout int) map[string]interface{} {
	workDir := cwd
	if workDir == "" {
		workDir = a.cwd
	}

	// 根据操作系统选择 shell
	var c *exec.Cmd
	if runtime.GOOS == "windows" {
		c = exec.Command("cmd", "/c", cmd)
	} else {
		// Linux/Mac 使用 bash 或 sh
		c = exec.Command("/bin/sh", "-c", cmd)
	}

	if workDir != "" {
		c.Dir = workDir
	}
	if timeout <= 0 {
		timeout = 60
	}
	var stdout, stderr bytes.Buffer
	c.Stdout = &stdout
	c.Stderr = &stderr

	done := make(chan error, 1)
	go func() { done <- c.Run() }()

	select {
	case err := <-done:
		// Windows 使用 GBK 转 UTF-8，Linux 直接使用 UTF-8
		stdoutStr := stdout.String()
		stderrStr := stderr.String()
		if runtime.GOOS == "windows" {
			stdoutStr = gbkToUtf8(stdout.Bytes())
			stderrStr = gbkToUtf8(stderr.Bytes())
		}

		result := map[string]interface{}{
			"success":    err == nil,
			"stdout":     stdoutStr,
			"stderr":     stderrStr,
			"returncode": 0,
		}
		if err != nil {
			if exitErr, ok := err.(*exec.ExitError); ok {
				result["returncode"] = exitErr.ExitCode()
			} else {
				result["error"] = err.Error()
			}
		}
		return result
	case <-time.After(time.Duration(timeout) * time.Second):
		c.Process.Kill()
		return map[string]interface{}{"error": fmt.Sprintf("Command timed out after %ds", timeout)}
	}
}

// resolvePath 解析相对路径为绝对路径
func (a *Agent) resolvePath(path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	if a.cwd != "" {
		return filepath.Join(a.cwd, path)
	}
	return path
}

// handleCommand 处理命令消息
func (a *Agent) handleCommand(msg *Message) map[string]interface{} {
	cmd := msg.Cmd
	cmdLower := strings.ToLower(cmd)
	parts := strings.Fields(cmd)

	switch {
	// CD 命令需要特殊处理（更新工作目录）
	case strings.HasPrefix(cmdLower, "cd "):
		path := strings.TrimSpace(cmd[3:])
		newPath := a.cmdHandler.ResolvePath(path)
		info, err := os.Stat(newPath)
		if err != nil || !info.IsDir() {
			return map[string]interface{}{"stderr": fmt.Sprintf("Directory not found: %s\n", path), "returncode": 1}
		}
		a.cwd = newPath
		a.cmdHandler.SetCwd(newPath)
		return map[string]interface{}{"success": true, "stdout": a.cwd + "\n", "returncode": 0}

	// 内置命令使用跨平台处理器
	case command.IsBuiltinCommand(cmd):
		result := a.cmdHandler.Execute(cmd)
		return map[string]interface{}{
			"success":    result.Success,
			"stdout":     result.Stdout,
			"stderr":     result.Stderr,
			"returncode": result.ReturnCode,
		}

	case strings.HasPrefix(cmdLower, "__receive_file__ "):
		if len(parts) >= 3 {
			return a.receiveFile(parts[1], parts[2])
		}
		return map[string]interface{}{"stderr": "Invalid params\n", "returncode": 1}

	case strings.HasPrefix(cmdLower, "__send_file__ "):
		if len(parts) >= 3 {
			return a.sendFile(parts[1], parts[2])
		}
		return map[string]interface{}{"stderr": "Invalid params\n", "returncode": 1}

	// 解压命令: extract <archive> [dest] [--password=xxx]
	case strings.HasPrefix(cmdLower, "extract "):
		return a.handleExtract(cmd, parts)

	// 压缩命令: compress <src> <dest> [--format=zip] [--password=xxx] [--level=5]
	case strings.HasPrefix(cmdLower, "compress "):
		return a.handleCompress(cmd, parts)

	// 初始化解压工具
	case cmdLower == "extract --init" || cmdLower == "compress --init" || cmdLower == "7z --init":
		return a.initArchiveTool()

	// 检查解压工具状态
	case cmdLower == "7z --version" || cmdLower == "7z -v":
		return a.checkArchiveTool()

	// 部署工具管理命令
	case cmdLower == "tools list" || cmdLower == "tools":
		return a.handleToolsList()
	case cmdLower == "tools status":
		return a.handleToolsStatus()
	case strings.HasPrefix(cmdLower, "tools install "):
		return a.handleToolsInstall(parts)
	case strings.HasPrefix(cmdLower, "tools remove "):
		return a.handleToolsRemove(parts)

	// 读取文件并返回 base64 编码（用于代理下载）
	case strings.HasPrefix(cmdLower, "base64_file "):
		filePath := strings.TrimSpace(cmd[12:])
		filePath = a.resolvePath(filePath)
		data, err := os.ReadFile(filePath)
		if err != nil {
			return map[string]interface{}{
				"stderr":     fmt.Sprintf("Read file failed: %v\n", err),
				"returncode": 1,
			}
		}
		// 检查文件大小限制 (100MB)
		if len(data) > 100*1024*1024 {
			return map[string]interface{}{
				"stderr":     "File too large for proxy transfer (max 100MB)\n",
				"returncode": 1,
			}
		}
		return map[string]interface{}{
			"success":    true,
			"stdout":     base64.StdEncoding.EncodeToString(data),
			"returncode": 0,
		}

	default:
		return a.executeCommand(cmd, msg.Cwd, msg.Timeout)
	}
}

// receiveFile 接收文件（通过 HTTP）
func (a *Agent) receiveFile(transferID, destPath string) map[string]interface{} {
	destPath = a.resolvePath(destPath)
	url := fmt.Sprintf("%s/api/remote/file/download/%s", a.config.ServerURL, transferID)
	req, _ := http.NewRequest("GET", url, nil)
	if a.config.APIKey != "" {
		req.Header.Set("X-API-Key", a.config.APIKey)
	}
	if a.config.ClientKey != "" {
		req.Header.Set("X-Client-Key", a.config.ClientKey)
	}
	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return map[string]interface{}{"stderr": fmt.Sprintf("Download failed: %v\n", err), "returncode": 1}
	}
	defer resp.Body.Close()

	var result struct {
		Success  bool   `json:"success"`
		Data     string `json:"data"`
		Filename string `json:"filename"`
		Error    string `json:"error"`
	}
	json.NewDecoder(resp.Body).Decode(&result)
	if result.Error != "" {
		return map[string]interface{}{"stderr": result.Error + "\n", "returncode": 1}
	}
	data, err := base64.StdEncoding.DecodeString(result.Data)
	if err != nil {
		return map[string]interface{}{"stderr": fmt.Sprintf("Decode failed: %v\n", err), "returncode": 1}
	}
	if info, err := os.Stat(destPath); err == nil && info.IsDir() {
		destPath = filepath.Join(destPath, result.Filename)
	}
	os.MkdirAll(filepath.Dir(destPath), 0755)
	if err := os.WriteFile(destPath, data, 0644); err != nil {
		return map[string]interface{}{"stderr": fmt.Sprintf("Write failed: %v\n", err), "returncode": 1}
	}
	return map[string]interface{}{"success": true, "stdout": fmt.Sprintf("Saved: %s (%d bytes)\n", destPath, len(data)), "returncode": 0}
}

// saveFile 保存从 CLI 直接发送的文件
func (a *Agent) saveFile(msg *Message) map[string]interface{} {
	destPath := msg.Cmd // 目标路径存储在 Cmd 字段
	if destPath == "" {
		destPath = msg.Filename
	}
	destPath = a.resolvePath(destPath)

	// 解码 base64 数据
	data, err := base64.StdEncoding.DecodeString(msg.Data)
	if err != nil {
		return map[string]interface{}{"error": fmt.Sprintf("Decode failed: %v", err), "returncode": 1}
	}

	// 如果目标是目录，使用原文件名
	if info, err := os.Stat(destPath); err == nil && info.IsDir() {
		destPath = filepath.Join(destPath, msg.Filename)
	}

	// 创建父目录
	os.MkdirAll(filepath.Dir(destPath), 0755)

	// 写入文件
	if err := os.WriteFile(destPath, data, 0644); err != nil {
		return map[string]interface{}{"error": fmt.Sprintf("Write failed: %v", err), "returncode": 1}
	}

	fmt.Printf("  Saved: %s (%d bytes)\n", destPath, len(data))
	return map[string]interface{}{
		"success":    true,
		"stdout":     fmt.Sprintf("Saved: %s (%d bytes)\n", destPath, len(data)),
		"returncode": 0,
	}
}

// saveChunk 保存分片并在完成后组装文件
func (a *Agent) saveChunk(msg *Message) (map[string]interface{}, bool) {
	transferID := msg.TransferID
	chunkIndex := msg.ChunkIndex
	totalChunks := msg.TotalChunks

	// 解码分片数据
	chunkData, err := base64.StdEncoding.DecodeString(msg.Data)
	if err != nil {
		return map[string]interface{}{"error": fmt.Sprintf("Decode chunk failed: %v", err)}, false
	}

	a.chunksMu.Lock()
	defer a.chunksMu.Unlock()

	// 初始化分片信息
	if _, exists := a.chunks[transferID]; !exists {
		a.chunks[transferID] = &ChunkInfo{
			TotalChunks: totalChunks,
			TotalSize:   msg.TotalSize,
			Filename:    msg.Filename,
			DestPath:    msg.Cmd,
			Chunks:      make(map[int][]byte),
			ReceivedAt:  time.Now(),
		}
	}
	info := a.chunks[transferID]

	// 保存分片
	info.Chunks[chunkIndex] = chunkData
	fmt.Printf("  Chunk %d/%d received (%d bytes)\n", chunkIndex+1, totalChunks, len(chunkData))

	// 检查是否所有分片都已接收
	if len(info.Chunks) < totalChunks {
		return map[string]interface{}{
			"success":     true,
			"chunk_index": chunkIndex,
			"received":    len(info.Chunks),
			"total":       totalChunks,
		}, false
	}

	// 所有分片已接收，组装文件
	fmt.Printf("  All chunks received, assembling file...\n")
	var fullData []byte
	for i := 0; i < totalChunks; i++ {
		chunk, ok := info.Chunks[i]
		if !ok {
			delete(a.chunks, transferID)
			return map[string]interface{}{"error": fmt.Sprintf("Missing chunk %d", i)}, false
		}
		fullData = append(fullData, chunk...)
	}

	// 确定目标路径
	destPath := info.DestPath
	if destPath == "" {
		destPath = info.Filename
	}
	destPath = a.resolvePath(destPath)

	// 如果目标是目录，使用原文件名
	if stat, err := os.Stat(destPath); err == nil && stat.IsDir() {
		destPath = filepath.Join(destPath, info.Filename)
	}

	// 创建父目录
	os.MkdirAll(filepath.Dir(destPath), 0755)

	// 写入文件
	if err := os.WriteFile(destPath, fullData, 0644); err != nil {
		delete(a.chunks, transferID)
		return map[string]interface{}{"error": fmt.Sprintf("Write failed: %v", err)}, false
	}

	// 清理分片缓存
	delete(a.chunks, transferID)

	fmt.Printf("  Saved: %s (%d bytes)\n", destPath, len(fullData))
	return map[string]interface{}{
		"success":    true,
		"stdout":     fmt.Sprintf("Saved: %s (%d bytes)\n", destPath, len(fullData)),
		"returncode": 0,
	}, true
}

// sendFile 发送文件（通过 WebSocket）
func (a *Agent) sendFile(srcPath, transferID string) map[string]interface{} {
	srcPath = a.resolvePath(srcPath)
	data, err := os.ReadFile(srcPath)
	if err != nil {
		return map[string]interface{}{"stderr": fmt.Sprintf("Read failed: %v\n", err), "returncode": 1}
	}
	msg := Message{
		Type:       "file_upload",
		TransferID: transferID,
		Filename:   filepath.Base(srcPath),
		Data:       base64.StdEncoding.EncodeToString(data),
	}
	if err := a.conn.WriteJSON(msg); err != nil {
		return map[string]interface{}{"stderr": fmt.Sprintf("Upload failed: %v\n", err), "returncode": 1}
	}
	return map[string]interface{}{"success": true, "stdout": fmt.Sprintf("Uploaded: %s (%d bytes)\n", srcPath, len(data)), "returncode": 0}
}

// handleExtract 处理解压命令
// 格式: extract <archive> [dest] [--password=xxx]
func (a *Agent) handleExtract(cmd string, parts []string) map[string]interface{} {
	if len(parts) < 2 {
		return map[string]interface{}{
			"stderr":     "Usage: extract <archive> [dest] [--password=xxx]\n",
			"returncode": 1,
		}
	}

	archivePath := a.resolvePath(parts[1])
	destDir := ""
	password := ""

	// 解析参数
	for i := 2; i < len(parts); i++ {
		arg := parts[i]
		if strings.HasPrefix(arg, "--password=") {
			password = strings.TrimPrefix(arg, "--password=")
		} else if strings.HasPrefix(arg, "-p") {
			password = strings.TrimPrefix(arg, "-p")
		} else if !strings.HasPrefix(arg, "-") {
			destDir = a.resolvePath(arg)
		}
	}

	// 检查工具是否可用
	if !a.archiver.IsToolAvailable() {
		return map[string]interface{}{
			"stderr":     "7za.exe not found. Run 'extract --init' to download it.\n",
			"returncode": 1,
		}
	}

	fmt.Printf("  Extracting: %s\n", archivePath)
	result, err := a.archiver.Extract(archivePath, destDir, password)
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

// handleCompress 处理压缩命令
// 格式: compress <src> <dest> [--format=zip] [--password=xxx] [--level=5]
func (a *Agent) handleCompress(cmd string, parts []string) map[string]interface{} {
	if len(parts) < 3 {
		return map[string]interface{}{
			"stderr":     "Usage: compress <src> <dest> [--format=zip] [--password=xxx] [--level=5]\n",
			"returncode": 1,
		}
	}

	srcPath := a.resolvePath(parts[1])
	destPath := a.resolvePath(parts[2])
	format := "zip"
	password := ""
	level := 5

	// 解析参数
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

	// 检查工具是否可用
	if !a.archiver.IsToolAvailable() {
		return map[string]interface{}{
			"stderr":     "7za.exe not found. Run 'compress --init' to download it.\n",
			"returncode": 1,
		}
	}

	fmt.Printf("  Compressing: %s -> %s\n", srcPath, destPath)
	result, err := a.archiver.Compress(srcPath, destPath, format, password, level)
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

// initArchiveTool 初始化解压工具（从 MinIO 下载 7za.exe）
func (a *Agent) initArchiveTool() map[string]interface{} {
	// 先检查本地是否已存在
	if a.archiver.IsToolAvailable() {
		version, _ := a.archiver.GetToolVersion()
		return map[string]interface{}{
			"success":    true,
			"stdout":     fmt.Sprintf("7za.exe already available.\nVersion: %s\nPath: %s\n", version, archive.GetToolPath()),
			"returncode": 0,
		}
	}

	// 初始化 MinIO 客户端
	if err := a.initMinIO(); err != nil {
		return map[string]interface{}{
			"stderr":     fmt.Sprintf("MinIO init failed: %v\nPlease manually place 7za.exe in: %s\n", err, archive.GetToolDir()),
			"returncode": 1,
		}
	}

	// 从 MinIO 下载
	ctx := context.Background()
	if err := a.archiver.EnsureTool(ctx, a.minioClient); err != nil {
		return map[string]interface{}{
			"stderr":     fmt.Sprintf("Download 7za.exe failed: %v\n", err),
			"returncode": 1,
		}
	}

	version, _ := a.archiver.GetToolVersion()
	return map[string]interface{}{
		"success":    true,
		"stdout":     fmt.Sprintf("7za.exe downloaded successfully.\nVersion: %s\nPath: %s\n", version, archive.GetToolPath()),
		"returncode": 0,
	}
}

// handleToolsList 列出可用的部署工具
func (a *Agent) handleToolsList() map[string]interface{} {
	if err := a.initMinIO(); err != nil {
		return map[string]interface{}{
			"stderr":     fmt.Sprintf("MinIO init failed: %v\n", err),
			"returncode": 1,
		}
	}

	mgr := tools.NewManager(tools.GetToolsDir(), a.minioClient)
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

// handleToolsStatus 显示已安装工具状态
func (a *Agent) handleToolsStatus() map[string]interface{} {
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

// handleToolsInstall 安装部署工具
func (a *Agent) handleToolsInstall(parts []string) map[string]interface{} {
	if len(parts) < 3 {
		return map[string]interface{}{
			"stderr":     "Usage: tools install <name>\n",
			"returncode": 1,
		}
	}

	toolName := parts[2]

	if err := a.initMinIO(); err != nil {
		return map[string]interface{}{
			"stderr":     fmt.Sprintf("MinIO init failed: %v\n", err),
			"returncode": 1,
		}
	}

	mgr := tools.NewManager(tools.GetToolsDir(), a.minioClient)
	ctx := context.Background()

	// 创建适配器来使用 archive.Archiver
	var archiver tools.Archiver
	if a.archiver.IsToolAvailable() {
		archiver = &archiverAdapter{a.archiver}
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

// handleToolsRemove 删除已安装的工具
func (a *Agent) handleToolsRemove(parts []string) map[string]interface{} {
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

// handleProxyExec 处理代理执行请求，转发命令到另一个 Relay 服务器的 Agent
func (a *Agent) handleProxyExec(msg *Message) map[string]interface{} {
	proxyServer := msg.ProxyServer
	proxyTarget := msg.ProxyTarget
	proxyKey := msg.ProxyKey

	if proxyServer == "" {
		// 尝试从配置中获取
		if target, ok := a.proxyTargets[proxyTarget]; ok {
			proxyServer = target.Server
			if proxyKey == "" {
				proxyKey = target.APIKey
				if proxyKey == "" {
					proxyKey = target.ClientKey
				}
			}
		}
	}

	if proxyServer == "" {
		return map[string]interface{}{
			"error":      fmt.Sprintf("Proxy target '%s' not configured", proxyTarget),
			"returncode": 1,
		}
	}

	// 创建代理目标配置
	target := &proxy.ProxyTarget{
		ID:        proxyTarget,
		Server:    proxyServer,
		APIKey:    proxyKey,
		ClientKey: a.config.ClientKey, // 使用本机密钥
	}

	// 获取或创建代理连接
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	client, err := a.proxyMgr.GetOrConnect(ctx, target)
	if err != nil {
		return map[string]interface{}{
			"error":      fmt.Sprintf("Connect to proxy server failed: %v", err),
			"returncode": 1,
		}
	}

	// 执行远程命令
	result, err := client.Execute(ctx, proxyTarget, msg.CmdID, msg.Cmd, msg.Cwd, msg.Timeout)
	if err != nil {
		return map[string]interface{}{
			"error":      fmt.Sprintf("Proxy execute failed: %v", err),
			"returncode": 1,
		}
	}

	if result.Error != "" {
		return map[string]interface{}{
			"error":      result.Error,
			"returncode": 1,
		}
	}

	return result.Result
}

// listProxyTargets 列出配置的代理目标
func (a *Agent) listProxyTargets() string {
	if len(a.proxyTargets) == 0 {
		return "No proxy targets configured.\n"
	}

	var sb strings.Builder
	sb.WriteString("Configured proxy targets:\n")
	for id, target := range a.proxyTargets {
		sb.WriteString(fmt.Sprintf("  - %s: %s\n", id, target.Server))
	}
	return sb.String()
}

// handleProxyUpload 处理代理上传：从 MinIO 下载文件，然后转发给内网 Agent
func (a *Agent) handleProxyUpload(msg *Message) map[string]interface{} {
	proxyServer := msg.ProxyServer
	proxyTarget := msg.ProxyTarget
	proxyKey := msg.ProxyKey

	// 尝试从配置中获取
	if proxyServer == "" {
		if target, ok := a.proxyTargets[proxyTarget]; ok {
			proxyServer = target.Server
			if proxyKey == "" {
				proxyKey = target.APIKey
			}
		}
	}

	if proxyServer == "" {
		return map[string]interface{}{
			"error": fmt.Sprintf("Proxy target '%s' not configured", proxyTarget),
		}
	}

	// 1. 从 MinIO 下载文件到临时目录
	minioClient, err := minioutil.NewClient(a.minioCfg)
	if err != nil {
		return map[string]interface{}{
			"error": fmt.Sprintf("Init MinIO client failed: %v", err),
		}
	}

	tempDir := os.TempDir()
	tempFile := filepath.Join(tempDir, fmt.Sprintf("proxy_%s_%s", msg.TransferID, msg.Filename))
	defer os.Remove(tempFile)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	fmt.Printf("  [Proxy Upload] Downloading from MinIO: %s\n", msg.MinioKey)
	if err := minioClient.DownloadFile(ctx, msg.MinioKey, tempFile, false); err != nil {
		return map[string]interface{}{
			"error": fmt.Sprintf("Download from MinIO failed: %v", err),
		}
	}

	// 2. 读取文件并编码
	data, err := os.ReadFile(tempFile)
	if err != nil {
		return map[string]interface{}{
			"error": fmt.Sprintf("Read temp file failed: %v", err),
		}
	}

	// 检查文件大小限制 (100MB for proxy transfer)
	if len(data) > 100*1024*1024 {
		return map[string]interface{}{
			"error": "File too large for proxy transfer (max 100MB)",
		}
	}

	base64Data := base64.StdEncoding.EncodeToString(data)

	// 3. 连接到目标 Relay 并转发文件
	target := &proxy.ProxyTarget{
		ID:        proxyTarget,
		Server:    proxyServer,
		APIKey:    proxyKey,
		ClientKey: a.config.ClientKey,
	}

	client, err := a.proxyMgr.GetOrConnect(ctx, target)
	if err != nil {
		return map[string]interface{}{
			"error": fmt.Sprintf("Connect to proxy server failed: %v", err),
		}
	}

	fmt.Printf("  [Proxy Upload] Forwarding to Agent %s: %s\n", proxyTarget, msg.DestPath)
	result, err := client.UploadFile(ctx, msg.TransferID, proxyTarget, msg.Filename, msg.DestPath, base64Data, 120)
	if err != nil {
		return map[string]interface{}{
			"error": fmt.Sprintf("Proxy upload failed: %v", err),
		}
	}

	if result.Error != "" {
		return map[string]interface{}{
			"error": result.Error,
		}
	}

	return map[string]interface{}{
		"success": true,
		"message": fmt.Sprintf("File uploaded via proxy: %s -> %s", msg.Filename, msg.DestPath),
	}
}

// handleProxyDownload 处理代理下载：从内网 Agent 获取文件，然后上传到 MinIO
func (a *Agent) handleProxyDownload(msg *Message) map[string]interface{} {
	proxyServer := msg.ProxyServer
	proxyTarget := msg.ProxyTarget
	proxyKey := msg.ProxyKey

	// 尝试从配置中获取
	if proxyServer == "" {
		if target, ok := a.proxyTargets[proxyTarget]; ok {
			proxyServer = target.Server
			if proxyKey == "" {
				proxyKey = target.APIKey
			}
		}
	}

	if proxyServer == "" {
		return map[string]interface{}{
			"error": fmt.Sprintf("Proxy target '%s' not configured", proxyTarget),
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	// 1. 连接到目标 Relay 并请求文件
	target := &proxy.ProxyTarget{
		ID:        proxyTarget,
		Server:    proxyServer,
		APIKey:    proxyKey,
		ClientKey: a.config.ClientKey,
	}

	client, err := a.proxyMgr.GetOrConnect(ctx, target)
	if err != nil {
		return map[string]interface{}{
			"error": fmt.Sprintf("Connect to proxy server failed: %v", err),
		}
	}

	fmt.Printf("  [Proxy Download] Requesting from Agent %s: %s\n", proxyTarget, msg.Filename)
	result, err := client.DownloadFile(ctx, msg.TransferID, proxyTarget, msg.Filename, 120)
	if err != nil {
		return map[string]interface{}{
			"error": fmt.Sprintf("Proxy download failed: %v", err),
		}
	}

	if result.Error != "" {
		return map[string]interface{}{
			"error": result.Error,
		}
	}

	// 获取 base64 编码的文件内容
	stdout, ok := result.Result["stdout"].(string)
	if !ok || stdout == "" {
		return map[string]interface{}{
			"error": "No file data returned from target agent",
		}
	}

	// 2. 解码文件数据
	data, err := base64.StdEncoding.DecodeString(stdout)
	if err != nil {
		return map[string]interface{}{
			"error": fmt.Sprintf("Decode file data failed: %v", err),
		}
	}

	// 3. 保存到临时文件
	tempDir := os.TempDir()
	tempFile := filepath.Join(tempDir, fmt.Sprintf("proxy_%s_%s", msg.TransferID, filepath.Base(msg.Filename)))
	defer os.Remove(tempFile)

	if err := os.WriteFile(tempFile, data, 0644); err != nil {
		return map[string]interface{}{
			"error": fmt.Sprintf("Write temp file failed: %v", err),
		}
	}

	// 4. 上传到 MinIO
	minioClient, err := minioutil.NewClient(a.minioCfg)
	if err != nil {
		return map[string]interface{}{
			"error": fmt.Sprintf("Init MinIO client failed: %v", err),
		}
	}

	objectKey := fmt.Sprintf("proxy-downloads/%s/%s", msg.TransferID, filepath.Base(msg.Filename))
	fmt.Printf("  [Proxy Download] Uploading to MinIO: %s\n", objectKey)

	if err := minioClient.UploadFile(ctx, tempFile, objectKey, false); err != nil {
		return map[string]interface{}{
			"error": fmt.Sprintf("Upload to MinIO failed: %v", err),
		}
	}

	return map[string]interface{}{
		"success":      true,
		"minio_bucket": a.minioCfg.Bucket,
		"minio_key":    objectKey,
		"file_size":    len(data),
		"message":      fmt.Sprintf("File downloaded via proxy: %s", msg.Filename),
	}
}

// checkArchiveTool 检查解压工具状态
func (a *Agent) checkArchiveTool() map[string]interface{} {
	if !a.archiver.IsToolAvailable() {
		return map[string]interface{}{
			"stderr":     fmt.Sprintf("7za.exe not found.\nExpected path: %s\nRun 'extract --init' to download.\n", archive.GetToolPath()),
			"returncode": 1,
		}
	}

	version, err := a.archiver.GetToolVersion()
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

// connect 连接到中转服务器
func (a *Agent) connect() error {
	serverURL := a.config.ServerURL
	serverURL = strings.Replace(serverURL, "http://", "ws://", 1)
	serverURL = strings.Replace(serverURL, "https://", "wss://", 1)
	wsURL := serverURL + "/ws/agent"

	u, err := url.Parse(wsURL)
	if err != nil {
		return err
	}
	dialer := websocket.Dialer{HandshakeTimeout: 10 * time.Second}
	conn, _, err := dialer.Dial(u.String(), nil)
	if err != nil {
		return err
	}
	a.conn = conn

	hostname, _ := os.Hostname()
	authMap := map[string]interface{}{
		"agent_id":   a.config.AgentID,
		"api_key":    a.config.APIKey,
		"client_key": a.config.ClientKey,
		"hostname":   hostname,
		"os":         "windows",
		"arch":       "amd64",
		"version":    "1.1.0",
	}
	if err := conn.WriteJSON(authMap); err != nil {
		conn.Close()
		return err
	}

	var resp Message
	if err := conn.ReadJSON(&resp); err != nil {
		conn.Close()
		return err
	}
	if resp.Error != "" {
		conn.Close()
		return fmt.Errorf(resp.Error)
	}
	return nil
}

// Run 运行代理主循环
func (a *Agent) Run() {
	fmt.Println("============================================================")
	fmt.Println("  Remote Agent (WebSocket)")
	fmt.Printf("  Server: %s\n", a.config.ServerURL)
	fmt.Printf("  Agent ID: %s\n", a.config.AgentID)
	fmt.Println("============================================================")

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sigChan
		fmt.Println("\nStopping Agent...")
		if a.conn != nil {
			a.conn.Close()
		}
		os.Exit(0)
	}()

	for {
		fmt.Println("Connecting...")
		if err := a.connect(); err != nil {
			fmt.Printf("[Connection failed] %v\n", err)
			fmt.Printf("  Retry in %d seconds...\n", a.config.ReconnectSec)
			time.Sleep(time.Duration(a.config.ReconnectSec) * time.Second)
			continue
		}
		fmt.Println("[Connected] Waiting for commands...")

		go func() {
			ticker := time.NewTicker(30 * time.Second)
			defer ticker.Stop()
			for range ticker.C {
				if a.conn == nil {
					return
				}
				a.writeJSON(Message{Type: "ping"})
			}
		}()

		for {
			var msg Message
			if err := a.conn.ReadJSON(&msg); err != nil {
				fmt.Printf("[Disconnected] %v\n", err)
				os.Stdout.Sync()
				break
			}
			switch msg.Type {
			case "exec":
				// 异步处理命令，避免阻塞消息循环
				go func(m Message) {
					fmt.Printf("[Command] %s\n", m.Cmd)
					os.Stdout.Sync()
					result := a.handleCommand(&m)
					resp := Message{Type: "result", CmdID: m.CmdID, Result: result}
					a.writeJSON(resp)
					if stdout, ok := result["stdout"].(string); ok && stdout != "" {
						fmt.Print(stdout)
					}
					if stderr, ok := result["stderr"].(string); ok && stderr != "" {
						fmt.Printf("[stderr] %s", stderr)
					}
					os.Stdout.Sync()
				}(msg)
			case "pong":
			case "save_file":
				// 异步保存文件
				go func(m Message) {
					fmt.Printf("[Save File] %s -> %s\n", m.Filename, m.Cmd)
					os.Stdout.Sync()
					result := a.saveFile(&m)
					resp := Message{Type: "file_result", TransferID: m.TransferID, Result: result}
					if errMsg, ok := result["error"].(string); ok && errMsg != "" {
						resp.Error = errMsg
					}
					a.writeJSON(resp)
					os.Stdout.Sync()
				}(msg)
			case "save_chunk":
				// 异步保存分片
				go func(m Message) {
					fmt.Printf("[Chunk] %s chunk %d/%d\n", m.Filename, m.ChunkIndex+1, m.TotalChunks)
					os.Stdout.Sync()
					result, completed := a.saveChunk(&m)
					chunkID := fmt.Sprintf("%s-%d", m.TransferID, m.ChunkIndex)
					resp := Message{Type: "chunk_result", TransferID: chunkID, Result: result}
					if errMsg, ok := result["error"].(string); ok && errMsg != "" {
						resp.Error = errMsg
					}
					if completed {
						// 最后一个分片，发送完成消息
						if stdout, ok := result["stdout"].(string); ok {
							fmt.Print(stdout)
						}
					}
					a.writeJSON(resp)
					os.Stdout.Sync()
				}(msg)
			case "minio_download":
				// 从 MinIO 下载文件
				go func(m Message) {
					fmt.Printf("[MinIO Download] %s -> %s\n", m.MinioKey, m.DestPath)
					os.Stdout.Sync()
					result := a.downloadFromMinIO(&m)
					resp := Message{Type: "file_result", TransferID: m.TransferID, Result: result}
					if errMsg, ok := result["error"].(string); ok && errMsg != "" {
						resp.Error = errMsg
					}
					a.writeJSON(resp)
					os.Stdout.Sync()
				}(msg)
			case "minio_upload":
				// 上传文件到 MinIO
				go func(m Message) {
					fmt.Printf("[MinIO Upload] %s -> %s\n", m.Cmd, m.MinioKey)
					os.Stdout.Sync()
					result := a.uploadToMinIO(&m)
					resp := Message{Type: "file_result", TransferID: m.TransferID, Result: result}
					if errMsg, ok := result["error"].(string); ok && errMsg != "" {
						resp.Error = errMsg
					}
					a.writeJSON(resp)
					os.Stdout.Sync()
				}(msg)
			case "agent_update":
				// Agent 自我更新
				go func(m Message) {
					fmt.Printf("[Agent Update] Downloading new version...\n")
					os.Stdout.Sync()
					result := a.updateAgent(&m)
					resp := Message{Type: "file_result", TransferID: m.TransferID, Result: result}
					if errMsg, ok := result["error"].(string); ok && errMsg != "" {
						resp.Error = errMsg
					}
					a.writeJSON(resp)
					os.Stdout.Sync()
				}(msg)
			case "proxy_exec":
				// 代理执行命令到另一个 Agent
				go func(m Message) {
					fmt.Printf("[Proxy] %s -> %s: %s\n", m.ProxyServer, m.ProxyTarget, m.Cmd)
					os.Stdout.Sync()
					result := a.handleProxyExec(&m)
					resp := Message{Type: "result", CmdID: m.CmdID, Result: result}
					a.writeJSON(resp)
					os.Stdout.Sync()
				}(msg)
			case "proxy_list":
				// 列出可代理的目标
				go func(m Message) {
					targets := a.listProxyTargets()
					resp := Message{Type: "result", CmdID: m.CmdID, Result: map[string]interface{}{
						"success": true,
						"stdout":  targets,
					}}
					a.writeJSON(resp)
				}(msg)
			case "proxy_upload":
				// 代理上传：从 MinIO 下载文件，然后转发给内网 Agent
				go func(m Message) {
					fmt.Printf("[Proxy Upload] %s -> %s: %s\n", m.ProxyServer, m.ProxyTarget, m.Filename)
					os.Stdout.Sync()
					result := a.handleProxyUpload(&m)
					resp := Message{Type: "file_result", TransferID: m.TransferID, Result: result}
					if errMsg, ok := result["error"].(string); ok && errMsg != "" {
						resp.Error = errMsg
					}
					a.writeJSON(resp)
					os.Stdout.Sync()
				}(msg)
			case "proxy_download":
				// 代理下载：从内网 Agent 获取文件，然后上传到 MinIO
				go func(m Message) {
					fmt.Printf("[Proxy Download] %s <- %s: %s\n", m.ProxyServer, m.ProxyTarget, m.Filename)
					os.Stdout.Sync()
					result := a.handleProxyDownload(&m)
					resp := Message{Type: "file_result", TransferID: m.TransferID, Result: result}
					if errMsg, ok := result["error"].(string); ok && errMsg != "" {
						resp.Error = errMsg
					}
					a.writeJSON(resp)
					os.Stdout.Sync()
				}(msg)
			}
		}
		a.conn = nil
		fmt.Printf("  Reconnecting in %d seconds...\n", a.config.ReconnectSec)
		time.Sleep(time.Duration(a.config.ReconnectSec) * time.Second)
	}
}

// getLocalIPs 获取本机局域网 IP 列表
func getLocalIPs() []string {
	var ips []string
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return ips
	}
	for _, addr := range addrs {
		if ipNet, ok := addr.(*net.IPNet); ok && !ipNet.IP.IsLoopback() {
			if ipNet.IP.To4() != nil {
				ips = append(ips, ipNet.IP.String())
			}
		}
	}
	return ips
}

// getPublicIP 获取公网 IP
func getPublicIP() string {
	services := []string{
		"https://ifconfig.me/ip",
		"https://api.ipify.org",
		"https://ipinfo.io/ip",
	}
	client := &http.Client{Timeout: 5 * time.Second}
	for _, svc := range services {
		resp, err := client.Get(svc)
		if err != nil {
			continue
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			continue
		}
		ip := strings.TrimSpace(string(body))
		if ip != "" {
			return ip
		}
	}
	return "无法获取"
}

func main() {
	// 禁用 Quick Edit 模式，防止控制台点击导致程序暂停
	disableQuickEdit()

	configFile := flag.String("config", "", "Config file path")
	serverURL := flag.String("server", "", "Relay server URL")
	apiKey := flag.String("key", "", "API Key (for first registration)")
	agentID := flag.String("id", "", "Agent ID")
	reconnect := flag.Int("reconnect", 5, "Reconnect interval (seconds)")
	flag.Parse()

	cfgPath := *configFile
	if cfgPath == "" {
		cfgPath = filepath.Join(config.GetExeDir(), "config.json")
	}
	cfg, err := config.LoadAgentConfig(cfgPath)
	if err != nil {
		fmt.Printf("Warning: Failed to load config: %v\n", err)
		cfg = config.DefaultAgentConfig()
	}

	if *serverURL == "" {
		*serverURL = cfg.Server
	}
	if *apiKey == "" {
		*apiKey = cfg.Key
	}

	// 加载或生成 Agent ID
	idFile := cfg.IDFile
	if idFile == "" {
		idFile = ".agent_id"
	}
	idFile = filepath.Join(config.GetExeDir(), idFile)

	if *agentID == "" {
		*agentID = cfg.AgentID
	}
	if *agentID == "" {
		*agentID, err = crypto.LoadOrCreateAgentID(idFile)
		if err != nil {
			fmt.Printf("Failed to load/create agent ID: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("Generated Agent ID: %s\n", *agentID)
	}

	// 使用机器唯一标识作为客户端密钥
	clientKey, err := crypto.GetMachineKey()
	if err != nil {
		fmt.Printf("Failed to get machine key: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("Server: %s\n", *serverURL)
	fmt.Printf("Agent ID: %s\n", *agentID)
	fmt.Printf("Key: %s...\n", clientKey[:16])

	// 输出本机 IP 信息
	localIPs := getLocalIPs()
	if len(localIPs) > 0 {
		fmt.Printf("Local IP: %s\n", strings.Join(localIPs, ", "))
	}
	fmt.Printf("Public IP: %s\n", getPublicIP())

	runtimeCfg := &RuntimeConfig{
		ServerURL:    *serverURL,
		APIKey:       *apiKey,
		ClientKey:    clientKey,
		AgentID:      *agentID,
		ReconnectSec: *reconnect,
	}

	// 转换代理目标配置
	proxyTargets := make(map[string]*proxy.ProxyTarget)
	for _, pt := range cfg.ProxyTargets {
		proxyTargets[pt.ID] = &proxy.ProxyTarget{
			ID:        pt.ID,
			Server:    pt.Server,
			APIKey:    pt.APIKey,
			ClientKey: pt.ClientKey,
		}
	}
	if len(proxyTargets) > 0 {
		fmt.Printf("Proxy targets: %d configured\n", len(proxyTargets))
	}

	agent := NewAgent(runtimeCfg, cfg.MinIO, proxyTargets)
	agent.Run()
}
