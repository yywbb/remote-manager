// Remote Relay Server
// 远程命令中转服务器
// 负责在本地终端和部署电脑之间中转命令和文件

package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// Message WebSocket 消息格式
type Message struct {
	Type       string                 `json:"type"`
	CmdID      string                 `json:"cmd_id,omitempty"`
	Cmd        string                 `json:"cmd,omitempty"`
	Cwd        string                 `json:"cwd,omitempty"`
	Timeout    int                    `json:"timeout,omitempty"`
	Result     map[string]interface{} `json:"result,omitempty"`
	TransferID string                 `json:"transfer_id,omitempty"`
	Data       string                 `json:"data,omitempty"`
	Filename   string                 `json:"filename,omitempty"`
	AgentID    string                 `json:"agent_id,omitempty"`
	TargetID   string                 `json:"target_id,omitempty"`
	APIKey     string                 `json:"api_key,omitempty"`
	ClientKey  string                 `json:"client_key,omitempty"`
	KeyName    string                 `json:"key_name,omitempty"`
	Agents     []string               `json:"agents,omitempty"`
	Error      string                 `json:"error,omitempty"`
}

// TrustedKey 受信任的客户端公钥
type TrustedKey struct {
	Key       string `json:"key"`
	Name      string `json:"name"`
	CreatedAt string `json:"created_at"`
}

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
}

// NewRelayServer 创建中转服务器
func NewRelayServer(apiKey, keysFile string) *RelayServer {
	s := &RelayServer{
		apiKey:   apiKey,
		agents:   make(map[string]*websocket.Conn),
		clients:  make(map[string]*websocket.Conn),
		pending:  make(map[string]chan *Message),
		files:    make(map[string]*Message),
		keysFile: keysFile,
		upgrader: websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return true }},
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
	var keys struct{ Keys []TrustedKey `json:"keys"` }
	json.Unmarshal(data, &keys)
	s.trustedKeys = keys.Keys
	log.Printf("Loaded %d trusted keys", len(s.trustedKeys))
}

// saveTrustedKeys 保存受信任的公钥到文件
func (s *RelayServer) saveTrustedKeys() {
	if s.keysFile == "" {
		return
	}
	data, _ := json.MarshalIndent(map[string]interface{}{"keys": s.trustedKeys}, "", "  ")
	os.WriteFile(s.keysFile, data, 0600)
}

// checkClientKey 验证客户端公钥是否受信任
func (s *RelayServer) checkClientKey(key string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, k := range s.trustedKeys {
		if k.Key == key {
			return true
		}
	}
	return false
}

