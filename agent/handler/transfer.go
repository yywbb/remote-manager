// Package handler 提供消息处理功能
package handler

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"remote-manager/agent/core"
)

// ReceiveFile 接收文件（通过 HTTP）
func ReceiveFile(a *core.Agent, transferID, destPath string) map[string]interface{} {
	destPath = a.ResolvePath(destPath)
	url := fmt.Sprintf("%s/api/remote/file/download/%s", a.Config.ServerURL, transferID)
	req, _ := http.NewRequest("GET", url, nil)
	if a.Config.APIKey != "" {
		req.Header.Set("X-API-Key", a.Config.APIKey)
	}
	if a.Config.ClientKey != "" {
		req.Header.Set("X-Client-Key", a.Config.ClientKey)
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

// SendFile 发送文件（通过 WebSocket）
func SendFile(a *core.Agent, srcPath, transferID string) map[string]interface{} {
	srcPath = a.ResolvePath(srcPath)
	data, err := os.ReadFile(srcPath)
	if err != nil {
		return map[string]interface{}{"stderr": fmt.Sprintf("Read failed: %v\n", err), "returncode": 1}
	}
	msg := core.Message{
		Type:       "file_upload",
		TransferID: transferID,
		Filename:   filepath.Base(srcPath),
		Data:       base64.StdEncoding.EncodeToString(data),
	}
	if err := a.Conn.WriteJSON(msg); err != nil {
		return map[string]interface{}{"stderr": fmt.Sprintf("Upload failed: %v\n", err), "returncode": 1}
	}
	return map[string]interface{}{"success": true, "stdout": fmt.Sprintf("Uploaded: %s (%d bytes)\n", srcPath, len(data)), "returncode": 0}
}

// SaveFile 保存从 CLI 直接发送的文件
func SaveFile(a *core.Agent, msg *core.Message) map[string]interface{} {
	destPath := msg.Cmd
	if destPath == "" {
		destPath = msg.Filename
	}
	destPath = a.ResolvePath(destPath)

	data, err := base64.StdEncoding.DecodeString(msg.Data)
	if err != nil {
		return map[string]interface{}{"error": fmt.Sprintf("Decode failed: %v", err), "returncode": 1}
	}

	if info, err := os.Stat(destPath); err == nil && info.IsDir() {
		destPath = filepath.Join(destPath, msg.Filename)
	}

	os.MkdirAll(filepath.Dir(destPath), 0755)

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

// SaveChunk 保存分片并在完成后组装文件
func SaveChunk(a *core.Agent, msg *core.Message) (map[string]interface{}, bool) {
	transferID := msg.TransferID
	chunkIndex := msg.ChunkIndex
	totalChunks := msg.TotalChunks

	chunkData, err := base64.StdEncoding.DecodeString(msg.Data)
	if err != nil {
		return map[string]interface{}{"error": fmt.Sprintf("Decode chunk failed: %v", err)}, false
	}

	a.ChunksMu.Lock()
	defer a.ChunksMu.Unlock()

	if _, exists := a.Chunks[transferID]; !exists {
		a.Chunks[transferID] = &core.ChunkInfo{
			TotalChunks: totalChunks,
			TotalSize:   msg.TotalSize,
			Filename:    msg.Filename,
			DestPath:    msg.Cmd,
			Chunks:      make(map[int][]byte),
			ReceivedAt:  time.Now(),
		}
	}
	info := a.Chunks[transferID]

	info.Chunks[chunkIndex] = chunkData
	fmt.Printf("  Chunk %d/%d received (%d bytes)\n", chunkIndex+1, totalChunks, len(chunkData))

	if len(info.Chunks) < totalChunks {
		return map[string]interface{}{
			"success":     true,
			"chunk_index": chunkIndex,
			"received":    len(info.Chunks),
			"total":       totalChunks,
		}, false
	}

	fmt.Printf("  All chunks received, assembling file...\n")
	var fullData []byte
	for i := 0; i < totalChunks; i++ {
		chunk, ok := info.Chunks[i]
		if !ok {
			delete(a.Chunks, transferID)
			return map[string]interface{}{"error": fmt.Sprintf("Missing chunk %d", i)}, false
		}
		fullData = append(fullData, chunk...)
	}

	destPath := info.DestPath
	if destPath == "" {
		destPath = info.Filename
	}
	destPath = a.ResolvePath(destPath)

	if stat, err := os.Stat(destPath); err == nil && stat.IsDir() {
		destPath = filepath.Join(destPath, info.Filename)
	}

	os.MkdirAll(filepath.Dir(destPath), 0755)

	if err := os.WriteFile(destPath, fullData, 0644); err != nil {
		delete(a.Chunks, transferID)
		return map[string]interface{}{"error": fmt.Sprintf("Write failed: %v", err)}, false
	}

	delete(a.Chunks, transferID)

	fmt.Printf("  Saved: %s (%d bytes)\n", destPath, len(fullData))
	return map[string]interface{}{
		"success":    true,
		"stdout":     fmt.Sprintf("Saved: %s (%d bytes)\n", destPath, len(fullData)),
		"returncode": 0,
	}, true
}

// DownloadFromMinIO 从预签名 URL 下载文件（无需 MinIO 配置）
func DownloadFromMinIO(a *core.Agent, msg *core.Message) map[string]interface{} {
	destPath := msg.DestPath
	if destPath == "" {
		destPath = msg.Filename
	}
	destPath = a.ResolvePath(destPath)

	if info, err := os.Stat(destPath); err == nil && info.IsDir() {
		destPath = filepath.Join(destPath, msg.Filename)
	}

	// 使用预签名 URL 下载
	if msg.PresignedURL == "" {
		return map[string]interface{}{"error": "presigned URL not provided", "returncode": 1}
	}

	fmt.Printf("  Downloading: %s\n", msg.Filename)

	// 进度回调函数
	progressCallback := func(current, total int64) {
		a.WriteJSON(core.Message{
			Type:       "transfer_progress",
			TransferID: msg.TransferID,
			Progress:   float64(current) / float64(total) * 100,
			Current:    current,
			TotalSize:  total,
		})
	}

	err := downloadFromURLWithCallback(msg.PresignedURL, destPath, msg.TotalSize, progressCallback)
	if err != nil {
		return map[string]interface{}{"error": fmt.Sprintf("download failed: %v", err), "returncode": 1}
	}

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

// downloadFromURLWithCallback 从 URL 下载文件（带进度回调）
func downloadFromURLWithCallback(url, destPath string, totalSize int64, progressCallback func(current, total int64)) error {
	os.MkdirAll(filepath.Dir(destPath), 0755)

	client := &http.Client{Timeout: 10 * time.Minute}
	resp, err := client.Get(url)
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

	// 带进度下载
	var written int64
	var lastReport int64
	startTime := time.Now()
	lastUpdate := startTime
	lastBytes := int64(0)

	buf := make([]byte, 32*1024)
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			_, writeErr := file.Write(buf[:n])
			if writeErr != nil {
				return writeErr
			}
			written += int64(n)
			if totalSize > 0 {
				now := time.Now()
				if now.Sub(lastUpdate) >= 200*time.Millisecond || written == totalSize {
					elapsed := now.Sub(lastUpdate).Seconds()
					if elapsed > 0 {
						speed := float64(written-lastBytes) / elapsed
						printProgressWithSpeed("Downloading", written, totalSize, speed)
						lastUpdate = now
						lastBytes = written
					}
				}
				// 每 1MB 或每 5% 广播一次进度
				if progressCallback != nil && (written-lastReport >= 1024*1024 || written == totalSize) {
					progressCallback(written, totalSize)
					lastReport = written
				}
			}
		}
		if readErr != nil {
			if readErr.Error() == "EOF" {
				break
			}
			return readErr
		}
	}
	if totalSize > 0 {
		fmt.Println()
	}
	return nil
}

// printProgress 打印进度条
func printProgress(action string, current, total int64) {
	if total <= 0 {
		return
	}
	percent := float64(current) / float64(total) * 100
	barWidth := 30
	filled := int(float64(barWidth) * float64(current) / float64(total))

	bar := ""
	for i := 0; i < barWidth; i++ {
		if i < filled {
			bar += "█"
		} else {
			bar += "░"
		}
	}

	fmt.Printf("\r  %s: %s %.1f%% (%.2f/%.2f MB)",
		action, bar, percent,
		float64(current)/1024/1024,
		float64(total)/1024/1024)
}

// printProgressWithSpeed 打印带速度的进度条
func printProgressWithSpeed(action string, current, total int64, speedBytesPerSec float64) {
	if total <= 0 {
		return
	}
	percent := float64(current) / float64(total) * 100
	barWidth := 30
	filled := int(float64(barWidth) * float64(current) / float64(total))

	bar := ""
	for i := 0; i < barWidth; i++ {
		if i < filled {
			bar += "█"
		} else {
			bar += "░"
		}
	}

	// 格式化速度显示
	speedStr := formatSpeed(speedBytesPerSec)

	// 计算预计剩余时间
	etaStr := ""
	if speedBytesPerSec > 0 && current < total {
		remaining := total - current
		etaSec := float64(remaining) / speedBytesPerSec
		etaStr = fmt.Sprintf(" ETA: %s", formatDuration(etaSec))
	}

	fmt.Printf("\r  %s: %s %.1f%% (%.2f/%.2f MB) %s%s    ",
		action, bar, percent,
		float64(current)/1024/1024,
		float64(total)/1024/1024,
		speedStr, etaStr)
}

// formatSpeed 格式化速度显示
func formatSpeed(bytesPerSec float64) string {
	if bytesPerSec >= 1024*1024 {
		return fmt.Sprintf("%.2f MB/s", bytesPerSec/1024/1024)
	} else if bytesPerSec >= 1024 {
		return fmt.Sprintf("%.2f KB/s", bytesPerSec/1024)
	}
	return fmt.Sprintf("%.0f B/s", bytesPerSec)
}

// formatDuration 格式化时间显示
func formatDuration(seconds float64) string {
	if seconds < 60 {
		return fmt.Sprintf("%.0fs", seconds)
	} else if seconds < 3600 {
		return fmt.Sprintf("%.0fm%.0fs", seconds/60, float64(int(seconds)%60))
	}
	return fmt.Sprintf("%.0fh%.0fm", seconds/3600, float64(int(seconds)%3600)/60)
}

// UploadToMinIO 通过预签名 URL 上传文件（无需 MinIO 配置）
func UploadToMinIO(a *core.Agent, msg *core.Message) map[string]interface{} {
	srcPath := msg.Cmd
	srcPath = a.ResolvePath(srcPath)

	fileInfo, err := os.Stat(srcPath)
	if err != nil {
		return map[string]interface{}{"error": fmt.Sprintf("File not found: %v", err), "returncode": 1}
	}

	if msg.PresignedURL == "" {
		return map[string]interface{}{"error": "presigned URL not provided", "returncode": 1}
	}

	fmt.Printf("  Uploading: %s (%.2f MB)\n", srcPath, float64(fileInfo.Size())/1024/1024)

	err = uploadToURL(msg.PresignedURL, srcPath, fileInfo.Size())
	if err != nil {
		return map[string]interface{}{"error": fmt.Sprintf("upload failed: %v", err), "returncode": 1}
	}

	fmt.Printf("  Uploaded: %s\n", filepath.Base(srcPath))
	return map[string]interface{}{
		"success":    true,
		"stdout":     fmt.Sprintf("Uploaded: %s (%.2f MB)\n", filepath.Base(srcPath), float64(fileInfo.Size())/1024/1024),
		"returncode": 0,
	}
}

// uploadToURL 通过预签名 URL 上传文件（带进度显示）
func uploadToURL(url, srcPath string, totalSize int64) error {
	file, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer file.Close()

	startTime := time.Now()
	lastUpdate := startTime
	lastBytes := int64(0)

	// 创建带进度的 reader
	reader := &progressReader{
		reader:     file,
		total:      totalSize,
		lastUpdate: startTime,
		lastBytes:  0,
		onProgress: func(current, total int64) {
			now := time.Now()
			if now.Sub(lastUpdate) >= 200*time.Millisecond || current == total {
				elapsed := now.Sub(lastUpdate).Seconds()
				if elapsed > 0 {
					speed := float64(current-lastBytes) / elapsed
					printProgressWithSpeed("Uploading", current, total, speed)
					lastUpdate = now
					lastBytes = current
				}
			}
		},
	}

	req, err := http.NewRequest("PUT", url, reader)
	if err != nil {
		return err
	}
	req.ContentLength = totalSize
	req.Header.Set("Content-Type", "application/octet-stream")

	client := &http.Client{Timeout: 10 * time.Minute}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	fmt.Println()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return nil
}

// progressReader 带进度的 Reader
type progressReader struct {
	reader     *os.File
	total      int64
	current    int64
	onProgress func(current, total int64)
	lastUpdate time.Time
	lastBytes  int64
}

func (pr *progressReader) Read(p []byte) (int, error) {
	n, err := pr.reader.Read(p)
	pr.current += int64(n)
	if pr.onProgress != nil {
		pr.onProgress(pr.current, pr.total)
	}
	return n, err
}

// UpdateAgent 更新 Agent 自身（通过预签名 URL）
func UpdateAgent(a *core.Agent, msg *core.Message) map[string]interface{} {
	if msg.PresignedURL == "" {
		return map[string]interface{}{"error": "presigned URL not provided", "returncode": 1}
	}

	exePath, err := os.Executable()
	if err != nil {
		return map[string]interface{}{"error": fmt.Sprintf("Get executable path failed: %v", err), "returncode": 1}
	}
	exePath, _ = filepath.EvalSymlinks(exePath)

	newPath := exePath + ".new"
	backupPath := exePath + ".bak"

	fmt.Printf("  Downloading update...\n")

	err = downloadFromURLWithCallback(msg.PresignedURL, newPath, msg.TotalSize, nil)
	if err != nil {
		return map[string]interface{}{"error": fmt.Sprintf("Download update failed: %v", err), "returncode": 1}
	}

	os.Chmod(newPath, 0755)

	os.Remove(backupPath)
	if err := os.Rename(exePath, backupPath); err != nil {
		os.Remove(newPath)
		return map[string]interface{}{"error": fmt.Sprintf("Backup current version failed: %v", err), "returncode": 1}
	}

	if err := os.Rename(newPath, exePath); err != nil {
		os.Rename(backupPath, exePath)
		return map[string]interface{}{"error": fmt.Sprintf("Replace with new version failed: %v", err), "returncode": 1}
	}

	fmt.Println("  Update downloaded, restarting...")

	return map[string]interface{}{
		"success":    true,
		"stdout":     "Update successful, agent restarting...\n",
		"returncode": 0,
	}
}
