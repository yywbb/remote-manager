// Remote Relay Server
// 远程命令中转服务器
// 负责在本地终端和部署电脑之间中转命令和文件

package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"remote-manager/pkg/agent"
	"remote-manager/pkg/auth"
	"remote-manager/pkg/config"
	"remote-manager/pkg/crypto"
	"remote-manager/pkg/history"
	"remote-manager/pkg/logger"
	"remote-manager/pkg/metrics"
	minioutil "remote-manager/pkg/minio"
	"remote-manager/pkg/policy"
	"remote-manager/pkg/protocol"
)

// 使用公共协议定义
type Message = protocol.Message
type TrustedKey = protocol.TrustedKey

// RelayServer 中转服务器
type RelayServer struct {
	apiKey      string                     // API 密钥
	agents      map[string]*websocket.Conn // 已连接的 Agent
	clients     map[string]*websocket.Conn // 已连接的客户端
	pending     map[string]chan *Message   // 等待结果的命令
	files       map[string]*Message        // 待传输的文件
	trustedKeys []TrustedKey               // 受信任的公钥列表
	keysFile    string                     // 公钥存储文件
	mu          sync.RWMutex
	upgrader    websocket.Upgrader
	log         *logger.Logger        // 结构化日志
	metrics     *metrics.RelayMetrics // 监控指标
	agentMgr    *agent.Manager        // Agent 管理器
	history     *history.Store        // 历史记录
	auth        *auth.Manager         // 认证管理器
	policy      *policy.Manager       // 策略管理器
}

// NewRelayServer 创建中转服务器
func NewRelayServer(apiKey, keysFile string, log *logger.Logger) *RelayServer {
	s := &RelayServer{
		apiKey:   apiKey,
		agents:   make(map[string]*websocket.Conn),
		clients:  make(map[string]*websocket.Conn),
		pending:  make(map[string]chan *Message),
		files:    make(map[string]*Message),
		keysFile: keysFile,
		upgrader: websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return true }},
		log:      log,
		metrics:  metrics.NewRelayMetrics(),
		agentMgr: agent.NewManager("agents.json"),
		history:  history.NewStore(nil),
	}
	s.loadTrustedKeys()
	return s
}

// loadTrustedKeys 从文件加载受信任的公钥
func (s *RelayServer) loadTrustedKeys() {
	if s.keysFile == "" {
		return
	}
	data, err := os.ReadFile(s.keysFile)
	if err != nil {
		return
	}
	var keys struct {
		Keys []TrustedKey `json:"keys"`
	}
	json.Unmarshal(data, &keys)
	s.trustedKeys = keys.Keys
	s.log.Info("Loaded trusted keys", map[string]interface{}{"count": len(s.trustedKeys)})
}

// saveTrustedKeys 保存受信任的公钥到文件
func (s *RelayServer) saveTrustedKeys() {
	if s.keysFile == "" {
		return
	}
	data, _ := json.MarshalIndent(map[string]interface{}{"keys": s.trustedKeys}, "", "  ")
	os.WriteFile(s.keysFile, data, 0600)
}

// checkClientKey 验证客户端公钥是否受信任（需匹配类型）
func (s *RelayServer) checkClientKey(key, keyType string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, k := range s.trustedKeys {
		if k.Key == key && k.Type == keyType {
			return true
		}
	}
	return false
}

