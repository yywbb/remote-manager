// 文件传输处理

package main

import (
	"context"
	"fmt"
	"time"

	"github.com/gorilla/websocket"
)

// handleProxyFileTransfer 处理代理文件传输请求
func (s *RelayServer) handleProxyFileTransfer(clientConn *websocket.Conn, msg *Message, msgType string) {
	jumpAgentID := msg.TargetID
	if jumpAgentID == "" {
		jumpAgentID = "default"
	}

	s.log.Info("Proxy file transfer", map[string]interface{}{
		"type": msgType, "jump_agent": jumpAgentID,
		"proxy_target": msg.ProxyTarget, "filename": msg.Filename,
	})

	s.mu.RLock()
	agentConn, ok := s.agents[jumpAgentID]
	s.mu.RUnlock()

	if !ok {
		clientConn.WriteJSON(Message{Type: "file_result", TransferID: msg.TransferID, Error: fmt.Sprintf("Jump agent '%s' not connected", jumpAgentID)})
		return
	}

	resultCh := make(chan *Message, 1)
	s.mu.Lock()
	s.pending[msg.TransferID] = resultCh
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.pending, msg.TransferID)
		s.mu.Unlock()
	}()

	proxyMsg := Message{
		Type: msgType, TransferID: msg.TransferID, Filename: msg.Filename, DestPath: msg.DestPath,
		ProxyTarget: msg.ProxyTarget, ProxyServer: msg.ProxyServer, ProxyKey: msg.ProxyKey,
		MinioBucket: msg.MinioBucket, MinioKey: msg.MinioKey,
	}

	if err := agentConn.WriteJSON(proxyMsg); err != nil {
		clientConn.WriteJSON(Message{Type: "file_result", TransferID: msg.TransferID, Error: "Send to jump agent failed"})
		return
	}

	select {
	case result := <-resultCh:
		clientConn.WriteJSON(result)
	case <-time.After(5 * time.Minute):
		clientConn.WriteJSON(Message{Type: "file_result", TransferID: msg.TransferID, Error: "Proxy file transfer timeout"})
	}
}

// handleFileToAgent 直接转发文件给 Agent
func (s *RelayServer) handleFileToAgent(clientConn *websocket.Conn, msg *Message) {
	targetID := msg.TargetID
	if targetID == "" {
		targetID = "default"
	}

	if len(msg.Data) > 100*1024*1024*4/3 {
		clientConn.WriteJSON(Message{Type: "file_result", TransferID: msg.TransferID, Error: "File too large (max 100MB)"})
		return
	}

	s.mu.RLock()
	agentConn, ok := s.agents[targetID]
	s.mu.RUnlock()

	if !ok {
		clientConn.WriteJSON(Message{Type: "file_result", TransferID: msg.TransferID, Error: fmt.Sprintf("Agent '%s' not connected", targetID)})
		return
	}

	resultCh := make(chan *Message, 1)
	s.mu.Lock()
	s.pending[msg.TransferID] = resultCh
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.pending, msg.TransferID)
		s.mu.Unlock()
	}()

	agentConn.SetWriteDeadline(time.Now().Add(120 * time.Second))
	err := agentConn.WriteJSON(Message{
		Type: "save_file", TransferID: msg.TransferID, Filename: msg.Filename, Data: msg.Data, Cmd: msg.Cmd,
	})
	agentConn.SetWriteDeadline(time.Time{})
	if err != nil {
		clientConn.WriteJSON(Message{Type: "file_result", TransferID: msg.TransferID, Error: "Send to agent failed: " + err.Error()})
		return
	}

	select {
	case result := <-resultCh:
		clientConn.WriteJSON(result)
	case <-time.After(120 * time.Second):
		clientConn.WriteJSON(Message{Type: "file_result", TransferID: msg.TransferID, Error: "Timeout"})
	}
}

