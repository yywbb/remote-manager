// Package handler 提供消息处理功能
package handler

import (
	"context"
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

// DownloadFromMinIO 从 MinIO 下载文件
func DownloadFromMinIO(a *core.Agent, msg *core.Message) map[string]interface{} {
	objectKey := msg.MinioKey
	destPath := msg.DestPath

	if destPath == "" {
		destPath = msg.Filename
	}
	destPath = a.ResolvePath(destPath)

	if err := a.InitMinIO(); err != nil {
		return map[string]interface{}{"error": err.Error(), "returncode": 1}
	}

	if info, err := os.Stat(destPath); err == nil && info.IsDir() {
		destPath = filepath.Join(destPath, msg.Filename)
	}

	ctx := context.Background()
	fmt.Printf("  Downloading: %s\n", objectKey)

	err := a.MinioClient.DownloadFile(ctx, objectKey, destPath, true)
	if err != nil {
		return map[string]interface{}{"error": fmt.Sprintf("MinIO download failed: %v", err), "returncode": 1}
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

// UploadToMinIO 上传文件到 MinIO
func UploadToMinIO(a *core.Agent, msg *core.Message) map[string]interface{} {
	objectKey := msg.MinioKey
	srcPath := msg.Cmd

	srcPath = a.ResolvePath(srcPath)

	fileInfo, err := os.Stat(srcPath)
	if err != nil {
		return map[string]interface{}{"error": fmt.Sprintf("File not found: %v", err), "returncode": 1}
	}

	if err := a.InitMinIO(); err != nil {
		return map[string]interface{}{"error": err.Error(), "returncode": 1}
	}

	ctx := context.Background()
	fmt.Printf("  Uploading: %s (%.2f MB)\n", srcPath, float64(fileInfo.Size())/1024/1024)

	err = a.MinioClient.UploadFile(ctx, srcPath, objectKey, true)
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

// UpdateAgent 更新 Agent 自身
func UpdateAgent(a *core.Agent, msg *core.Message) map[string]interface{} {
	objectKey := msg.MinioKey

	if err := a.InitMinIO(); err != nil {
		return map[string]interface{}{"error": err.Error(), "returncode": 1}
	}

	exePath, err := os.Executable()
	if err != nil {
		return map[string]interface{}{"error": fmt.Sprintf("Get executable path failed: %v", err), "returncode": 1}
	}
	exePath, _ = filepath.EvalSymlinks(exePath)

	newPath := exePath + ".new"
	backupPath := exePath + ".bak"

	ctx := context.Background()
	fmt.Printf("  Downloading update: %s\n", objectKey)

	err = a.MinioClient.DownloadFile(ctx, objectKey, newPath, true)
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

	// 注意：这里不再自动重启，由调用者处理
	return map[string]interface{}{
		"success":    true,
		"stdout":     "Update successful, agent restarting...\n",
		"returncode": 0,
	}
}