// registerKey 注册新的客户端公钥（区分类型，记录 IP）
func (s *RelayServer) registerKey(key, name, keyType, ip string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, k := range s.trustedKeys {
		if k.Key == key && k.Type == keyType {
			return
		}
	}
	s.trustedKeys = append(s.trustedKeys, TrustedKey{
		Key: key, Name: name, Type: keyType, IP: ip, CreatedAt: time.Now().Format("2006-01-02 15:04:05"),
	})
	s.saveTrustedKeys()
	s.log.Info("Registered key", map[string]interface{}{"name": name, "type": keyType, "ip": ip, "key_prefix": key[:16]})
}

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

	// 获取客户端 IP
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

	// 注册 Agent 信息
	s.agentMgr.Register(&agent.Info{
		ID:       agentID,
		Hostname: auth.Hostname,
		OS:       auth.OS,
		Arch:     auth.Arch,
		Version:  auth.Version,
		Group:    auth.Group,
		Tags:     auth.Tags,
	})

	s.metrics.TotalAgentConn.Inc()
	s.metrics.AgentsOnline.Inc()
	conn.WriteJSON(Message{Type: "connected", AgentID: agentID})
	s.log.Info("Agent connected", map[string]interface{}{"agent_id": agentID, "hostname": auth.Hostname})

	// 设置读取超时和 Pong 处理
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
		// 收到消息后重置读取超时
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
		case "chunk_result":
			// 分片结果，TransferID 格式为 "transferID-chunkIndex"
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
		}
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

	// 获取客户端 IP
	clientIP := r.RemoteAddr
	if idx := strings.LastIndex(clientIP, ":"); idx != -1 {
		clientIP = clientIP[:idx]
	}

	authenticated := false
	// 1. 检查 API Key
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
	// 2. 检查已注册的客户端密钥（必须是 CLI 类型）
	if !authenticated && auth.ClientKey != "" && s.checkClientKey(auth.ClientKey, protocol.KeyTypeCLI) {
		authenticated = true
	}
	// 3. 检查 Web UI 登录 session（通过 Cookie）
	if !authenticated && s.auth != nil {
		if cookie, err := r.Cookie("rm_session"); err == nil {
			if _, valid := s.auth.ValidateSession(cookie.Value); valid {
				authenticated = true
			}
		}
	}
	// 4. 未启用认证时，允许所有连接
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
			// 代理执行：通过跳板机 Agent 转发命令到目标 Agent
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
					"id": a.ID, "name": a.Name, "group": a.Group, "tags": a.Tags,
					"hostname": a.Hostname, "os": a.OS, "status": a.Status,
					"connected_at": a.ConnectedAt, "last_seen_at": a.LastSeenAt,
				})
			}
			conn.WriteJSON(Message{Type: "agents_detail", Results: map[string]interface{}{"agents": details}})
		case "set_group":
			s.agentMgr.SetGroup(msg.TargetID, msg.Group)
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
			// 直接转发文件给 Agent
			go s.handleFileToAgent(conn, &msg)
		case "file_chunk":
			// 分片传输
			go s.handleFileChunk(conn, &msg)
		case "minio_download":
			// MinIO 文件下载指令转发给 Agent
			go s.handleMinIOTransfer(conn, &msg, "minio_download")
		case "minio_upload":
			// MinIO 文件上传指令转发给 Agent
			go s.handleMinIOTransfer(conn, &msg, "minio_upload")
		case "agent_update":
			// Agent 更新指令转发给 Agent
			go s.handleMinIOTransfer(conn, &msg, "agent_update")
		case "proxy_upload":
			// 代理上传：转发给跳板机 Agent 处理
			go s.handleProxyFileTransfer(conn, &msg, "proxy_upload")
		case "proxy_download":
			// 代理下载：转发给跳板机 Agent 处理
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
		}
	}
	s.metrics.ClientsOnline.Dec()
	s.log.Info("Client disconnected")
}