// registerKey 注册新的客户端公钥
func (s *RelayServer) registerKey(key, name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, k := range s.trustedKeys {
		if k.Key == key {
			return
		}
	}
	s.trustedKeys = append(s.trustedKeys, TrustedKey{
		Key: key, Name: name, CreatedAt: time.Now().Format("2006-01-02 15:04:05"),
	})
	s.saveTrustedKeys()
	log.Printf("Registered key: %s (%s...)", name, key[:16])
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

	authenticated := false
	if auth.APIKey == s.apiKey {
		authenticated = true
		if auth.ClientKey != "" {
			name := auth.KeyName
			if name == "" {
				name = auth.AgentID
			}
			s.registerKey(auth.ClientKey, name)
		}
	} else if auth.ClientKey != "" && s.checkClientKey(auth.ClientKey) {
		authenticated = true
	}

	if !authenticated {
		conn.WriteJSON(Message{Error: "Unauthorized"})
		return
	}

	agentID := auth.AgentID
	if agentID == "" {
		agentID = "default"
	}

	s.mu.Lock()
	s.agents[agentID] = conn
	s.mu.Unlock()

	conn.WriteJSON(Message{Type: "connected", AgentID: agentID})
	log.Printf("[Agent] Connected: %s", agentID)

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
		log.Printf("[Agent] Disconnected: %s", agentID)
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

	authenticated := false
	if auth.APIKey == s.apiKey {
		authenticated = true
		if auth.ClientKey != "" {
			name := auth.KeyName
			if name == "" {
				name = "client"
			}
			s.registerKey(auth.ClientKey, name)
		}
	} else if auth.ClientKey != "" && s.checkClientKey(auth.ClientKey) {
		authenticated = true
	}

	if !authenticated {
		conn.WriteJSON(Message{Error: "Unauthorized"})
		return
	}

	conn.WriteJSON(Message{Type: "connected"})
	log.Printf("[Client] Connected")

	for {
		var msg Message
		if err := conn.ReadJSON(&msg); err != nil {
			break
		}
		switch msg.Type {
		case "exec":
			go s.handleExec(conn, &msg)
		case "list_agents":
			s.mu.RLock()
			agents := make([]string, 0, len(s.agents))
			for id := range s.agents {
				agents = append(agents, id)
			}
			s.mu.RUnlock()
			conn.WriteJSON(Message{Type: "agents", Agents: agents})
		case "file_upload":
			s.mu.Lock()
			s.files[msg.TransferID] = &msg
			s.mu.Unlock()
			conn.WriteJSON(Message{Type: "file_uploaded", TransferID: msg.TransferID})
		case "file_to_agent":
			// 直接转发文件给 Agent
			go s.handleFileToAgent(conn, &msg)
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
	log.Printf("[Client] Disconnected")
}

// handleExec 处理命令执行请求，转发给 Agent 并等待结果
func (s *RelayServer) handleExec(clientConn *websocket.Conn, msg *Message) {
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

	err := agentConn.WriteJSON(Message{Type: "exec", CmdID: msg.CmdID, Cmd: msg.Cmd, Cwd: msg.Cwd, Timeout: msg.Timeout})
	if err != nil {
		clientConn.WriteJSON(Message{Type: "result", CmdID: msg.CmdID, Error: "Send to agent failed"})
		return
	}

	timeout := msg.Timeout
	if timeout <= 0 {
		timeout = 60
	}
	select {
	case result := <-resultCh:
		clientConn.WriteJSON(result)
	case <-time.After(time.Duration(timeout+5) * time.Second):
		clientConn.WriteJSON(Message{Type: "result", CmdID: msg.CmdID, Error: "Timeout"})
	}
}

// handleFileToAgent 直接转发文件给 Agent
func (s *RelayServer) handleFileToAgent(clientConn *websocket.Conn, msg *Message) {
	targetID := msg.TargetID
	if targetID == "" {
		targetID = "default"
	}

	// 安全检查：限制文件大小 (50MB)
	if len(msg.Data) > 50*1024*1024*4/3 { // base64 编码后的大小
		clientConn.WriteJSON(Message{Type: "file_result", TransferID: msg.TransferID, Error: "File too large (max 50MB)"})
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

// generateKey 生成随机 API Key
func generateKey() string {
	const charset = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	b := make([]byte, 32)
	seed := uint64(time.Now().UnixNano())
	for i := range b {
		seed = seed*1103515245 + 12345
		b[i] = charset[(seed>>16)%uint64(len(charset))]
	}
	return string(b)
}

// ServerConfig 服务器配置
type ServerConfig struct {
	Port     int    `json:"port"`
	Key      string `json:"key"`
	KeysFile string `json:"keys_file"`
	LogFile  string `json:"log_file"`
}

// loadServerConfig 加载配置文件
func loadServerConfig(file string) *ServerConfig {
	cfg := &ServerConfig{Port: 8850, KeysFile: "trusted_keys.json"}
	data, err := os.ReadFile(file)
	if err != nil {
		return cfg
	}
	json.Unmarshal(data, cfg)
	return cfg
}

func main() {
	configFile := flag.String("config", "config.json", "Config file")
	port := flag.Int("port", 0, "Port")
	apiKey := flag.String("key", "", "API Key")
	keysFile := flag.String("keys", "", "Trusted keys file")
	logFile := flag.String("log", "", "Log file")
	flag.Parse()

	cfg := loadServerConfig(*configFile)

	// 设置日志文件
	logPath := *logFile
	if logPath == "" {
		logPath = cfg.LogFile
	}
	if logPath != "" {
		f, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
		if err != nil {
			log.Printf("Warning: Cannot open log file %s: %v", logPath, err)
		} else {
			log.SetOutput(f)
			log.Printf("Logging to %s", logPath)
		}
	}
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
		*apiKey = generateKey()
		log.Printf("Generated API Key: %s", *apiKey)
	}

	server := NewRelayServer(*apiKey, *keysFile)

	http.HandleFunc("/ws/agent", server.handleAgent)
	http.HandleFunc("/ws/client", server.handleClient)
	http.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("OK")) })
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

	addr := fmt.Sprintf(":%d", *port)
	log.Printf("Relay Server starting on port %d", *port)
	log.Printf("API Key: %s", *apiKey)
	log.Fatal(http.ListenAndServe(addr, nil))
}
