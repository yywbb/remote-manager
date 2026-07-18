// 文件传输相关方法

package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"remote-manager/pkg/crypto"
)

// 分片大小常量
const ChunkSize = 5 * 1024 * 1024     // 5MB per chunk
const MaxFileSize = 500 * 1024 * 1024 // 500MB max

// ProxyUpload 通过代理上传文件
func (c *Client) ProxyUpload(localPath, remotePath string, jumpAgentID, proxyServer, proxyTarget string) error {
	if !filepath.IsAbs(localPath) {
		localPath = filepath.Join(c.localCwd, localPath)
	}

	fileInfo, err := os.Stat(localPath)
	if err != nil {
		return err
	}
	if fileInfo.Size() > 100*1024*1024 {
		return fmt.Errorf("file too large for proxy transfer (max 100MB)")
	}

	if err := c.initMinIO(); err != nil {
		return err
	}

	transferID, _ := crypto.GenerateTransferID()
	objectKey := fmt.Sprintf("proxy-uploads/%s/%s", transferID, filepath.Base(localPath))

	ctx := context.Background()
	fmt.Printf("Uploading to MinIO: %s (%.2f MB)\n", filepath.Base(localPath), float64(fileInfo.Size())/1024/1024)
	if err := c.minioClient.UploadFile(ctx, localPath, objectKey, true); err != nil {
		return fmt.Errorf("MinIO upload failed: %v", err)
	}

	resultCh := make(chan *Message, 1)
	c.mu.Lock()
	c.pending[transferID] = resultCh
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.pending, transferID)
		c.mu.Unlock()
	}()

	fmt.Printf("Proxy transfer: %s -> %s -> %s\n", jumpAgentID, proxyServer, proxyTarget)
	err = c.writeJSON(Message{
		Type:        "proxy_upload",
		TransferID:  transferID,
		TargetID:    jumpAgentID,
		Filename:    filepath.Base(localPath),
		DestPath:    remotePath,
		ProxyServer: proxyServer,
		ProxyTarget: proxyTarget,
		MinioBucket: c.minioCfg.Bucket,
		MinioKey:    objectKey,
	})
	if err != nil {
		return err
	}

	select {
	case result := <-resultCh:
		if result.Error != "" {
			return fmt.Errorf("%s", result.Error)
		}
		fmt.Printf("Proxy upload complete: %s\n", remotePath)
		return nil
	case <-time.After(5 * time.Minute):
		return fmt.Errorf("proxy upload timeout")
	}
}

// ProxyDownload 通过代理下载文件
func (c *Client) ProxyDownload(remotePath, localPath string, jumpAgentID, proxyServer, proxyTarget string) error {
	if !filepath.IsAbs(localPath) {
		localPath = filepath.Join(c.localCwd, localPath)
	}

	if err := c.initMinIO(); err != nil {
		return err
	}

	transferID, _ := crypto.GenerateTransferID()

	resultCh := make(chan *Message, 1)
	c.mu.Lock()
	c.pending[transferID] = resultCh
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.pending, transferID)
		c.mu.Unlock()
	}()

	fmt.Printf("Proxy download: %s <- %s <- %s\n", jumpAgentID, proxyServer, proxyTarget)
	err := c.writeJSON(Message{
		Type:        "proxy_download",
		TransferID:  transferID,
		TargetID:    jumpAgentID,
		Filename:    remotePath,
		ProxyServer: proxyServer,
		ProxyTarget: proxyTarget,
	})
	if err != nil {
		return err
	}

	var result *Message
	select {
	case result = <-resultCh:
		if result.Error != "" {
			return fmt.Errorf("%s", result.Error)
		}
	case <-time.After(5 * time.Minute):
		return fmt.Errorf("proxy download timeout")
	}

	minioKey, ok := result.Result["minio_key"].(string)
	if !ok || minioKey == "" {
		return fmt.Errorf("no MinIO key in response")
	}

	ctx := context.Background()
	fmt.Printf("Downloading from MinIO: %s\n", minioKey)
	if err := c.minioClient.DownloadFile(ctx, minioKey, localPath, true); err != nil {
		return fmt.Errorf("MinIO download failed: %v", err)
	}

	fmt.Printf("Proxy download complete: %s\n", localPath)
	return nil
}

