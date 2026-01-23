// WebSocket 连接处理

package main

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"remote-manager/pkg/agent"
	"remote-manager/pkg/protocol"

	"github.com/gorilla/websocket"
)

// handleAgent 处理 Agent 的 WebSocket 连接
func (s *RelayServer) handleAgent(w http.ResponseWriter, r *http.Request) {
	conn, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()

	var auth Message
	conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	if err := conn.ReadJSON(&auth); err != nil {
		conn.WriteJSON(Message{Error: "Auth timeout"})
		return
	}
	conn.SetReadDeadline(time.Time{})

	clientIP := r.RemoteAddr
	if idx := strings.LastIndex(clientIP, ":"); idx != -1 {
		clientIP = clientIP[:idx]
	}

	authenticated := false
	if auth.APIKey == s.apiKey {
		authenticated = true
		if auth.ClientKey != "" {
			name := auth.KeyName
			if name == "" {
				name = auth.AgentID
			}
			s.registerKey(auth.ClientKey, name, protocol.KeyTypeAgent, clientIP)
		}
	} else if auth.ClientKey != "" && s.checkClientKey(auth.ClientKey, protocol.KeyTypeAgent) {
		authenticated = true
	}

	if !authenticated {
		conn.WriteJSON(Message{Error: "Unauthorized"})
		s.metrics.AuthFailures.Inc()
		s.log.Warn("Agent auth failed", map[string]interface{}{"agent_id": auth.AgentID})
		return
	}

	agentID := auth.AgentID
	if agentID == "" {
		agentID = "default"
	}

	s.mu.Lock()
	s.agents[agentID] = conn
	s.mu.Unlock()

	s.agentMgr.Register(&agent.Info{
		ID: agentID, Hostname: auth.Hostname, OS: auth.OS, Arch: auth.Arch,
		Version: auth.Version, Group: auth.Group, Tag: auth.Tag, Tags: auth.Tags,
	})

	s.metrics.TotalAgentConn.Inc()
	s.metrics.AgentsOnline.Inc()
	conn.WriteJSON(Message{Type: "connected", AgentID: agentID})
	s.log.Info("Agent connected", map[string]interface{}{"agent_id": agentID, "hostname": auth.Hostname})

	conn.SetReadDeadline(time.Now().Add(120 * time.Second))
	conn.SetPongHandler(func(string) error {
		conn.SetReadDeadline(time.Now().Add(120 * time.Second))
		return nil
	})

	defer func() {
		s.mu.Lock()
		delete(s.agents, agentID)
		s.mu.Unlock()
		s.agentMgr.SetOffline(agentID)
		s.metrics.AgentsOnline.Dec()
		s.log.Info("Agent disconnected", map[string]interface{}{"agent_id": agentID})
	}()

	for {
		var msg Message
		if err := conn.ReadJSON(&msg); err != nil {
			break
		}
		conn.SetReadDeadline(time.Now().Add(120 * time.Second))
		switch msg.Type {
		case "result":
			s.mu.RLock()
			ch, ok := s.pending[msg.CmdID]
			s.mu.RUnlock()
			if ok {
				ch <- &msg
			}
		case "file_result":
			s.mu.RLock()
			ch, ok := s.pending[msg.TransferID]
			s.mu.RUnlock()
			if ok {
				ch <- &msg
			}
		case "transfer_progress":
			// 转发下载进度到对应的 CLI
			s.mu.RLock()
			clientConn, ok := s.transferClients[msg.TransferID]
			s.mu.RUnlock()
			if ok && clientConn != nil {
				clientConn.WriteJSON(msg)
			}
		case "chunk_result":
			s.mu.RLock()
			ch, ok := s.pending[msg.TransferID]
			s.mu.RUnlock()
			if ok {
				ch <- &msg
			}
		case "file_upload":
			s.mu.Lock()
			s.files[msg.TransferID] = &msg
			s.mu.Unlock()
		case "ping":
			conn.WriteJSON(Message{Type: "pong"})
		case "resource_request":
			// Agent 请求资源下载地址，转发给所有 CLI
			go s.handleResourceRequest(conn, &msg, agentID)
		}
	}
}

