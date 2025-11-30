// Remote CLI
// 远程命令行客户端，通过中转服务器控制远程 Agent

package main

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

// getExeDir 获取可执行文件所在目录
func getExeDir() string {
	exe, err := os.Executable()
	if err != nil {
		return "."
	}
	return filepath.Dir(exe)
}

// AppConfig 配置文件结构
type AppConfig struct {
	Server  string `json:"server"`
	Key     string `json:"key"`
	KeyFile string `json:"keyfile"`
	Target  string `json:"target"`
}

// loadConfig 加载配置文件
func loadConfig(configFile string) *AppConfig {
	config := &AppConfig{
		Server:  "http://localhost:8850",
		KeyFile: ".cli_key",
		Target:  "default",
	}
	data, err := os.ReadFile(configFile)
	if err != nil {
		return config
	}
	json.Unmarshal(data, config)
	return config
}

// loadOrCreateKey 加载或创建客户端公钥
func loadOrCreateKey(keyFile string) string {
	if data, err := os.ReadFile(keyFile); err == nil {
		key := strings.TrimSpace(string(data))
		if len(key) >= 32 {
			return key
		}
	}
	const charset = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	b := make([]byte, 32)
	seed := uint64(time.Now().UnixNano())
	for i := range b {
		seed = seed*1103515245 + 12345
		b[i] = charset[(seed>>16)%uint64(len(charset))]
	}
	key := string(b)
	os.WriteFile(keyFile, []byte(key), 0600)
	fmt.Printf("Generated client key: %s\n", key)
	return key
}

// Message WebSocket 消息格式
type Message struct {
	Type       string                 `json:"type"`
	CmdID      string                 `json:"cmd_id,omitempty"`
	Cmd        string                 `json:"cmd,omitempty"`
	Cwd        string                 `json:"cwd,omitempty"`
	Timeout    int                    `json:"timeout,omitempty"`
	Result     map[string]interface{} `json:"result,omitempty"`
	TransferID string                 `json:"transfer_id,omitempty"`
	TargetID   string                 `json:"target_id,omitempty"`
	Data       string                 `json:"data,omitempty"`
	Filename   string                 `json:"filename,omitempty"`
	APIKey     string                 `json:"api_key,omitempty"`
	ClientKey  string                 `json:"client_key,omitempty"`
	KeyName    string                 `json:"key_name,omitempty"`
	Agents     []string               `json:"agents,omitempty"`
	Error      string                 `json:"error,omitempty"`
}

// Client 客户端结构
type Client struct {
	serverURL string
	apiKey    string
	clientKey string
	targetID  string
	conn      *websocket.Conn
	localCwd  string
	pending   map[string]chan *Message
	mu        sync.Mutex
}

// NewClient 创建客户端实例
func NewClient(serverURL, apiKey, clientKey, targetID string) *Client {
	cwd, _ := os.Getwd()
	return &Client{
		serverURL: serverURL,
		apiKey:    apiKey,
		clientKey: clientKey,
		targetID:  targetID,
		localCwd:  cwd,
		pending:   make(map[string]chan *Message),
	}
}

// Connect 连接到中转服务器
func (c *Client) Connect() error {
	wsURL := strings.Replace(c.serverURL, "http://", "ws://", 1)
	wsURL = strings.Replace(wsURL, "https://", "wss://", 1)
	wsURL += "/ws/client"

	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		return err
	}
	c.conn = conn

	conn.WriteJSON(Message{APIKey: c.apiKey, ClientKey: c.clientKey, KeyName: "cli"})

	var resp Message
	if err := conn.ReadJSON(&resp); err != nil {
		conn.Close()
		return err
	}
	if resp.Error != "" {
		conn.Close()
		return fmt.Errorf(resp.Error)
	}

	go c.receiveLoop()
	return nil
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
		}
	}
}