// handleFileChunk 处理分片上传
func (s *RelayServer) handleFileChunk(clientConn *websocket.Conn, msg *Message) {
	targetID := msg.TargetID
	if targetID == "" {
		targetID = "default"
	}

	s.mu.RLock()
	agentConn, ok := s.agents[targetID]
	s.mu.RUnlock()

	if !ok {
		chunkID := fmt.Sprintf("%s-%d", msg.TransferID, msg.ChunkIndex)
		clientConn.WriteJSON(Message{Type: "chunk_result", TransferID: chunkID, Error: fmt.Sprintf("Agent '%s' not connected", targetID)})
		return
	}

	chunkID := fmt.Sprintf("%s-%d", msg.TransferID, msg.ChunkIndex)
	resultCh := make(chan *Message, 1)
	s.mu.Lock()
	s.pending[chunkID] = resultCh
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.pending, chunkID)
		s.mu.Unlock()
	}()

	agentConn.SetWriteDeadline(time.Now().Add(60 * time.Second))
	err := agentConn.WriteJSON(Message{
		Type: "save_chunk", TransferID: msg.TransferID, Filename: msg.Filename, Data: msg.Data, Cmd: msg.Cmd,
		ChunkIndex: msg.ChunkIndex, TotalChunks: msg.TotalChunks, TotalSize: msg.TotalSize, ChunkSize: msg.ChunkSize,
	})
	agentConn.SetWriteDeadline(time.Time{})
	if err != nil {
		clientConn.WriteJSON(Message{Type: "chunk_result", TransferID: chunkID, Error: "Send to agent failed: " + err.Error()})
		return
	}

	select {
	case result := <-resultCh:
		clientConn.WriteJSON(result)
	case <-time.After(60 * time.Second):
		clientConn.WriteJSON(Message{Type: "chunk_result", TransferID: chunkID, Error: "Timeout"})
	}
}

// handleMinIOTransfer 处理 MinIO 传输请求（Relay 生成预签名 URL）
func (s *RelayServer) handleMinIOTransfer(clientConn *websocket.Conn, msg *Message, msgType string) {
	targetID := msg.TargetID
	if targetID == "" {
		targetID = "default"
	}

	s.mu.RLock()
	agentConn, ok := s.agents[targetID]
	s.mu.RUnlock()

	if !ok {
		clientConn.WriteJSON(Message{Type: "file_result", TransferID: msg.TransferID, Error: fmt.Sprintf("Agent '%s' not connected", targetID)})
		return
	}

	// Relay 生成预签名 URL
	var presignedURL string
	if s.minioClient != nil && msg.MinioKey != "" {
		ctx := context.Background()
		if msgType == "minio_download" || msgType == "agent_update" {
			url, err := s.minioClient.GetPresignedDownloadURL(ctx, msg.MinioKey, 10*time.Minute)
			if err != nil {
				clientConn.WriteJSON(Message{Type: "file_result", TransferID: msg.TransferID, Error: "Generate presigned URL failed: " + err.Error()})
				return
			}
			presignedURL = url
		} else if msgType == "minio_upload" {
			url, err := s.minioClient.GetPresignedUploadURL(ctx, msg.MinioKey, 10*time.Minute)
			if err != nil {
				clientConn.WriteJSON(Message{Type: "file_result", TransferID: msg.TransferID, Error: "Generate presigned URL failed: " + err.Error()})
				return
			}
			presignedURL = url
		}
	}

	resultCh := make(chan *Message, 1)
	s.mu.Lock()
	s.pending[msg.TransferID] = resultCh
	s.transferClients[msg.TransferID] = clientConn // 记录 CLI 连接用于进度广播
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.pending, msg.TransferID)
		delete(s.transferClients, msg.TransferID)
		s.mu.Unlock()
	}()

	agentConn.SetWriteDeadline(time.Now().Add(30 * time.Second))
	err := agentConn.WriteJSON(Message{
		Type: msgType, TransferID: msg.TransferID, MinioBucket: msg.MinioBucket, MinioKey: msg.MinioKey,
		DestPath: msg.DestPath, Cmd: msg.Cmd, Filename: msg.Filename, TotalSize: msg.TotalSize,
		PresignedURL: presignedURL,
	})
	agentConn.SetWriteDeadline(time.Time{})
	if err != nil {
		clientConn.WriteJSON(Message{Type: "file_result", TransferID: msg.TransferID, Error: "Send to agent failed: " + err.Error()})
		return
	}

	s.log.Info("MinIO transfer forwarded", map[string]interface{}{"type": msgType, "agent_id": targetID, "key": msg.MinioKey})

	select {
	case result := <-resultCh:
		clientConn.WriteJSON(result)
		// 下载成功后清理 MinIO 文件
		if msgType == "minio_download" && result.Error == "" && s.minioClient != nil && msg.MinioKey != "" {
			go func() {
				ctx := context.Background()
				if err := s.minioClient.DeleteObject(ctx, msg.MinioKey); err != nil {
					s.log.Warn("Delete MinIO object failed", map[string]interface{}{"key": msg.MinioKey, "error": err.Error()})
				} else {
					s.log.Info("MinIO object deleted", map[string]interface{}{"key": msg.MinioKey})
				}
			}()
		}
	case <-time.After(300 * time.Second):
		clientConn.WriteJSON(Message{Type: "file_result", TransferID: msg.TransferID, Error: "Timeout"})
	}
}
