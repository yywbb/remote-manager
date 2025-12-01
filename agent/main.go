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
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/gorilla/websocket"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/transform"

	"remote-manager/pkg/archive"
	"remote-manager/pkg/config"
	"remote-manager/pkg/crypto"
	minioutil "remote-manager/pkg/minio"
	"remote-manager/pkg/protocol"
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
	config      *RuntimeConfig
	conn        *websocket.Conn
	connMu      sync.Mutex
	cwd         string
	chunks      map[string]*ChunkInfo // 分片缓存 key=transferID
	chunksMu    sync.Mutex
	minioClient *minioutil.Client
	minioCfg    config.MinIOConfig
	archiver    *archive.Archiver // 压缩解压工具
}

// NewAgent 创建代理实例
func NewAgent(cfg *RuntimeConfig, minioCfg config.MinIOConfig) *Agent {
	return &Agent{
		config:   cfg,
		chunks:   make(map[string]*ChunkInfo),
		minioCfg: minioCfg,
		archiver: archive.NewArchiver(),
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

// executeCommand 执行系统命令
func (a *Agent) executeCommand(cmd string, cwd string, timeout int) map[string]interface{} {
	workDir := cwd
	if workDir == "" {
		workDir = a.cwd
	}
	c := exec.Command("cmd", "/c", cmd)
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
		result := map[string]interface{}{
			"success":    err == nil,
			"stdout":     gbkToUtf8(stdout.Bytes()),
			"stderr":     gbkToUtf8(stderr.Bytes()),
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
	case strings.HasPrefix(cmdLower, "cd "):
		path := strings.TrimSpace(cmd[3:])
		result := a.executeCommand(fmt.Sprintf(`cd /d "%s" && cd`, path), "", 5)
		if rc, ok := result["returncode"].(int); ok && rc == 0 {
			a.cwd = strings.TrimSpace(result["stdout"].(string))
			return map[string]interface{}{"success": true, "stdout": fmt.Sprintf("Changed to: %s\n", a.cwd), "returncode": 0}
		}
		return map[string]interface{}{"stderr": fmt.Sprintf("Directory not found: %s\n", path), "returncode": 1}

	case cmdLower == "ls" || strings.HasPrefix(cmdLower, "ls "):
		path := a.cwd
		if len(parts) > 1 {
			path = a.resolvePath(parts[1])
		}
		if path == "" {
			path = "."
		}
		entries, err := os.ReadDir(path)
		if err != nil {
			return map[string]interface{}{"stderr": err.Error() + "\n", "returncode": 1}
		}
		var sb strings.Builder
		sb.WriteString(fmt.Sprintf("Directory: %s\n\n", path))
		for _, entry := range entries {
			info, _ := entry.Info()
			t := "FILE"
			size := ""
			if entry.IsDir() {
				t = "DIR "
				size = "<DIR>"
			} else if info != nil {
				size = fmt.Sprintf("%d", info.Size())
			}
			mod := ""
			if info != nil {
				mod = info.ModTime().Format("2006-01-02 15:04")
			}
			sb.WriteString(fmt.Sprintf("[%s] %s  %10s  %s\n", t, mod, size, entry.Name()))
		}
		return map[string]interface{}{"success": true, "stdout": sb.String(), "returncode": 0}

	case strings.HasPrefix(cmdLower, "mkdir "):
		if len(parts) > 1 {
			path := a.resolvePath(parts[1])
			if err := os.MkdirAll(path, 0755); err != nil {
				return map[string]interface{}{"stderr": err.Error() + "\n", "returncode": 1}
			}
			return map[string]interface{}{"success": true, "stdout": fmt.Sprintf("Created: %s\n", path), "returncode": 0}
		}
		return map[string]interface{}{"stderr": "Usage: mkdir <path>\n", "returncode": 1}

	case strings.HasPrefix(cmdLower, "rm "):
		if len(parts) > 1 {
			path := a.resolvePath(parts[1])
			info, err := os.Stat(path)
			if err != nil {
				return map[string]interface{}{"stderr": err.Error() + "\n", "returncode": 1}
			}
			if info.IsDir() {
				err = os.RemoveAll(path)
			} else {
				err = os.Remove(path)
			}
			if err != nil {
				return map[string]interface{}{"stderr": err.Error() + "\n", "returncode": 1}
			}
			return map[string]interface{}{"success": true, "stdout": fmt.Sprintf("Deleted: %s\n", path), "returncode": 0}
		}
		return map[string]interface{}{"stderr": "Usage: rm <path>\n", "returncode": 1}

	case strings.HasPrefix(cmdLower, "mv "):
		if len(parts) >= 3 {
			old := a.resolvePath(parts[1])
			new := a.resolvePath(parts[2])
			if err := os.Rename(old, new); err != nil {
				return map[string]interface{}{"stderr": err.Error() + "\n", "returncode": 1}
			}
			return map[string]interface{}{"success": true, "stdout": fmt.Sprintf("Moved: %s -> %s\n", old, new), "returncode": 0}
		}
		return map[string]interface{}{"stderr": "Usage: mv <old> <new>\n", "returncode": 1}

	case strings.HasPrefix(cmdLower, "cat "):
		if len(parts) > 1 {
			path := a.resolvePath(parts[1])
			data, err := os.ReadFile(path)
			if err != nil {
				return map[string]interface{}{"stderr": err.Error() + "\n", "returncode": 1}
			}
			return map[string]interface{}{"success": true, "stdout": gbkToUtf8(data), "returncode": 0}
		}
		return map[string]interface{}{"stderr": "Usage: cat <file>\n", "returncode": 1}

	case strings.HasPrefix(cmdLower, "stat "):
		if len(parts) > 1 {
			path := a.resolvePath(parts[1])
			info, err := os.Stat(path)
			if err != nil {
				return map[string]interface{}{"stderr": err.Error() + "\n", "returncode": 1}
			}
			t := "File"
			if info.IsDir() {
				t = "Directory"
			}
			var sb strings.Builder
			sb.WriteString(fmt.Sprintf("Path: %s\n", path))
			sb.WriteString(fmt.Sprintf("Type: %s\n", t))
			sb.WriteString(fmt.Sprintf("Size: %d bytes\n", info.Size()))
			sb.WriteString(fmt.Sprintf("Modified: %s\n", info.ModTime().Format("2006-01-02 15:04:05")))
			return map[string]interface{}{"success": true, "stdout": sb.String(), "returncode": 0}
		}
		return map[string]interface{}{"stderr": "Usage: stat <path>\n", "returncode": 1}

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
			}
		}
		a.conn = nil
		fmt.Printf("  Reconnecting in %d seconds...\n", a.config.ReconnectSec)
		time.Sleep(time.Duration(a.config.ReconnectSec) * time.Second)
	}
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

	runtimeCfg := &RuntimeConfig{
		ServerURL:    *serverURL,
		APIKey:       *apiKey,
		ClientKey:    clientKey,
		AgentID:      *agentID,
		ReconnectSec: *reconnect,
	}
	agent := NewAgent(runtimeCfg, cfg.MinIO)
	agent.Run()
}