// Execute 执行远程命令
func (c *Client) Execute(cmd string, timeout int) (*Message, error) {
	cmdID := uuid.New().String()[:8]

	resultCh := make(chan *Message, 1)
	c.mu.Lock()
	c.pending[cmdID] = resultCh
	c.mu.Unlock()

	defer func() {
		c.mu.Lock()
		delete(c.pending, cmdID)
		c.mu.Unlock()
	}()

	err := c.conn.WriteJSON(Message{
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

// ListAgents 列出在线 Agent
func (c *Client) ListAgents() error {
	return c.conn.WriteJSON(Message{Type: "list_agents"})
}

// Upload 上传文件到远程
func (c *Client) Upload(localPath, remotePath string) error {
	if !filepath.IsAbs(localPath) {
		localPath = filepath.Join(c.localCwd, localPath)
	}
	data, err := os.ReadFile(localPath)
	if err != nil {
		return err
	}

	// 安全检查：限制文件大小 (50MB)
	if len(data) > 50*1024*1024 {
		return fmt.Errorf("file too large (max 50MB)")
	}

	transferID := uuid.New().String()[:8]

	// 注册等待结果
	resultCh := make(chan *Message, 1)
	c.mu.Lock()
	c.pending[transferID] = resultCh
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.pending, transferID)
		c.mu.Unlock()
	}()

	// 直接发送文件给 Agent
	err = c.conn.WriteJSON(Message{
		Type:       "file_to_agent",
		TransferID: transferID,
		TargetID:   c.targetID,
		Filename:   filepath.Base(localPath),
		Data:       base64.StdEncoding.EncodeToString(data),
		Cmd:        remotePath, // 目标路径
	})
	if err != nil {
		return err
	}

	// 等待结果
	select {
	case result := <-resultCh:
		if result.Error != "" {
			return fmt.Errorf(result.Error)
		}
		if result.Result != nil {
			if stdout, ok := result.Result["stdout"].(string); ok {
				fmt.Print(stdout)
			}
		}
		return nil
	case <-time.After(120 * time.Second):
		return fmt.Errorf("upload timeout")
	}
}

// Download 从远程下载文件
func (c *Client) Download(remotePath, localPath string) error {
	transferID := uuid.New().String()[:8]
	result, err := c.Execute(fmt.Sprintf("__send_file__ %s %s", remotePath, transferID), 120)
	if err != nil {
		return err
	}
	if result.Error != "" {
		return fmt.Errorf(result.Error)
	}
	time.Sleep(500 * time.Millisecond)

	resultCh := make(chan *Message, 1)
	c.mu.Lock()
	c.pending[transferID] = resultCh
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.pending, transferID)
		c.mu.Unlock()
	}()

	c.conn.WriteJSON(Message{Type: "file_download", TransferID: transferID})

	select {
	case msg := <-resultCh:
		if msg.Error != "" {
			return fmt.Errorf(msg.Error)
		}
		data, err := base64.StdEncoding.DecodeString(msg.Data)
		if err != nil {
			return err
		}
		if !filepath.IsAbs(localPath) {
			localPath = filepath.Join(c.localCwd, localPath)
		}
		if info, err := os.Stat(localPath); err == nil && info.IsDir() {
			localPath = filepath.Join(localPath, msg.Filename)
		}
		os.MkdirAll(filepath.Dir(localPath), 0755)
		if err := os.WriteFile(localPath, data, 0644); err != nil {
			return err
		}
		fmt.Printf("Downloaded: %s (%d bytes)\n", localPath, len(data))
		return nil
	case <-time.After(60 * time.Second):
		return fmt.Errorf("download timeout")
	}
}

// printHelp 打印帮助信息
func printHelp() {
	fmt.Println("Commands:")
	fmt.Println("  ls [path]              - List remote directory")
	fmt.Println("  cd <path>              - Change remote directory")
	fmt.Println("  cat <file>             - View file content")
	fmt.Println("  mkdir <path>           - Create directory")
	fmt.Println("  rm <path>              - Remove file/directory")
	fmt.Println("  mv <old> <new>         - Move/rename")
	fmt.Println("  upload <local> <remote>- Upload file")
	fmt.Println("  download <remote> <local> - Download file")
	fmt.Println("  lcd <path>             - Change local directory")
	fmt.Println("  lls                    - List local directory")
	fmt.Println("  agents                 - List online agents")
	fmt.Println("  target <id>            - Switch target agent")
	fmt.Println("  help                   - Show help")
	fmt.Println("  exit                   - Exit")
}