// handleExec 处理命令执行请求，转发给 Agent 并等待结果
func (s *RelayServer) handleExec(clientConn *websocket.Conn, msg *Message) {
	startTime := time.Now()
	s.metrics.CommandsTotal.Inc()

	targetID := msg.TargetID
	if targetID == "" {
		targetID = "default"
	}

	// 策略检查
	if s.policy != nil && s.policy.IsEnabled() {
		checkResult := s.policy.Check(targetID, msg.Cmd)
		// 记录审计日志
		s.policy.Audit(targetID, "", msg.Cmd, checkResult, checkResult.Allowed)

		if !checkResult.Allowed {
			s.metrics.CommandsFailed.Inc()
			s.log.Warn("Command blocked by policy", map[string]interface{}{
				"agent_id": targetID,
				"command":  msg.Cmd,
				"reason":   checkResult.DenyReason,
			})
			clientConn.WriteJSON(Message{
				Type:  "result",
				CmdID: msg.CmdID,
				Error: fmt.Sprintf("命令被安全策略拦截: %s", checkResult.DenyReason),
			})
			return
		}

		if checkResult.AuditRequired {
			s.log.Info("High-risk command executed", map[string]interface{}{
				"agent_id": targetID,
				"command":  msg.Cmd,
			})
		}
	}

	s.mu.RLock()
	agentConn, ok := s.agents[targetID]
	s.mu.RUnlock()

	if !ok {
		s.metrics.CommandsFailed.Inc()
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

	err := agentConn.WriteJSON(Message{Type: "exec", CmdID: msg.CmdID, Cmd: msg.Cmd, Cwd: msg.Cwd, Timeout: msg.Timeout})
	if err != nil {
		s.metrics.CommandsFailed.Inc()
		clientConn.WriteJSON(Message{Type: "result", CmdID: msg.CmdID, Error: "Send to agent failed"})
		return
	}

	timeout := msg.Timeout
	if timeout <= 0 {
		timeout = 60
	}
	select {
	case result := <-resultCh:
		latency := float64(time.Since(startTime).Milliseconds())
		s.metrics.CommandLatency.Observe(latency)
		success := result.Error == ""
		if !success {
			s.metrics.CommandsFailed.Inc()
		} else {
			s.metrics.CommandsSuccess.Inc()
		}
		// 记录命令历史
		record := &history.CommandRecord{
			ID:        msg.CmdID,
			AgentID:   targetID,
			Command:   msg.Cmd,
			Cwd:       msg.Cwd,
			StartTime: startTime,
			EndTime:   time.Now(),
			Duration:  time.Since(startTime).Milliseconds(),
			Success:   success,
		}
		if result.Result != nil {
			if rc, ok := result.Result["returncode"].(float64); ok {
				record.ReturnCode = int(rc)
			}
			if stdout, ok := result.Result["stdout"].(string); ok {
				record.Stdout = stdout
			}
			if stderr, ok := result.Result["stderr"].(string); ok {
				record.Stderr = stderr
			}
		}
		if result.Error != "" {
			record.Error = result.Error
		}
		s.history.AddCommand(record)
		clientConn.WriteJSON(result)
	case <-time.After(time.Duration(timeout+5) * time.Second):
		s.metrics.CommandsFailed.Inc()
		// 记录超时命令
		s.history.AddCommand(&history.CommandRecord{
			ID:        msg.CmdID,
			AgentID:   targetID,
			Command:   msg.Cmd,
			StartTime: startTime,
			EndTime:   time.Now(),
			Duration:  time.Since(startTime).Milliseconds(),
			Success:   false,
			Error:     "Timeout",
		})
		clientConn.WriteJSON(Message{Type: "result", CmdID: msg.CmdID, Error: "Timeout"})
	}
}

// handleProxyExec 处理代理执行请求
// 客户端发送 proxy_exec 消息，Relay 转发给跳板机 Agent，Agent 再转发到目标 Agent
func (s *RelayServer) handleProxyExec(clientConn *websocket.Conn, msg *Message) {
	startTime := time.Now()
	s.metrics.CommandsTotal.Inc()

	// 跳板机 Agent ID（第一跳）
	jumpAgentID := msg.TargetID
	if jumpAgentID == "" {
		jumpAgentID = "default"
	}

	s.log.Info("Proxy exec request", map[string]interface{}{
		"jump_agent":   jumpAgentID,
		"proxy_target": msg.ProxyTarget,
		"proxy_server": msg.ProxyServer,
		"command":      msg.Cmd,
	})

	s.mu.RLock()
	agentConn, ok := s.agents[jumpAgentID]
	s.mu.RUnlock()

	if !ok {
		s.metrics.CommandsFailed.Inc()
		clientConn.WriteJSON(Message{
			Type:  "result",
			CmdID: msg.CmdID,
			Error: fmt.Sprintf("Jump agent '%s' not connected", jumpAgentID),
		})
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

	// 转发代理执行请求给跳板机 Agent
	proxyMsg := Message{
		Type:        "proxy_exec",
		CmdID:       msg.CmdID,
		Cmd:         msg.Cmd,
		Cwd:         msg.Cwd,
		Timeout:     msg.Timeout,
		ProxyTarget: msg.ProxyTarget,
		ProxyServer: msg.ProxyServer,
		ProxyKey:    msg.ProxyKey,
	}

	if err := agentConn.WriteJSON(proxyMsg); err != nil {
		s.metrics.CommandsFailed.Inc()
		clientConn.WriteJSON(Message{
			Type:  "result",
			CmdID: msg.CmdID,
			Error: "Send to jump agent failed",
		})
		return
	}

	timeout := msg.Timeout
	if timeout <= 0 {
		timeout = 60
	}

	select {
	case result := <-resultCh:
		latency := float64(time.Since(startTime).Milliseconds())
		s.metrics.CommandLatency.Observe(latency)
		if result.Error != "" {
			s.metrics.CommandsFailed.Inc()
		} else {
			s.metrics.CommandsSuccess.Inc()
		}
		clientConn.WriteJSON(result)
	case <-time.After(time.Duration(timeout+10) * time.Second):
		s.metrics.CommandsFailed.Inc()
		clientConn.WriteJSON(Message{
			Type:  "result",
			CmdID: msg.CmdID,
			Error: "Proxy execution timeout",
		})
	}
}

// handleProxyFileTransfer 处理代理文件传输请求
// 转发给跳板机 Agent，由其处理与内网 Agent 的文件传输
func (s *RelayServer) handleProxyFileTransfer(clientConn *websocket.Conn, msg *Message, msgType string) {
	// 跳板机 Agent ID
	jumpAgentID := msg.TargetID
	if jumpAgentID == "" {
		jumpAgentID = "default"
	}

	s.log.Info("Proxy file transfer", map[string]interface{}{
		"type":         msgType,
		"jump_agent":   jumpAgentID,
		"proxy_target": msg.ProxyTarget,
		"filename":     msg.Filename,
	})

	s.mu.RLock()
	agentConn, ok := s.agents[jumpAgentID]
	s.mu.RUnlock()

	if !ok {
		clientConn.WriteJSON(Message{
			Type:       "file_result",
			TransferID: msg.TransferID,
			Error:      fmt.Sprintf("Jump agent '%s' not connected", jumpAgentID),
		})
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

	// 转发代理文件传输请求给跳板机 Agent
	proxyMsg := Message{
		Type:        msgType,
		TransferID:  msg.TransferID,
		Filename:    msg.Filename,
		DestPath:    msg.DestPath,
		ProxyTarget: msg.ProxyTarget,
		ProxyServer: msg.ProxyServer,
		ProxyKey:    msg.ProxyKey,
		MinioBucket: msg.MinioBucket,
		MinioKey:    msg.MinioKey,
	}

	if err := agentConn.WriteJSON(proxyMsg); err != nil {
		clientConn.WriteJSON(Message{
			Type:       "file_result",
			TransferID: msg.TransferID,
			Error:      "Send to jump agent failed",
		})
		return
	}

	// 等待结果（文件传输可能需要较长时间）
	select {
	case result := <-resultCh:
		clientConn.WriteJSON(result)
	case <-time.After(5 * time.Minute):
		clientConn.WriteJSON(Message{
			Type:       "file_result",
			TransferID: msg.TransferID,
			Error:      "Proxy file transfer timeout",
		})
	}
}

// handleFileToAgent 直接转发文件给 Agent
func (s *RelayServer) handleFileToAgent(clientConn *websocket.Conn, msg *Message) {
	targetID := msg.TargetID
	if targetID == "" {
		targetID = "default"
	}

	// 安全检查：限制文件大小 (100MB)
	if len(msg.Data) > 100*1024*1024*4/3 { // base64 编码后的大小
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

	// 注册等待结果
	resultCh := make(chan *Message, 1)
	s.mu.Lock()
	s.pending[msg.TransferID] = resultCh
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.pending, msg.TransferID)
		s.mu.Unlock()
	}()

	// 转发给 Agent（设置写入超时）
	agentConn.SetWriteDeadline(time.Now().Add(120 * time.Second))
	err := agentConn.WriteJSON(Message{
		Type:       "save_file",
		TransferID: msg.TransferID,
		Filename:   msg.Filename,
		Data:       msg.Data,
		Cmd:        msg.Cmd, // 目标路径
	})
	agentConn.SetWriteDeadline(time.Time{}) // 清除超时
	if err != nil {
		clientConn.WriteJSON(Message{Type: "file_result", TransferID: msg.TransferID, Error: "Send to agent failed: " + err.Error()})
		return
	}

	// 等待 Agent 返回结果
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

	// 注册等待结果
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

	// 转发给 Agent
	agentConn.SetWriteDeadline(time.Now().Add(60 * time.Second))
	err := agentConn.WriteJSON(Message{
		Type:        "save_chunk",
		TransferID:  msg.TransferID,
		Filename:    msg.Filename,
		Data:        msg.Data,
		Cmd:         msg.Cmd,
		ChunkIndex:  msg.ChunkIndex,
		TotalChunks: msg.TotalChunks,
		TotalSize:   msg.TotalSize,
		ChunkSize:   msg.ChunkSize,
	})
	agentConn.SetWriteDeadline(time.Time{})
	if err != nil {
		clientConn.WriteJSON(Message{Type: "chunk_result", TransferID: chunkID, Error: "Send to agent failed: " + err.Error()})
		return
	}

	// 等待 Agent 返回结果
	select {
	case result := <-resultCh:
		clientConn.WriteJSON(result)
	case <-time.After(60 * time.Second):
		clientConn.WriteJSON(Message{Type: "chunk_result", TransferID: chunkID, Error: "Timeout"})
	}
}

// handleMinIOTransfer 处理 MinIO 传输请求，转发给 Agent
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

	// 注册等待结果
	resultCh := make(chan *Message, 1)
	s.mu.Lock()
	s.pending[msg.TransferID] = resultCh
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.pending, msg.TransferID)
		s.mu.Unlock()
	}()

	// 转发给 Agent
	agentConn.SetWriteDeadline(time.Now().Add(30 * time.Second))
	err := agentConn.WriteJSON(Message{
		Type:        msgType,
		TransferID:  msg.TransferID,
		MinioBucket: msg.MinioBucket,
		MinioKey:    msg.MinioKey,
		DestPath:    msg.DestPath,
		Cmd:         msg.Cmd,
		Filename:    msg.Filename,
		TotalSize:   msg.TotalSize,
	})
	agentConn.SetWriteDeadline(time.Time{})
	if err != nil {
		clientConn.WriteJSON(Message{Type: "file_result", TransferID: msg.TransferID, Error: "Send to agent failed: " + err.Error()})
		return
	}

	s.log.Info("MinIO transfer forwarded", map[string]interface{}{
		"type":     msgType,
		"agent_id": targetID,
		"key":      msg.MinioKey,
	})

	// 等待 Agent 返回结果（大文件需要更长超时）
	select {
	case result := <-resultCh:
		clientConn.WriteJSON(result)
	case <-time.After(300 * time.Second):
		clientConn.WriteJSON(Message{Type: "file_result", TransferID: msg.TransferID, Error: "Timeout"})
	}
}

