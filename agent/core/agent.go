// Package core 提供 Agent 核心功能
package core

import (
	"bytes"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/gorilla/websocket"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/transform"

	"remote-manager/pkg/archive"
	"remote-manager/pkg/command"
	"remote-manager/pkg/protocol"
	"remote-manager/pkg/proxy"
	"remote-manager/pkg/updater"
)

// Message 使用公共协议定义
type Message = protocol.Message

// RuntimeConfig 运行时配置
type RuntimeConfig struct {
	ServerURL    string
	APIKey       string
	ClientKey    string
	AgentID      string
	Tag          string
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
	Config       *RuntimeConfig
	Conn         *websocket.Conn
	dialer       *websocket.Dialer
	ConnMu       sync.Mutex
	Cwd          string
	Chunks       map[string]*ChunkInfo
	ChunksMu     sync.Mutex
	Archiver     *archive.Archiver
	ProxyMgr     *proxy.Manager
	ProxyTargets map[string]*proxy.ProxyTarget
	CmdHandler   *command.Handler
	// 资源请求等待
	ResourcePending   map[string]chan *Message
	ResourcePendingMu sync.Mutex
	UpdateScheduler   *updater.Scheduler
}

// NewAgent 创建代理实例
func NewAgent(cfg *RuntimeConfig, proxyTargets map[string]*proxy.ProxyTarget) *Agent {
	hostname, _ := os.Hostname()
	cwd, _ := os.Getwd()
	return &Agent{
		Config:          cfg,
		Cwd:             cwd,
		Chunks:          make(map[string]*ChunkInfo),
		Archiver:        archive.NewArchiver(),
		ProxyMgr:        proxy.NewManager(cfg.AgentID, hostname),
		ProxyTargets:    proxyTargets,
		CmdHandler:      command.NewHandler(cwd),
		ResourcePending: make(map[string]chan *Message),
	}
}

// RequestResource 请求资源下载地址（向 CLI 请求预签名 URL）
func (a *Agent) RequestResource(resourceType, resourceName string, timeout time.Duration) (string, error) {
	requestID := fmt.Sprintf("res_%d", time.Now().UnixNano())

	resultCh := make(chan *Message, 1)
	a.ResourcePendingMu.Lock()
	a.ResourcePending[requestID] = resultCh
	a.ResourcePendingMu.Unlock()
	defer func() {
		a.ResourcePendingMu.Lock()
		delete(a.ResourcePending, requestID)
		a.ResourcePendingMu.Unlock()
	}()

	// 发送资源请求
	err := a.WriteJSON(Message{
		Type:         "resource_request",
		TransferID:   requestID,
		ResourceType: resourceType,
		ResourceName: resourceName,
	})
	if err != nil {
		return "", fmt.Errorf("send request failed: %v", err)
	}

	// 等待响应
	select {
	case resp := <-resultCh:
		if resp.Error != "" {
			return "", fmt.Errorf("%s", resp.Error)
		}
		if resp.PresignedURL == "" {
			return "", fmt.Errorf("no presigned URL in response")
		}
		return resp.PresignedURL, nil
	case <-time.After(timeout):
		return "", fmt.Errorf("request timeout")
	}
}

// HandleResourceResponse 处理资源响应
func (a *Agent) HandleResourceResponse(msg *Message) {
	a.ResourcePendingMu.Lock()
	ch, ok := a.ResourcePending[msg.TransferID]
	a.ResourcePendingMu.Unlock()
	if ok {
		ch <- msg
	}
}

// WriteJSON 安全写入 JSON 消息
func (a *Agent) WriteJSON(msg interface{}) error {
	a.ConnMu.Lock()
	defer a.ConnMu.Unlock()
	if a.Conn == nil {
		return fmt.Errorf("connection closed")
	}
	a.Conn.SetWriteDeadline(time.Now().Add(30 * time.Second))
	err := a.Conn.WriteJSON(msg)
	a.Conn.SetWriteDeadline(time.Time{})
	return err
}

// ResolvePath 解析相对路径为绝对路径
func (a *Agent) ResolvePath(path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	if a.Cwd != "" {
		return filepath.Join(a.Cwd, path)
	}
	return path
}

// GbkToUtf8 GBK 编码转 UTF-8
func GbkToUtf8(s []byte) string {
	reader := transform.NewReader(bytes.NewReader(s), simplifiedchinese.GBK.NewDecoder())
	d, _ := io.ReadAll(reader)
	return string(d)
}