// Upload 上传文件到远程（通过 MinIO）
func (c *Client) Upload(localPath, remotePath string) error {
	if !filepath.IsAbs(localPath) {
		localPath = filepath.Join(c.localCwd, localPath)
	}

	fileInfo, err := os.Stat(localPath)
	if err != nil {
		return err
	}
	if fileInfo.Size() > MaxFileSize {
		return fmt.Errorf("file too large (max 500MB)")
	}

	if err := c.initMinIO(); err != nil {
		return err
	}

	transferID, _ := crypto.GenerateTransferID()
	objectKey := fmt.Sprintf("transfers/%s/%s", transferID, filepath.Base(localPath))

	ctx := context.Background()
	fmt.Printf("Uploading: %s (%.2f MB)\n", filepath.Base(localPath), float64(fileInfo.Size())/1024/1024)

	err = c.minioClient.UploadFile(ctx, localPath, objectKey, true)
	if err != nil {
		return fmt.Errorf("MinIO upload failed: %v", err)
	}

	return c.notifyAgentDownload(transferID, objectKey, remotePath, fileInfo.Size())
}

// notifyAgentDownload 通知 Agent 从 MinIO 下载文件
func (c *Client) notifyAgentDownload(transferID, objectKey, destPath string, fileSize int64) error {
	resultCh := make(chan *Message, 1)
	progressCh := make(chan *Message, 10)
	c.mu.Lock()
	c.pending[transferID] = resultCh
	c.progress[transferID] = progressCh
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.pending, transferID)
		delete(c.progress, transferID)
		c.mu.Unlock()
	}()

	// 生成预签名 URL（10 分钟有效）
	ctx := context.Background()
	presignedURL, err := c.minioClient.GetPresignedDownloadURL(ctx, objectKey, 10*time.Minute)
	if err != nil {
		return fmt.Errorf("generate presigned URL failed: %v", err)
	}

	fmt.Println("  Notifying agent to download...")
	err = c.writeJSON(Message{
		Type:         "minio_download",
		TransferID:   transferID,
		TargetID:     c.targetID,
		MinioKey:     objectKey,
		DestPath:     destPath,
		Filename:     filepath.Base(objectKey),
		TotalSize:    fileSize,
		PresignedURL: presignedURL,
	})
	if err != nil {
		return err
	}

	// 使用可重置的超时（收到进度消息时重置）
	timeout := time.NewTimer(60 * time.Second)
	defer timeout.Stop()

	startTime := time.Now()
	lastUpdate := startTime
	lastBytes := int64(0)

	for {
		select {
		case result := <-resultCh:
			if result.Error != "" {
				return fmt.Errorf("%s", result.Error)
			}
			if result.Result != nil {
				if stdout, ok := result.Result["stdout"].(string); ok {
					fmt.Print(stdout)
				}
			}
			return nil
		case prog := <-progressCh:
			// 收到进度，重置超时并显示
			timeout.Reset(60 * time.Second)
			now := time.Now()
			elapsed := now.Sub(lastUpdate).Seconds()
			if elapsed > 0 {
				var speed float64
				diff := prog.Current - lastBytes
				if diff > 0 {
					speed = float64(diff) / elapsed
				} else if prog.Current == prog.TotalSize {
					// 完成时显示平均速率
					totalElapsed := now.Sub(startTime).Seconds()
					if totalElapsed > 0 {
						speed = float64(prog.TotalSize) / totalElapsed
					}
				}
				speedStr := formatSpeed(speed)

				// 计算 ETA
				etaStr := ""
				if speed > 0 && prog.Current < prog.TotalSize {
					remaining := prog.TotalSize - prog.Current
					etaSec := float64(remaining) / speed
					etaStr = fmt.Sprintf(" ETA: %s", formatDuration(etaSec))
				}

				fmt.Printf("\r  [Progress] %.1f%% (%.2f/%.2f MB) Rate: %s%s    ",
					prog.Progress, float64(prog.Current)/1024/1024, float64(prog.TotalSize)/1024/1024, speedStr, etaStr)
				lastUpdate = now
				lastBytes = prog.Current
			}
		case <-timeout.C:
			return fmt.Errorf("download timeout (no progress for 60s)")
		}
	}
}