// handleBatchExec 批量执行命令
func (s *RelayServer) handleBatchExec(clientConn *websocket.Conn, msg *Message) {
	targetIDs := msg.TargetIDs
	if len(targetIDs) == 0 {
		clientConn.WriteJSON(Message{Type: "batch_result", CmdID: msg.CmdID, Error: "No targets specified"})
		return
	}

	results := make(map[string]interface{})
	var resultsMu sync.Mutex
	var wg sync.WaitGroup

	for _, targetID := range targetIDs {
		wg.Add(1)
		go func(tid string) {
			defer wg.Done()

			s.mu.RLock()
			agentConn, ok := s.agents[tid]
			s.mu.RUnlock()

			if !ok {
				resultsMu.Lock()
				results[tid] = map[string]interface{}{"error": "Agent not connected"}
				resultsMu.Unlock()
				return
			}

			cmdID := msg.CmdID + "-" + tid
			resultCh := make(chan *Message, 1)
			s.mu.Lock()
			s.pending[cmdID] = resultCh
			s.mu.Unlock()
			defer func() {
				s.mu.Lock()
				delete(s.pending, cmdID)
				s.mu.Unlock()
			}()

			err := agentConn.WriteJSON(Message{Type: "exec", CmdID: cmdID, Cmd: msg.Cmd, Cwd: msg.Cwd, Timeout: msg.Timeout})
			if err != nil {
				resultsMu.Lock()
				results[tid] = map[string]interface{}{"error": "Send failed"}
				resultsMu.Unlock()
				return
			}

			timeout := msg.Timeout
			if timeout <= 0 {
				timeout = 60
			}
			select {
			case result := <-resultCh:
				resultsMu.Lock()
				results[tid] = result.Result
				resultsMu.Unlock()
			case <-time.After(time.Duration(timeout+5) * time.Second):
				resultsMu.Lock()
				results[tid] = map[string]interface{}{"error": "Timeout"}
				resultsMu.Unlock()
			}
		}(targetID)
	}

	wg.Wait()
	clientConn.WriteJSON(Message{Type: "batch_result", CmdID: msg.CmdID, Results: results})
}