func main() {
	configFile := flag.String("config", "", "Config file path")
	serverURL := flag.String("server", "", "Relay server URL")
	apiKey := flag.String("key", "", "API Key (for first registration)")
	keyFile := flag.String("keyfile", "", "Local key file")
	targetID := flag.String("target", "", "Target Agent ID")
	execCmd := flag.String("exec", "", "Execute command and exit")
	uploadFile := flag.String("upload", "", "Upload file: local:remote")
	downloadFile := flag.String("download", "", "Download file: remote:local")
	flag.Parse()

	cfgPath := *configFile
	if cfgPath == "" {
		cfgPath = filepath.Join(getExeDir(), "config.json")
	}
	cfg := loadConfig(cfgPath)

	if *serverURL == "" {
		*serverURL = cfg.Server
	}
	if *apiKey == "" {
		*apiKey = cfg.Key
	}
	if *keyFile == "" {
		*keyFile = cfg.KeyFile
		if *keyFile == "" {
			*keyFile = ".cli_key"
		}
	}
	if *targetID == "" {
		*targetID = cfg.Target
		if *targetID == "" {
			*targetID = "default"
		}
	}

	clientKey := loadOrCreateKey(*keyFile)

	if *apiKey == "" {
		fmt.Println("Note: Use -key for first registration")
		fmt.Println()
	}

	client := NewClient(*serverURL, *apiKey, clientKey, *targetID)

	fmt.Println("Connecting...")
	if err := client.Connect(); err != nil {
		fmt.Printf("Connection failed: %v\n", err)
		os.Exit(1)
	}

	// 单命令模式
	if *execCmd != "" {
		time.Sleep(500 * time.Millisecond) // 等待接收循环启动
		// 启动心跳
		go func() {
			ticker := time.NewTicker(15 * time.Second)
			defer ticker.Stop()
			for range ticker.C {
				if client.conn != nil {
					client.conn.WriteJSON(Message{Type: "ping"})
				}
			}
		}()
		result, err := client.Execute(*execCmd, 60)
		if err != nil {
			fmt.Printf("Error: %v\n", err)
			os.Exit(1)
		}
		if result.Error != "" {
			fmt.Printf("Error: %s\n", result.Error)
			os.Exit(1)
		}
		if result.Result != nil {
			if stdout, ok := result.Result["stdout"].(string); ok && stdout != "" {
				fmt.Print(stdout)
			}
			if stderr, ok := result.Result["stderr"].(string); ok && stderr != "" {
				fmt.Print(stderr)
			}
		}
		return
	}

	// 文件上传模式
	if *uploadFile != "" {
		time.Sleep(500 * time.Millisecond)
		// 启动心跳
		go func() {
			ticker := time.NewTicker(15 * time.Second)
			defer ticker.Stop()
			for range ticker.C {
				if client.conn != nil {
					client.conn.WriteJSON(Message{Type: "ping"})
				}
			}
		}()
		parts := strings.SplitN(*uploadFile, ":", 2)
		if len(parts) != 2 {
			fmt.Println("Usage: -upload local_path:remote_path")
			os.Exit(1)
		}
		fmt.Printf("Uploading %s -> %s\n", parts[0], parts[1])
		if err := client.Upload(parts[0], parts[1]); err != nil {
			fmt.Printf("Error: %v\n", err)
			os.Exit(1)
		}
		return
	}

	// 文件下载模式
	if *downloadFile != "" {
		time.Sleep(500 * time.Millisecond)
		parts := strings.SplitN(*downloadFile, ":", 2)
		if len(parts) != 2 {
			fmt.Println("Usage: -download remote_path:local_path")
			os.Exit(1)
		}
		fmt.Printf("Downloading %s -> %s\n", parts[0], parts[1])
		if err := client.Download(parts[0], parts[1]); err != nil {
			fmt.Printf("Error: %v\n", err)
			os.Exit(1)
		}
		return
	}

	fmt.Println("============================================================")
	fmt.Println("  Remote CLI")
	fmt.Printf("  Server: %s\n", *serverURL)
	fmt.Printf("  Target: %s\n", client.targetID)
	fmt.Println("============================================================")
	fmt.Println("  Type 'help' for commands")
	fmt.Println("============================================================")
	fmt.Println()

	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			if client.conn != nil {
				client.conn.WriteJSON(Message{Type: "ping"})
			}
		}
	}()

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sigChan
		fmt.Println("\nBye!")
		os.Exit(0)
	}()

	scanner := bufio.NewScanner(os.Stdin)
	for {
		fmt.Printf("[%s]> ", client.targetID)
		if !scanner.Scan() {
			break
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		parts := strings.Fields(line)
		cmd := strings.ToLower(parts[0])

		switch cmd {
		case "exit", "quit", "q":
			fmt.Println("Bye!")
			return
		case "help", "?":
			printHelp()
		case "agents":
			client.ListAgents()
			time.Sleep(200 * time.Millisecond)
		case "target":
			if len(parts) > 1 {
				client.targetID = parts[1]
				fmt.Printf("Target: %s\n", client.targetID)
			} else {
				fmt.Printf("Current target: %s\n", client.targetID)
			}
		case "lcd":
			if len(parts) > 1 {
				newPath := parts[1]
				if !filepath.IsAbs(newPath) {
					newPath = filepath.Join(client.localCwd, newPath)
				}
				if info, err := os.Stat(newPath); err == nil && info.IsDir() {
					client.localCwd, _ = filepath.Abs(newPath)
					fmt.Printf("Local dir: %s\n", client.localCwd)
				} else {
					fmt.Printf("Not found: %s\n", newPath)
				}
			} else {
				fmt.Printf("Local dir: %s\n", client.localCwd)
			}
		case "lls":
			entries, err := os.ReadDir(client.localCwd)
			if err != nil {
				fmt.Printf("Error: %v\n", err)
				continue
			}
			for _, entry := range entries {
				if entry.IsDir() {
					fmt.Printf("[DIR]  %s\n", entry.Name())
				} else {
					info, _ := entry.Info()
					size := int64(0)
					if info != nil {
						size = info.Size()
					}
					fmt.Printf("[FILE] %s (%d bytes)\n", entry.Name(), size)
				}
			}
		case "upload":
			if len(parts) >= 3 {
				fmt.Println("Uploading...")
				if err := client.Upload(parts[1], parts[2]); err != nil {
					fmt.Printf("Error: %v\n", err)
				}
			} else {
				fmt.Println("Usage: upload <local> <remote>")
			}
		case "download":
			if len(parts) >= 3 {
				fmt.Println("Downloading...")
				if err := client.Download(parts[1], parts[2]); err != nil {
					fmt.Printf("Error: %v\n", err)
				}
			} else {
				fmt.Println("Usage: download <remote> <local>")
			}
		default:
			result, err := client.Execute(line, 60)
			if err != nil {
				fmt.Printf("Error: %v\n", err)
				continue
			}
			if result.Error != "" {
				fmt.Printf("Error: %s\n", result.Error)
				continue
			}
			if result.Result != nil {
				if stdout, ok := result.Result["stdout"].(string); ok && stdout != "" {
					fmt.Print(stdout)
				}
				if stderr, ok := result.Result["stderr"].(string); ok && stderr != "" {
					fmt.Printf("[stderr] %s", stderr)
				}
				if rc, ok := result.Result["returncode"].(float64); ok && rc != 0 {
					fmt.Printf("[exit: %d]\n", int(rc))
				}
			}
		}
	}
}