// Download 从远程下载文件（通过 MinIO）
func (c *Client) Download(remotePath, localPath string) error {
	if err := c.initMinIO(); err != nil {
		return err
	}

	transferID, _ := crypto.GenerateTransferID()
	objectKey := fmt.Sprintf("transfers/%s/%s", transferID, filepath.Base(remotePath))

	// 生成预签名上传 URL（10 分钟有效）
	ctx := context.Background()
	presignedURL, err := c.minioClient.GetPresignedUploadURL(ctx, objectKey, 10*time.Minute)
	if err != nil {
		return fmt.Errorf("generate presigned URL failed: %v", err)
	}

	resultCh := make(chan *Message, 1)
	c.mu.Lock()
	c.pending[transferID] = resultCh
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.pending, transferID)
		c.mu.Unlock()
	}()

	fmt.Println("Requesting file from agent...")
	err = c.writeJSON(Message{
		Type:         "minio_upload",
		TransferID:   transferID,
		TargetID:     c.targetID,
		MinioKey:     objectKey,
		Cmd:          remotePath,
		Filename:     filepath.Base(remotePath),
		PresignedURL: presignedURL,
	})
	if err != nil {
		return err
	}

	select {
	case result := <-resultCh:
		if result.Error != "" {
			return fmt.Errorf("%s", result.Error)
		}
	case <-time.After(300 * time.Second):
		return fmt.Errorf("upload timeout")
	}

	if !filepath.IsAbs(localPath) {
		localPath = filepath.Join(c.localCwd, localPath)
	}
	if info, err := os.Stat(localPath); err == nil && info.IsDir() {
		localPath = filepath.Join(localPath, filepath.Base(remotePath))
	}

	fmt.Printf("Downloading: %s\n", filepath.Base(remotePath))
	err = c.minioClient.DownloadFile(ctx, objectKey, localPath, true)
	if err != nil {
		return fmt.Errorf("MinIO download failed: %v", err)
	}

	c.minioClient.DeleteObject(ctx, objectKey)

	fileInfo, _ := os.Stat(localPath)
	size := int64(0)
	if fileInfo != nil {
		size = fileInfo.Size()
	}
	fmt.Printf("Saved: %s (%.2f MB)\n", localPath, float64(size)/1024/1024)
	return nil
}

// UpdateAgent 更新远程 Agent
func (c *Client) UpdateAgent(agentBinaryPath string) error {
	fileInfo, err := os.Stat(agentBinaryPath)
	if err != nil {
		return fmt.Errorf("agent binary not found: %v", err)
	}

	if err := c.initMinIO(); err != nil {
		return err
	}

	transferID, _ := crypto.GenerateTransferID()
	objectKey := fmt.Sprintf("updates/%s/%s", transferID, filepath.Base(agentBinaryPath))

	ctx := context.Background()
	fmt.Printf("Uploading agent binary: %s (%.2f MB)\n", filepath.Base(agentBinaryPath), float64(fileInfo.Size())/1024/1024)

	err = c.minioClient.UploadFile(ctx, agentBinaryPath, objectKey, true)
	if err != nil {
		return fmt.Errorf("upload failed: %v", err)
	}

	// 生成预签名 URL（10 分钟有效）
	presignedURL, err := c.minioClient.GetPresignedDownloadURL(ctx, objectKey, 10*time.Minute)
	if err != nil {
		return fmt.Errorf("generate presigned URL failed: %v", err)
	}

	resultCh := make(chan *Message, 1)
	c.mu.Lock()
	c.pending[transferID] = resultCh
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.pending, transferID)
		c.mu.Unlock()
	}()

	fmt.Println("Sending update command to agent...")
	err = c.writeJSON(Message{
		Type:         "agent_update",
		TransferID:   transferID,
		TargetID:     c.targetID,
		MinioKey:     objectKey,
		TotalSize:    fileInfo.Size(),
		PresignedURL: presignedURL,
	})
	if err != nil {
		return err
	}

	select {
	case result := <-resultCh:
		if result.Error != "" {
			return fmt.Errorf("%s", result.Error)
		}
		if result.Result != nil {
			if stdout, ok := result.Result["stdout"].(string); ok {
				fmt.Print(stdout)
			}
		}
		fmt.Println("Agent update initiated. Agent will restart automatically.")
		return nil
	case <-time.After(300 * time.Second):
		return fmt.Errorf("update timeout")
	}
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