// ExecuteCommand 执行系统命令（跨平台）
func (a *Agent) ExecuteCommand(cmd string, cwd string, timeout int) map[string]interface{} {
	workDir := cwd
	if workDir == "" {
		workDir = a.Cwd
	}

	var c *exec.Cmd
	if runtime.GOOS == "windows" {
		c = exec.Command("cmd", "/c", cmd)
	} else {
		c = exec.Command("/bin/sh", "-c", cmd)
	}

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
		stdoutStr := stdout.String()
		stderrStr := stderr.String()
		if runtime.GOOS == "windows" {
			stdoutStr = GbkToUtf8(stdout.Bytes())
			stderrStr = GbkToUtf8(stderr.Bytes())
		}

		result := map[string]interface{}{
			"success":    err == nil,
			"stdout":     stdoutStr,
			"stderr":     stderrStr,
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

// Connect 连接到中转服务器
func (a *Agent) Connect() error {
	serverURL := a.Config.ServerURL
	serverURL = strings.Replace(serverURL, "http://", "ws://", 1)
	serverURL = strings.Replace(serverURL, "https://", "wss://", 1)
	wsURL := serverURL + "/ws/agent"

	u, err := url.Parse(wsURL)
	if err != nil {
		return err
	}
	dialer := a.dialer
	if dialer == nil {
		dialer = &websocket.Dialer{HandshakeTimeout: 10 * time.Second}
	}
	conn, _, err := dialer.Dial(u.String(), nil)
	if err != nil {
		return err
	}
	a.Conn = conn

	hostname, _ := os.Hostname()
	authMap := map[string]interface{}{
		"agent_id":   a.Config.AgentID,
		"tag":        a.Config.Tag,
		"api_key":    a.Config.APIKey,
		"client_key": a.Config.ClientKey,
		"hostname":   hostname,
		"os":         runtime.GOOS,
		"arch":       runtime.GOARCH,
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
		return fmt.Errorf("%s", resp.Error)
	}

	// 首次连接（或重连）成功后，立即检查更新
	if a.UpdateScheduler != nil {
		go a.UpdateScheduler.CheckAndUpdate()
	}

	return nil
}

// Run 运行代理主循环
func (a *Agent) Run(handleMessage func(*Agent, Message)) {
	fmt.Println("============================================================")
	fmt.Println("  Remote Agent (WebSocket)")
	fmt.Printf("  Server: %s\n", a.Config.ServerURL)
	fmt.Printf("  Agent ID: %s\n", a.Config.AgentID)
	fmt.Println("============================================================")

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sigChan
		fmt.Println("\nStopping Agent...")
		if a.Conn != nil {
			a.Conn.Close()
		}
		os.Exit(0)
	}()

	for {
		fmt.Println("Connecting...")
		if err := a.Connect(); err != nil {
			fmt.Printf("[Connection failed] %v\n", err)
			fmt.Printf("  Retry in %d seconds...\n", a.Config.ReconnectSec)
			time.Sleep(time.Duration(a.Config.ReconnectSec) * time.Second)
			continue
		}
		fmt.Println("[Connected] Waiting for commands...")

		go func() {
			ticker := time.NewTicker(30 * time.Second)
			defer ticker.Stop()
			for range ticker.C {
				if a.Conn == nil {
					return
				}
				a.WriteJSON(Message{Type: "ping"})
			}
		}()

		for {
			var msg Message
			if err := a.Conn.ReadJSON(&msg); err != nil {
				fmt.Printf("[Disconnected] %v\n", err)
				os.Stdout.Sync()
				break
			}
			handleMessage(a, msg)
		}
		a.Conn = nil
		fmt.Printf("  Reconnecting in %d seconds...\n", a.Config.ReconnectSec)
		time.Sleep(time.Duration(a.Config.ReconnectSec) * time.Second)
	}
}

// GetLocalIPs 获取本机局域网 IP 列表
func GetLocalIPs() []string {
	var ips []string
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return ips
	}
	for _, addr := range addrs {
		if ipNet, ok := addr.(*net.IPNet); ok && !ipNet.IP.IsLoopback() {
			if ipNet.IP.To4() != nil {
				ips = append(ips, ipNet.IP.String())
			}
		}
	}
	return ips
}

// GetPublicIP 获取公网 IP
func GetPublicIP() string {
	services := []string{
		"https://ifconfig.me/ip",
		"https://api.ipify.org",
		"https://ipinfo.io/ip",
	}
	client := &http.Client{Timeout: 5 * time.Second}
	for _, svc := range services {
		resp, err := client.Get(svc)
		if err != nil {
			continue
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			continue
		}
		ip := strings.TrimSpace(string(body))
		if ip != "" {
			return ip
		}
	}
	return "无法获取"
}