// handleResourceRequest 处理资源请求（Relay 直接生成预签名 URL）
func (s *RelayServer) handleResourceRequest(agentConn *websocket.Conn, msg *Message, agentID string) {
	if s.minioClient == nil {
		agentConn.WriteJSON(Message{
			Type:       "resource_response",
			TransferID: msg.TransferID,
			Error:      "MinIO not configured",
		})
		return
	}

	// 根据资源类型生成 MinIO object key
	var objectKey string
	switch msg.ResourceType {
	case "tool":
		objectKey = fmt.Sprintf("tools/%s", getToolFilename(msg.ResourceName))
	default:
		objectKey = msg.ResourceName
	}

	// 生成预签名 URL
	ctx := context.Background()
	presignedURL, err := s.minioClient.GetPresignedDownloadURL(ctx, objectKey, 10*time.Minute)
	if err != nil {
		agentConn.WriteJSON(Message{
			Type:       "resource_response",
			TransferID: msg.TransferID,
			Error:      fmt.Sprintf("Generate presigned URL failed: %v", err),
		})
		return
	}

	s.log.Info("Resource request", map[string]interface{}{
		"agent_id": agentID, "type": msg.ResourceType, "name": msg.ResourceName,
	})

	agentConn.WriteJSON(Message{
		Type:         "resource_response",
		TransferID:   msg.TransferID,
		PresignedURL: presignedURL,
	})
}

// getToolFilename 根据工具名获取文件名
func getToolFilename(toolName string) string {
	switch toolName {
	case "7za", "7z":
		return "7za.exe"
	default:
		return toolName
	}
}

