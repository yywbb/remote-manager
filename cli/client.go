// Client 结构和基础方法

package main

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"remote-manager/pkg/config"
	"remote-manager/pkg/crypto"
	minioutil "remote-manager/pkg/minio"
	"remote-manager/pkg/protocol"
)

// 使用公共协议定义
type Message = protocol.Message

// Client 客户端结构
type Client struct {
	serverURL    string
	apiKey       string
	clientKey    string
	targetID     string
	conn         *websocket.Conn
	dialer       *websocket.Dialer
	localCwd     string
	remoteCwd    string // 远程当前目录
	agentBaseDir string // Agent 安装目录（安全边界）
	pending      map[string]chan *Message
	progress     map[string]chan *Message // 进度消息通道
	mu           sync.Mutex
	wsMu         sync.Mutex // websocket 写入锁
	minioClient  *minioutil.Client
	minioCfg     config.MinIOConfig
	scanner      *bufio.Scanner // 用于用户输入确认
	// 代理链路设置
	proxyEnabled bool   // 是否启用代理模式
	proxyJump    string // 跳板机 Agent ID
	proxyServer  string // 目标 Relay 服务器地址
	proxyTarget  string // 目标 Agent ID
	proxyKey     string // 目标服务器认证密钥
}

// NewClient 创建客户端实例
func NewClient(serverURL, apiKey, clientKey, targetID string, minioCfg config.MinIOConfig) *Client {
	cwd, _ := os.Getwd()
	return &Client{
		serverURL: serverURL,
		apiKey:    apiKey,
		clientKey: clientKey,
		targetID:  targetID,
		localCwd:  cwd,
		pending:   make(map[string]chan *Message),
		progress:  make(map[string]chan *Message),
		minioCfg:  minioCfg,
	}
}

// initMinIO 初始化 MinIO 客户端
func (c *Client) initMinIO() error {
	if c.minioClient != nil {
		return nil
	}
	client, err := minioutil.NewClient(c.minioCfg)
	if err != nil {
		return err
	}
	c.minioClient = client
	return client.EnsureBucket(context.Background())
}

// Connect 连接到中转服务器
func (c *Client) Connect() error {
	wsURL := strings.Replace(c.serverURL, "http://", "ws://", 1)
	wsURL = strings.Replace(wsURL, "https://", "wss://", 1)
	wsURL += "/ws/client"

	dialer := c.dialer
	if dialer == nil {
		dialer = websocket.DefaultDialer
	}
	conn, _, err := dialer.Dial(wsURL, nil)
	if err != nil {
		return err
	}
	c.conn = conn

	c.writeJSON(Message{APIKey: c.apiKey, ClientKey: c.clientKey, KeyName: "cli"})

	var resp Message
	if err := conn.ReadJSON(&resp); err != nil {
		conn.Close()
		return err
	}
	if resp.Error != "" {
		conn.Close()
		return fmt.Errorf("%s", resp.Error)
	}

	go c.receiveLoop()
	return nil
}

// writeJSON 线程安全的 JSON 写入
func (c *Client) writeJSON(v interface{}) error {
	c.wsMu.Lock()
	defer c.wsMu.Unlock()
	return c.conn.WriteJSON(v)
}

