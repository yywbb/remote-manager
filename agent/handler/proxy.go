// Package handler 提供消息处理功能
package handler

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"remote-manager/agent/core"
	minioutil "remote-manager/pkg/minio"
	"remote-manager/pkg/proxy"
)

// HandleProxyExec 处理代理执行请求
func HandleProxyExec(a *core.Agent, msg *core.Message) map[string]interface{} {
	proxyServer := msg.ProxyServer
	proxyTarget := msg.ProxyTarget
	proxyKey := msg.ProxyKey

	if proxyServer == "" {
		if target, ok := a.ProxyTargets[proxyTarget]; ok {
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

	target := &proxy.ProxyTarget{
		ID:        proxyTarget,
		Server:    proxyServer,
		APIKey:    proxyKey,
		ClientKey: a.Config.ClientKey,
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	client, err := a.ProxyMgr.GetOrConnect(ctx, target)
	if err != nil {
		return map[string]interface{}{
			"error":      fmt.Sprintf("Connect to proxy server failed: %v", err),
			"returncode": 1,
		}
	}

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

// ListProxyTargets 列出配置的代理目标
func ListProxyTargets(a *core.Agent) string {
	if len(a.ProxyTargets) == 0 {
		return "No proxy targets configured.\n"
	}

	var sb strings.Builder
	sb.WriteString("Configured proxy targets:\n")
	for id, target := range a.ProxyTargets {
		sb.WriteString(fmt.Sprintf("  - %s: %s\n", id, target.Server))
	}
	return sb.String()
}

// HandleProxyUpload 处理代理上传
func HandleProxyUpload(a *core.Agent, msg *core.Message) map[string]interface{} {
	proxyServer := msg.ProxyServer
	proxyTarget := msg.ProxyTarget
	proxyKey := msg.ProxyKey

	if proxyServer == "" {
		if target, ok := a.ProxyTargets[proxyTarget]; ok {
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

	minioClient, err := minioutil.NewClient(a.MinioCfg)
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

	data, err := os.ReadFile(tempFile)
	if err != nil {
		return map[string]interface{}{
			"error": fmt.Sprintf("Read temp file failed: %v", err),
		}
	}

	if len(data) > 100*1024*1024 {
		return map[string]interface{}{
			"error": "File too large for proxy transfer (max 100MB)",
		}
	}

	base64Data := base64.StdEncoding.EncodeToString(data)

	target := &proxy.ProxyTarget{
		ID:        proxyTarget,
		Server:    proxyServer,
		APIKey:    proxyKey,
		ClientKey: a.Config.ClientKey,
	}

	client, err := a.ProxyMgr.GetOrConnect(ctx, target)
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

// HandleProxyDownload 处理代理下载
func HandleProxyDownload(a *core.Agent, msg *core.Message) map[string]interface{} {
	proxyServer := msg.ProxyServer
	proxyTarget := msg.ProxyTarget
	proxyKey := msg.ProxyKey

	if proxyServer == "" {
		if target, ok := a.ProxyTargets[proxyTarget]; ok {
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

	target := &proxy.ProxyTarget{
		ID:        proxyTarget,
		Server:    proxyServer,
		APIKey:    proxyKey,
		ClientKey: a.Config.ClientKey,
	}

	client, err := a.ProxyMgr.GetOrConnect(ctx, target)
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

	stdout, ok := result.Result["stdout"].(string)
	if !ok || stdout == "" {
		return map[string]interface{}{
			"error": "No file data returned from target agent",
		}
	}

	data, err := base64.StdEncoding.DecodeString(stdout)
	if err != nil {
		return map[string]interface{}{
			"error": fmt.Sprintf("Decode file data failed: %v", err),
		}
	}

	tempDir := os.TempDir()
	tempFile := filepath.Join(tempDir, fmt.Sprintf("proxy_%s_%s", msg.TransferID, filepath.Base(msg.Filename)))
	defer os.Remove(tempFile)

	if err := os.WriteFile(tempFile, data, 0644); err != nil {
		return map[string]interface{}{
			"error": fmt.Sprintf("Write temp file failed: %v", err),
		}
	}

	minioClient, err := minioutil.NewClient(a.MinioCfg)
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
		"minio_bucket": a.MinioCfg.Bucket,
		"minio_key":    objectKey,
		"file_size":    len(data),
		"message":      fmt.Sprintf("File downloaded via proxy: %s", msg.Filename),
	}
}