// handleClient 处理客户端的 WebSocket 连接
func (s *RelayServer) handleClient(w http.ResponseWriter, r *http.Request) {
	conn, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()

	var auth Message
	conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	if err := conn.ReadJSON(&auth); err != nil {
		conn.WriteJSON(Message{Error: "Auth timeout"})
		return
	}
	conn.SetReadDeadline(time.Time{})

	clientIP := r.RemoteAddr
	if idx := strings.LastIndex(clientIP, ":"); idx != -1 {
		clientIP = clientIP[:idx]
	}

	authenticated := false
	if auth.APIKey == s.apiKey {
		authenticated = true
		if auth.ClientKey != "" {
			name := auth.KeyName
			if name == "" {
				name = "client"
			}
			s.registerKey(auth.ClientKey, name, protocol.KeyTypeCLI, clientIP)
		}
	}
	if !authenticated && auth.ClientKey != "" && s.checkClientKey(auth.ClientKey, protocol.KeyTypeCLI) {
		authenticated = true
	}
	if !authenticated && s.auth != nil {
		if cookie, err := r.Cookie("rm_session"); err == nil {
			if _, valid := s.auth.ValidateSession(cookie.Value); valid {
				authenticated = true
			}
		}
	}
	if !authenticated && s.auth == nil {
		authenticated = true
	}

	if !authenticated {
		conn.WriteJSON(Message{Error: "Unauthorized"})
		s.metrics.AuthFailures.Inc()
		s.log.Warn("Client auth failed")
		return
	}

	s.metrics.TotalClientConn.Inc()
	s.metrics.ClientsOnline.Inc()
	conn.WriteJSON(Message{Type: "connected"})
	s.log.Info("Client connected")

	for {
		var msg Message
		if err := conn.ReadJSON(&msg); err != nil {
			break
		}
		switch msg.Type {
		case "exec":
			go s.handleExec(conn, &msg)
		case "proxy_exec":
			go s.handleProxyExec(conn, &msg)
		case "batch_exec":
			go s.handleBatchExec(conn, &msg)
		case "list_agents":
			s.mu.RLock()
			agents := make([]string, 0, len(s.agents))
			for id := range s.agents {
				agents = append(agents, id)
			}
			s.mu.RUnlock()
			conn.WriteJSON(Message{Type: "agents", Agents: agents})
		case "agents_detail":
			agentList := s.agentMgr.List()
			details := make([]map[string]interface{}, 0, len(agentList))
			for _, a := range agentList {
				s.mu.RLock()
				_, online := s.agents[a.ID]
				s.mu.RUnlock()
				if online {
					a.Status = "online"
				}
				details = append(details, map[string]interface{}{
					"id": a.ID, "name": a.Name, "group": a.Group, "tag": a.Tag, "tags": a.Tags,
					"hostname": a.Hostname, "os": a.OS, "status": a.Status,
					"connected_at": a.ConnectedAt, "last_seen_at": a.LastSeenAt,
				})
			}
			conn.WriteJSON(Message{Type: "agents_detail", Results: map[string]interface{}{"agents": details}})
		case "set_group":
			s.agentMgr.SetGroup(msg.TargetID, msg.Group)
			conn.WriteJSON(Message{Type: "result", CmdID: msg.CmdID, Result: map[string]interface{}{"success": true}})
		case "set_tag":
			s.agentMgr.SetTag(msg.TargetID, msg.Tag)
			conn.WriteJSON(Message{Type: "result", CmdID: msg.CmdID, Result: map[string]interface{}{"success": true}})
		case "add_tag":
			if len(msg.Tags) > 0 {
				s.agentMgr.AddTag(msg.TargetID, msg.Tags[0])
			}
			conn.WriteJSON(Message{Type: "result", CmdID: msg.CmdID, Result: map[string]interface{}{"success": true}})
		case "remove_tag":
			if len(msg.Tags) > 0 {
				s.agentMgr.RemoveTag(msg.TargetID, msg.Tags[0])
			}
			conn.WriteJSON(Message{Type: "result", CmdID: msg.CmdID, Result: map[string]interface{}{"success": true}})
		case "get_history":
			limit := msg.Limit
			if limit <= 0 {
				limit = 50
			}
			cmds := s.history.GetCommands(limit)
			historyData := make([]interface{}, len(cmds))
			for i, cmd := range cmds {
				historyData[i] = cmd
			}
			conn.WriteJSON(Message{Type: "history", History: historyData})
		case "file_upload":
			s.mu.Lock()
			s.files[msg.TransferID] = &msg
			s.mu.Unlock()
			conn.WriteJSON(Message{Type: "file_uploaded", TransferID: msg.TransferID})
		case "file_to_agent":
			go s.handleFileToAgent(conn, &msg)
		case "file_chunk":
			go s.handleFileChunk(conn, &msg)
		case "minio_download":
			go s.handleMinIOTransfer(conn, &msg, "minio_download")
		case "minio_upload":
			go s.handleMinIOTransfer(conn, &msg, "minio_upload")
		case "agent_update":
			go s.handleMinIOTransfer(conn, &msg, "agent_update")
		case "proxy_upload":
			go s.handleProxyFileTransfer(conn, &msg, "proxy_upload")
		case "proxy_download":
			go s.handleProxyFileTransfer(conn, &msg, "proxy_download")
		case "file_download":
			s.mu.RLock()
			file, ok := s.files[msg.TransferID]
			s.mu.RUnlock()
			if ok {
				conn.WriteJSON(Message{Type: "file_data", TransferID: msg.TransferID, Data: file.Data, Filename: file.Filename})
				s.mu.Lock()
				delete(s.files, msg.TransferID)
				s.mu.Unlock()
			} else {
				conn.WriteJSON(Message{Type: "file_not_found", TransferID: msg.TransferID})
			}
		case "ping":
			conn.WriteJSON(Message{Type: "pong"})
		case "check_update":
			go s.handleCheckUpdate(conn, &msg)
		}
	}
	s.metrics.ClientsOnline.Dec()
	s.log.Info("Client disconnected")
}

// handleCheckUpdate 处理检查更新请求
func (s *RelayServer) handleCheckUpdate(clientConn *websocket.Conn, msg *Message) {
	targetID := msg.TargetID
	if targetID == "" {
		targetID = "default"
	}

	s.mu.RLock()
	agentConn, ok := s.agents[targetID]
	s.mu.RUnlock()

	if !ok {
		clientConn.WriteJSON(Message{Type: "result", CmdID: msg.CmdID, Error: fmt.Sprintf("Agent '%s' not connected", targetID)})
		return
	}

	resultCh := make(chan *Message, 1)
	s.mu.Lock()
	s.pending[msg.CmdID] = resultCh
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		delete(s.pending, msg.CmdID)
		s.mu.Unlock()
	}()

	if err := agentConn.WriteJSON(msg); err != nil {
		clientConn.WriteJSON(Message{Type: "result", CmdID: msg.CmdID, Error: "Send to agent failed"})
		return
	}

	select {
	case result := <-resultCh:
		clientConn.WriteJSON(result)
	case <-time.After(300 * time.Second):
		clientConn.WriteJSON(Message{Type: "result", CmdID: msg.CmdID, Error: "Timeout waiting for update check"})
	}
}
