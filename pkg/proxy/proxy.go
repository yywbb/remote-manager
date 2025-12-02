// Package proxy 实现 Agent 代理功能
// 允许一个 Agent 作为代理连接到另一个 Agent（通过另一个 Relay 服务器）
package proxy

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"remote-manager/pkg/protocol"

	"github.com/gorilla/websocket"
)

// ProxyTarget 代理目标配置
type ProxyTarget struct {
	ID        string `json:"id"`         // 目标 Agent ID
	Server    string `json:"server"`     // 目标 Relay 服务器地址
	APIKey    string `json:"api_key"`    // 认证密钥
	ClientKey string `json:"client_key"` // 客户端密钥
}

// Client 代理客户端，用于连接到其他 Relay 服务器并与其 Agent 通信
type Client struct {
	mu       sync.RWMutex
	target   *ProxyTarget
	conn     *websocket.Conn
	pending  map[string]chan *protocol.Message
	isAgent  bool // true 表示作为 Agent 连接，false 表示作为 Client 连接
	agentID  string
	hostname string
}

// NewClient 创建代理客户端
func NewClient(target *ProxyTarget, agentID, hostname string) *Client {
	return &Client{
		target:   target,
		pending:  make(map[string]chan *protocol.Message),
		isAgent:  false, // 作为 Client 连接到目标 Relay
		agentID:  agentID,
		hostname: hostname,
	}
}

// Connect 连接到目标 Relay 服务器
func (c *Client) Connect(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.conn != nil {
		return nil // 已连接
	}

	serverURL := c.target.Server
	serverURL = strings.Replace(serverURL, "http://", "ws://", 1)
	serverURL = strings.Replace(serverURL, "https://", "wss://", 1)

	var wsURL string
	if c.isAgent {
		wsURL = serverURL + "/ws/agent"
	} else {
		wsURL = serverURL + "/ws/client"
	}

	u, err := url.Parse(wsURL)
	if err != nil {
		return fmt.Errorf("parse url failed: %w", err)
	}

	dialer := websocket.Dialer{HandshakeTimeout: 10 * time.Second}
	conn, _, err := dialer.DialContext(ctx, u.String(), nil)
	if err != nil {
		return fmt.Errorf("dial failed: %w", err)
	}

	// 发送认证信息
	authMsg := map[string]interface{}{
		"agent_id":   c.agentID,
		"api_key":    c.target.APIKey,
		"client_key": c.target.ClientKey,
		"hostname":   c.hostname,
		"os":         "proxy",
		"version":    "1.0.0",
	}
	if err := conn.WriteJSON(authMsg); err != nil {
		conn.Close()
		return fmt.Errorf("auth failed: %w", err)
	}

	// 读取认证响应
	var resp protocol.Message
	conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	if err := conn.ReadJSON(&resp); err != nil {
		conn.Close()
		return fmt.Errorf("read auth response failed: %w", err)
	}
	conn.SetReadDeadline(time.Time{})

	if resp.Error != "" {
		conn.Close()
		return fmt.Errorf("auth error: %s", resp.Error)
	}

	c.conn = conn

	// 启动消息接收循环
	go c.readLoop()

	return nil
}

// readLoop 消息接收循环
func (c *Client) readLoop() {
	defer func() {
		c.mu.Lock()
		if c.conn != nil {
			c.conn.Close()
			c.conn = nil
		}
		c.mu.Unlock()
	}()

	for {
		c.mu.RLock()
		conn := c.conn
		c.mu.RUnlock()

		if conn == nil {
			return
		}

		var msg protocol.Message
		if err := conn.ReadJSON(&msg); err != nil {
			return
		}

		// 处理结果消息
		switch msg.Type {
		case "result":
			c.mu.RLock()
			ch, ok := c.pending[msg.CmdID]
			c.mu.RUnlock()
			if ok {
				select {
				case ch <- &msg:
				default:
				}
			}
		case "file_result":
			c.mu.RLock()
			ch, ok := c.pending[msg.TransferID]
			c.mu.RUnlock()
			if ok {
				select {
				case ch <- &msg:
				default:
				}
			}
		case "pong":
			// 心跳响应，忽略
		}
	}
}