// receiveLoop 接收消息循环
func (c *Client) receiveLoop() {
	for {
		var msg Message
		if err := c.conn.ReadJSON(&msg); err != nil {
			return
		}
		switch msg.Type {
		case "result":
			c.mu.Lock()
			ch, ok := c.pending[msg.CmdID]
			c.mu.Unlock()
			if ok {
				ch <- &msg
			}
		case "agents":
			fmt.Println("\nOnline Agents:")
			for _, id := range msg.Agents {
				fmt.Printf("  - %s\n", id)
			}
			if len(msg.Agents) == 0 {
				fmt.Println("  (none)")
			}
		case "file_data":
			c.mu.Lock()
			ch, ok := c.pending[msg.TransferID]
			c.mu.Unlock()
			if ok {
				ch <- &msg
			}
		case "file_not_found":
			c.mu.Lock()
			ch, ok := c.pending[msg.TransferID]
			c.mu.Unlock()
			if ok {
				ch <- &Message{Error: "File not found"}
			}
		case "file_result":
			c.mu.Lock()
			ch, ok := c.pending[msg.TransferID]
			c.mu.Unlock()
			if ok {
				ch <- &msg
			}
		case "transfer_progress":
			// 收到进度消息，转发到进度通道
			c.mu.Lock()
			ch, ok := c.progress[msg.TransferID]
			c.mu.Unlock()
			if ok {
				select {
				case ch <- &msg:
				default:
				}
			}
		case "chunk_result":
			c.mu.Lock()
			ch, ok := c.pending[msg.TransferID]
			c.mu.Unlock()
			if ok {
				ch <- &msg
			}
		}
	}
}

// Execute 执行远程命令
func (c *Client) Execute(cmd string, timeout int) (*Message, error) {
	cmdID, _ := crypto.GenerateCmdID()

	resultCh := make(chan *Message, 1)
	c.mu.Lock()
	c.pending[cmdID] = resultCh
	c.mu.Unlock()

	defer func() {
		c.mu.Lock()
		delete(c.pending, cmdID)
		c.mu.Unlock()
	}()

	err := c.writeJSON(Message{
		Type: "exec", CmdID: cmdID, Cmd: cmd, TargetID: c.targetID, Timeout: timeout,
	})
	if err != nil {
		return nil, err
	}

	select {
	case result := <-resultCh:
		return result, nil
	case <-time.After(time.Duration(timeout+10) * time.Second):
		return nil, fmt.Errorf("timeout")
	}
}

// ProxyExecute 通过跳板机代理执行远程命令
func (c *Client) ProxyExecute(cmd string, timeout int, jumpAgentID, proxyServer, proxyTarget, proxyKey string) (*Message, error) {
	cmdID, _ := crypto.GenerateCmdID()

	resultCh := make(chan *Message, 1)
	c.mu.Lock()
	c.pending[cmdID] = resultCh
	c.mu.Unlock()

	defer func() {
		c.mu.Lock()
		delete(c.pending, cmdID)
		c.mu.Unlock()
	}()

	err := c.writeJSON(Message{
		Type:        "proxy_exec",
		CmdID:       cmdID,
		Cmd:         cmd,
		TargetID:    jumpAgentID,
		ProxyServer: proxyServer,
		ProxyTarget: proxyTarget,
		ProxyKey:    proxyKey,
		Timeout:     timeout,
	})
	if err != nil {
		return nil, err
	}

	select {
	case result := <-resultCh:
		return result, nil
	case <-time.After(time.Duration(timeout+15) * time.Second):
		return nil, fmt.Errorf("proxy timeout")
	}
}

// ListAgents 列出在线 Agent
func (c *Client) ListAgents() error {
	return c.writeJSON(Message{Type: "list_agents"})
}

// CheckUpdate 检查远程 Agent 更新
func (c *Client) CheckUpdate() error {
	cmdID, _ := crypto.GenerateCmdID()

	resultCh := make(chan *Message, 1)
	c.mu.Lock()
	c.pending[cmdID] = resultCh
	c.mu.Unlock()

	defer func() {
		c.mu.Lock()
		delete(c.pending, cmdID)
		c.mu.Unlock()
	}()

	err := c.writeJSON(Message{
		Type:     "check_update",
		CmdID:    cmdID,
		TargetID: c.targetID,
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
			if stdout, ok := result.Result["stdout"].(string); ok && stdout != "" {
				fmt.Print(stdout)
			}
			if stderr, ok := result.Result["stderr"].(string); ok && stderr != "" {
				fmt.Printf("[stderr] %s", stderr)
			}
		}
		return nil
	case <-time.After(300 * time.Second): // 给下载留足够时间
		return fmt.Errorf("timeout")
	}
}

// UpdateAgent 更新远程 Agent