// 使用公共配置
type ServerConfig = config.RelayConfig

func main() {
	configFile := flag.String("config", "config.json", "Config file")
	port := flag.Int("port", 0, "Port")
	apiKey := flag.String("key", "", "API Key")
	keysFile := flag.String("keys", "", "Trusted keys file")
	logFile := flag.String("log", "", "Log file")
	jsonLog := flag.Bool("json-log", false, "Use JSON log format")
	tlsEnabled := flag.Bool("tls", false, "Enable TLS/HTTPS")
	tlsCert := flag.String("tls-cert", "", "TLS certificate file")
	tlsKey := flag.String("tls-key", "", "TLS private key file")
	authEnabled := flag.Bool("auth", false, "Enable Web UI authentication")
	flag.Parse()

	cfg, err := config.LoadRelayConfig(*configFile)
	if err != nil {
		fmt.Printf("Failed to load config: %v\n", err)
		os.Exit(1)
	}

	// 设置日志
	logPath := *logFile
	if logPath == "" {
		logPath = cfg.LogFile
	}
	var logOutput io.Writer = os.Stdout
	if logPath != "" {
		f, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
		if err != nil {
			fmt.Printf("Warning: Cannot open log file %s: %v\n", logPath, err)
		} else {
			logOutput = io.MultiWriter(os.Stdout, f)
		}
	}
	log := logger.New(&logger.Config{
		Level:    logger.INFO,
		Output:   logOutput,
		JSONMode: *jsonLog,
	})

	if *port == 0 {
		*port = cfg.Port
	}
	if *apiKey == "" {
		*apiKey = cfg.Key
	}
	if *keysFile == "" {
		*keysFile = cfg.KeysFile
	}
	if *apiKey == "" {
		*apiKey, err = crypto.GenerateAPIKey()
		if err != nil {
			log.Errorf("Failed to generate API key: %v", err)
			os.Exit(1)
		}
		log.Info("Generated API Key", map[string]interface{}{"key": *apiKey})
	}

	server := NewRelayServer(*apiKey, *keysFile, log)

	// 初始化认证
	useAuth := *authEnabled || cfg.Auth.Enabled
	authMgr := auth.NewManager(&auth.Config{
		Enabled:    useAuth,
		UsersFile:  cfg.Auth.UsersFile,
		SessionTTL: cfg.Auth.SessionTTL,
	})
	server.auth = authMgr
	if useAuth {
		log.Info("Authentication enabled", map[string]interface{}{"users_file": cfg.Auth.UsersFile})
	}

	// 初始化策略管理器
	policyMgr, err := policy.NewManager(policy.Config{
		Enabled:     cfg.Policy.Enabled,
		PolicyFile:  cfg.Policy.PolicyFile,
		AuditFile:   cfg.Policy.AuditFile,
		MaxAuditLog: cfg.Policy.MaxAuditLog,
	})
	if err != nil {
		log.Errorf("Failed to initialize policy manager: %v", err)
	} else {
		server.policy = policyMgr
		if cfg.Policy.Enabled {
			log.Info("Command policy enabled", map[string]interface{}{"policy_file": cfg.Policy.PolicyFile})
		}
	}

	http.HandleFunc("/ws/agent", server.handleAgent)
	http.HandleFunc("/ws/client", server.handleClient)
	http.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("OK")) })
	http.HandleFunc("/metrics", server.metrics.Handler())

	// 认证路由
	http.HandleFunc("/api/login", authMgr.LoginHandler)
	http.HandleFunc("/api/logout", authMgr.LogoutHandler)
	http.HandleFunc("/api/me", authMgr.Middleware(authMgr.MeHandler))

	// API 路由（需要认证）
	http.HandleFunc("/api/agents", authMgr.Middleware(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		agentList := server.agentMgr.List()
		details := make([]map[string]interface{}, 0, len(agentList))
		for _, a := range agentList {
			server.mu.RLock()
			_, online := server.agents[a.ID]
			server.mu.RUnlock()
			status := a.Status
			if online {
				status = "online"
			}
			details = append(details, map[string]interface{}{
				"id": a.ID, "name": a.Name, "group": a.Group, "tags": a.Tags,
				"hostname": a.Hostname, "os": a.OS, "status": status,
				"connected_at": a.ConnectedAt, "last_seen_at": a.LastSeenAt,
			})
		}
		json.NewEncoder(w).Encode(map[string]interface{}{"agents": details})
	}))

	http.HandleFunc("/api/history", authMgr.Middleware(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		limit := 50
		if l := r.URL.Query().Get("limit"); l != "" {
			fmt.Sscanf(l, "%d", &limit)
		}
		cmds := server.history.GetCommands(limit)
		json.NewEncoder(w).Encode(map[string]interface{}{"history": cmds})
	}))

	// 工具管理 API - 获取可用工具列表
	http.HandleFunc("/api/tools", authMgr.Middleware(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// 从 MinIO 读取工具配置
		minioCfg := cfg.MinIO
		if minioCfg.Endpoint == "" {
			json.NewEncoder(w).Encode(map[string]interface{}{"error": "MinIO not configured"})
			return
		}
		minioClient, err := minioutil.NewClient(minioCfg)
		if err != nil {
			json.NewEncoder(w).Encode(map[string]interface{}{"error": err.Error()})
			return
		}
		ctx := context.Background()
		data, err := minioClient.DownloadToMemory(ctx, "tools/tools.json")
		if err != nil {
			json.NewEncoder(w).Encode(map[string]interface{}{"error": "Failed to load tools config: " + err.Error()})
			return
		}
		var toolsConfig map[string]interface{}
		json.Unmarshal(data, &toolsConfig)
		json.NewEncoder(w).Encode(toolsConfig)
	}))

	// 工具管理 API - 在指定 Agent 上安装工具
	http.HandleFunc("/api/tools/install", authMgr.Middleware(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method != "POST" {
			json.NewEncoder(w).Encode(map[string]interface{}{"error": "Method not allowed"})
			return
		}
		var req struct {
			AgentID  string `json:"agent_id"`
			ToolName string `json:"tool_name"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			json.NewEncoder(w).Encode(map[string]interface{}{"error": "Invalid request"})
			return
		}
		// 通过 WebSocket 发送安装命令到 Agent
		server.mu.RLock()
		conn, ok := server.agents[req.AgentID]
		server.mu.RUnlock()
		if !ok {
			json.NewEncoder(w).Encode(map[string]interface{}{"error": "Agent not found or offline"})
			return
		}
		cmdID := fmt.Sprintf("tools-install-%d", time.Now().UnixNano())
		msg := Message{
			Type:  "exec",
			CmdID: cmdID,
			Cmd:   "tools install " + req.ToolName,
		}
		if err := conn.WriteJSON(msg); err != nil {
			json.NewEncoder(w).Encode(map[string]interface{}{"error": "Failed to send command"})
			return
		}
		json.NewEncoder(w).Encode(map[string]interface{}{"success": true, "cmd_id": cmdID, "message": "Install command sent"})
	}))

	// 工具管理 API - 在指定 Agent 上删除工具
	http.HandleFunc("/api/tools/remove", authMgr.Middleware(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method != "POST" {
			json.NewEncoder(w).Encode(map[string]interface{}{"error": "Method not allowed"})
			return
		}
		var req struct {
			AgentID  string `json:"agent_id"`
			ToolName string `json:"tool_name"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			json.NewEncoder(w).Encode(map[string]interface{}{"error": "Invalid request"})
			return
		}
		server.mu.RLock()
		conn, ok := server.agents[req.AgentID]
		server.mu.RUnlock()
		if !ok {
			json.NewEncoder(w).Encode(map[string]interface{}{"error": "Agent not found or offline"})
			return
		}
		cmdID := fmt.Sprintf("tools-remove-%d", time.Now().UnixNano())
		msg := Message{
			Type:  "exec",
			CmdID: cmdID,
			Cmd:   "tools remove " + req.ToolName,
		}
		if err := conn.WriteJSON(msg); err != nil {
			json.NewEncoder(w).Encode(map[string]interface{}{"error": "Failed to send command"})
			return
		}
		json.NewEncoder(w).Encode(map[string]interface{}{"success": true, "cmd_id": cmdID, "message": "Remove command sent"})
	}))

	// 工具管理 API - 获取指定 Agent 的已安装工具
	http.HandleFunc("/api/tools/status", authMgr.Middleware(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		agentID := r.URL.Query().Get("agent_id")
		if agentID == "" {
			json.NewEncoder(w).Encode(map[string]interface{}{"error": "agent_id required"})
			return
		}
		server.mu.RLock()
		conn, ok := server.agents[agentID]
		server.mu.RUnlock()
		if !ok {
			json.NewEncoder(w).Encode(map[string]interface{}{"error": "Agent not found or offline"})
			return
		}
		cmdID := fmt.Sprintf("tools-status-%d", time.Now().UnixNano())
		msg := Message{
			Type:  "exec",
			CmdID: cmdID,
			Cmd:   "tools status",
		}
		if err := conn.WriteJSON(msg); err != nil {
			json.NewEncoder(w).Encode(map[string]interface{}{"error": "Failed to send command"})
			return
		}
		json.NewEncoder(w).Encode(map[string]interface{}{"success": true, "cmd_id": cmdID, "message": "Status command sent"})
	}))

	// 文件下载服务
	http.HandleFunc("/download/", func(w http.ResponseWriter, r *http.Request) {
		filename := r.URL.Path[len("/download/"):]
		if filename == "" || strings.Contains(filename, "..") {
			http.Error(w, "Invalid filename", http.StatusBadRequest)
			return
		}
		filepath := "downloads/" + filename
		http.ServeFile(w, r, filepath)
	})

	// Web UI 静态文件
	webDir := "web"
	if _, err := os.Stat(webDir); err == nil {
		fs := http.FileServer(http.Dir(webDir))
		http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			// 对于 SPA，所有非文件请求都返回 index.html
			path := r.URL.Path
			if path == "/" || !strings.Contains(path, ".") {
				http.ServeFile(w, r, webDir+"/index.html")
				return
			}
			fs.ServeHTTP(w, r)
		})
		log.Info("Web UI enabled", map[string]interface{}{"dir": webDir})
	} else {
		// 没有 web 目录时显示简单状态页
		http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			server.mu.RLock()
			agents := make([]string, 0)
			for id := range server.agents {
				agents = append(agents, id)
			}
			server.mu.RUnlock()
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprintf(w, "<html><head><title>Relay Server</title></head><body>")
			fmt.Fprintf(w, "<h1>Relay Server</h1><p>Online Agents: %d</p><ul>", len(agents))
			for _, id := range agents {
				fmt.Fprintf(w, "<li>%s</li>", id)
			}
			fmt.Fprintf(w, "</ul></body></html>")
		})
	}

	addr := fmt.Sprintf(":%d", *port)

	// 合并命令行参数和配置文件的 TLS 设置
	useTLS := *tlsEnabled || cfg.TLS.Enabled
	certFile := *tlsCert
	keyFile := *tlsKey
	if certFile == "" {
		certFile = cfg.TLS.CertFile
	}
	if keyFile == "" {
		keyFile = cfg.TLS.KeyFile
	}

	if useTLS {
		if certFile == "" || keyFile == "" {
			log.Errorf("TLS enabled but certificate or key file not specified")
			os.Exit(1)
		}
		log.Info("Relay Server starting with TLS", map[string]interface{}{
			"port": *port, "api_key": *apiKey, "cert": certFile,
		})
		if err := http.ListenAndServeTLS(addr, certFile, keyFile, nil); err != nil {
			log.Errorf("Server failed: %v", err)
			os.Exit(1)
		}
	} else {
		log.Info("Relay Server starting", map[string]interface{}{"port": *port, "api_key": *apiKey})
		if err := http.ListenAndServe(addr, nil); err != nil {
			log.Errorf("Server failed: %v", err)
			os.Exit(1)
		}
	}
}