// Close 关闭连接
func (c *Client) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.conn != nil {
		err := c.conn.Close()
		c.conn = nil
		return err
	}
	return nil
}

// IsConnected 检查是否已连接
func (c *Client) IsConnected() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.conn != nil
}

// Execute 执行远程命令
func (c *Client) Execute(ctx context.Context, targetID, cmdID, cmd, cwd string, timeout int) (*protocol.Message, error) {
	c.mu.RLock()
	conn := c.conn
	c.mu.RUnlock()

	if conn == nil {
		return nil, fmt.Errorf("not connected")
	}

	// 创建结果通道
	resultCh := make(chan *protocol.Message, 1)
	c.mu.Lock()
	c.pending[cmdID] = resultCh
	c.mu.Unlock()

	defer func() {
		c.mu.Lock()
		delete(c.pending, cmdID)
		c.mu.Unlock()
	}()

	// 发送执行命令
	msg := protocol.Message{
		Type:     "exec",
		CmdID:    cmdID,
		TargetID: targetID,
		Cmd:      cmd,
		Cwd:      cwd,
		Timeout:  timeout,
	}

	c.mu.Lock()
	err := conn.WriteJSON(msg)
	c.mu.Unlock()

	if err != nil {
		return nil, fmt.Errorf("send command failed: %w", err)
	}

	// 等待结果
	if timeout <= 0 {
		timeout = 60
	}

	select {
	case result := <-resultCh:
		return result, nil
	case <-time.After(time.Duration(timeout+5) * time.Second):
		return nil, fmt.Errorf("command timeout after %ds", timeout+5)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// ListAgents 获取目标服务器上的 Agent 列表
func (c *Client) ListAgents(ctx context.Context) ([]string, error) {
	c.mu.RLock()
	conn := c.conn
	c.mu.RUnlock()

	if conn == nil {
		return nil, fmt.Errorf("not connected")
	}

	// 创建结果通道
	cmdID := fmt.Sprintf("list-%d", time.Now().UnixNano())
	resultCh := make(chan *protocol.Message, 1)
	c.mu.Lock()
	c.pending[cmdID] = resultCh
	c.mu.Unlock()

	defer func() {
		c.mu.Lock()
		delete(c.pending, cmdID)
		c.mu.Unlock()
	}()

	// 发送列表请求
	msg := protocol.Message{
		Type:  "list_agents",
		CmdID: cmdID,
	}

	c.mu.Lock()
	err := conn.WriteJSON(msg)
	c.mu.Unlock()

	if err != nil {
		return nil, fmt.Errorf("send list_agents failed: %w", err)
	}

	select {
	case result := <-resultCh:
		return result.Agents, nil
	case <-time.After(10 * time.Second):
		return nil, fmt.Errorf("list_agents timeout")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Ping 发送心跳
func (c *Client) Ping() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.conn == nil {
		return fmt.Errorf("not connected")
	}

	return c.conn.WriteJSON(protocol.Message{Type: "ping"})
}

// UploadFile 上传文件到目标 Agent
// transferID: 传输唯一标识
// targetID: 目标 Agent ID
// filename: 文件名
// destPath: 目标路径
// data: 文件内容（base64 编码）
func (c *Client) UploadFile(ctx context.Context, transferID, targetID, filename, destPath, data string, timeout int) (*protocol.Message, error) {
	c.mu.RLock()
	conn := c.conn
	c.mu.RUnlock()

	if conn == nil {
		return nil, fmt.Errorf("not connected")
	}

	resultCh := make(chan *protocol.Message, 1)
	c.mu.Lock()
	c.pending[transferID] = resultCh
	c.mu.Unlock()

	defer func() {
		c.mu.Lock()
		delete(c.pending, transferID)
		c.mu.Unlock()
	}()

	// 发送文件保存请求
	msg := protocol.Message{
		Type:       "file_to_agent",
		TransferID: transferID,
		TargetID:   targetID,
		Filename:   filename,
		Cmd:        destPath, // 目标路径
		Data:       data,
	}

	c.mu.Lock()
	err := conn.WriteJSON(msg)
	c.mu.Unlock()

	if err != nil {
		return nil, fmt.Errorf("send file failed: %w", err)
	}

	if timeout <= 0 {
		timeout = 120
	}

	select {
	case result := <-resultCh:
		return result, nil
	case <-time.After(time.Duration(timeout) * time.Second):
		return nil, fmt.Errorf("upload timeout after %ds", timeout)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// DownloadFile 从目标 Agent 下载文件
// transferID: 传输唯一标识
// targetID: 目标 Agent ID
// remotePath: 远程文件路径
func (c *Client) DownloadFile(ctx context.Context, transferID, targetID, remotePath string, timeout int) (*protocol.Message, error) {
	c.mu.RLock()
	conn := c.conn
	c.mu.RUnlock()

	if conn == nil {
		return nil, fmt.Errorf("not connected")
	}

	resultCh := make(chan *protocol.Message, 1)
	c.mu.Lock()
	c.pending[transferID] = resultCh
	c.mu.Unlock()

	defer func() {
		c.mu.Lock()
		delete(c.pending, transferID)
		c.mu.Unlock()
	}()

	// 发送文件读取请求（使用 exec 执行 cat 命令获取 base64 内容）
	msg := protocol.Message{
		Type:     "exec",
		CmdID:    transferID,
		TargetID: targetID,
		Cmd:      fmt.Sprintf("base64_file %s", remotePath), // 特殊命令：读取文件并 base64 编码
		Timeout:  timeout,
	}

	c.mu.Lock()
	err := conn.WriteJSON(msg)
	c.mu.Unlock()

	if err != nil {
		return nil, fmt.Errorf("request file failed: %w", err)
	}

	if timeout <= 0 {
		timeout = 120
	}

	select {
	case result := <-resultCh:
		return result, nil
	case <-time.After(time.Duration(timeout) * time.Second):
		return nil, fmt.Errorf("download timeout after %ds", timeout)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Manager 代理连接管理器，管理多个代理目标的连接
type Manager struct {
	mu       sync.RWMutex
	clients  map[string]*Client // key = target server address
	agentID  string
	hostname string
}

// NewManager 创建代理管理器
func NewManager(agentID, hostname string) *Manager {
	return &Manager{
		clients:  make(map[string]*Client),
		agentID:  agentID,
		hostname: hostname,
	}
}

// GetOrConnect 获取或创建到目标服务器的连接
func (m *Manager) GetOrConnect(ctx context.Context, target *ProxyTarget) (*Client, error) {
	key := target.Server

	m.mu.RLock()
	client, ok := m.clients[key]
	m.mu.RUnlock()

	if ok && client.IsConnected() {
		return client, nil
	}

	// 创建新连接
	m.mu.Lock()
	// 再次检查（double-check locking）
	if client, ok := m.clients[key]; ok && client.IsConnected() {
		m.mu.Unlock()
		return client, nil
	}

	client = NewClient(target, m.agentID+"-proxy", m.hostname)
	m.clients[key] = client
	m.mu.Unlock()

	if err := client.Connect(ctx); err != nil {
		return nil, err
	}

	return client, nil
}

// Close 关闭所有代理连接
func (m *Manager) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()

	for _, client := range m.clients {
		client.Close()
	}
	m.clients = make(map[string]*Client)
}

// CloseTarget 关闭指定目标的连接
func (m *Manager) CloseTarget(server string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if client, ok := m.clients[server]; ok {
		client.Close()
		delete(m.clients, server)
	}
}
