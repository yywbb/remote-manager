// RelayServer 核心结构和基础方法

package main

import (
	"encoding/json"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"remote-manager/pkg/agent"
	"remote-manager/pkg/auth"
	"remote-manager/pkg/config"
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
	apiKey          string
	agents          map[string]*websocket.Conn
	clients         map[string]*websocket.Conn
	pending         map[string]chan *Message
	files           map[string]*Message
	transferClients map[string]*websocket.Conn // TransferID -> CLI 连接（用于进度广播）
	trustedKeys     []TrustedKey
	keysFile        string
	mu              sync.RWMutex
	upgrader        websocket.Upgrader
	log             *logger.Logger
	metrics         *metrics.RelayMetrics
	agentMgr        *agent.Manager
	history         *history.Store
	auth            *auth.Manager
	policy          *policy.Manager
	minioCfg        config.MinIOConfig
	minioClient     *minioutil.Client
	versionRegistry *VersionRegistry
}

// NewRelayServer 创建中转服务器
func NewRelayServer(apiKey, keysFile string, log *logger.Logger, minioCfg config.MinIOConfig) *RelayServer {
	s := &RelayServer{
		apiKey:          apiKey,
		agents:          make(map[string]*websocket.Conn),
		clients:         make(map[string]*websocket.Conn),
		pending:         make(map[string]chan *Message),
		files:           make(map[string]*Message),
		transferClients: make(map[string]*websocket.Conn),
		keysFile:        keysFile,
		upgrader:        websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return true }},
		log:             log,
		metrics:         metrics.NewRelayMetrics(),
		agentMgr:        agent.NewManager("agents.json"),
		history:         history.NewStore(nil),
		minioCfg:        minioCfg,
	}
	s.loadTrustedKeys()
	s.initMinIO()
	s.initVersionRegistry()
	return s
}

// initMinIO 初始化 MinIO 客户端
func (s *RelayServer) initMinIO() {
	client, err := minioutil.NewClient(s.minioCfg)
	if err != nil {
		s.log.Warn("MinIO init failed", map[string]interface{}{"error": err.Error()})
		return
	}
	s.minioClient = client
	s.log.Info("MinIO client initialized", map[string]interface{}{"endpoint": s.minioCfg.Endpoint})
}

// initVersionRegistry 初始化版本注册表
func (s *RelayServer) initVersionRegistry() error {
	registry, err := LoadVersionRegistry("versions.json")
	if err != nil {
		s.log.Warn("Failed to load version registry", map[string]interface{}{"error": err.Error()})
		// 使用空注册表，不阻止服务启动
		s.versionRegistry = &VersionRegistry{
			ComponentRegistry: ComponentRegistry{
				Releases: make(map[string]*Release),
			},
		}
		return nil
	}
	s.versionRegistry = registry
	s.log.Info("Version registry loaded", map[string]interface{}{"latest": registry.LatestVersion})
	return nil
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

// checkClientKey 验证客户端公钥是否受信任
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

// registerKey 注册新的客户端公钥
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

// RegisterRoutes 注册版本管理路由
func (s *RelayServer) RegisterRoutes() {
	http.HandleFunc("/api/version/check", s.handleVersionCheck)
	http.HandleFunc("/api/version/reload", s.handleVersionReload)
	http.HandleFunc("/api/version/update", s.handleVersionUpdate)
}
