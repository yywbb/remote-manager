// Remote CLI
// 远程命令行客户端，通过中转服务器控制远程 Agent

package main

import (
	"bufio"
	"encoding/base64"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/gorilla/websocket"

	"remote-manager/pkg/config"
	"remote-manager/pkg/crypto"
	"remote-manager/pkg/protocol"
)

// 使用公共协议定义
type Message = protocol.Message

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
	wsMu      sync.Mutex // websocket 写入锁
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

	c.writeJSON(Message{APIKey: c.apiKey, ClientKey: c.clientKey, KeyName: "cli"})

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
		case "chunk_result":
			// 分片结果，TransferID 格式为 "transferID-chunkIndex"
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

// ListAgents 列出在线 Agent
func (c *Client) ListAgents() error {
	return c.writeJSON(Message{Type: "list_agents"})
}

// 分片大小常量
const ChunkSize = 1 * 1024 * 1024 // 1MB per chunk
const MaxFileSize = 100 * 1024 * 1024 // 100MB max

// Upload 上传文件到远程（支持分片和断点续传）
func (c *Client) Upload(localPath, remotePath string) error {
	if !filepath.IsAbs(localPath) {
		localPath = filepath.Join(c.localCwd, localPath)
	}
	data, err := os.ReadFile(localPath)
	if err != nil {
		return err
	}

	// 安全检查：限制文件大小 (100MB)
	if len(data) > MaxFileSize {
		return fmt.Errorf("file too large (max 100MB)")
	}

	totalSize := len(data)
	totalChunks := (totalSize + ChunkSize - 1) / ChunkSize
	
	// 小文件直接发送（< 1MB）
	if totalChunks == 1 {
		return c.uploadSingleFile(localPath, remotePath, data)
	}

	// 大文件分片上传
	return c.uploadChunked(localPath, remotePath, data, totalChunks)
}

// uploadSingleFile 上传小文件（单次传输）
func (c *Client) uploadSingleFile(localPath, remotePath string, data []byte) error {
	transferID, _ := crypto.GenerateTransferID()

	resultCh := make(chan *Message, 1)
	c.mu.Lock()
	c.pending[transferID] = resultCh
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.pending, transferID)
		c.mu.Unlock()
	}()

	err := c.writeJSON(Message{
		Type:       "file_to_agent",
		TransferID: transferID,
		TargetID:   c.targetID,
		Filename:   filepath.Base(localPath),
		Data:       base64.StdEncoding.EncodeToString(data),
		Cmd:        remotePath,
	})
	if err != nil {
		return err
	}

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

// uploadChunked 分片上传大文件
func (c *Client) uploadChunked(localPath, remotePath string, data []byte, totalChunks int) error {
	transferID, _ := crypto.GenerateTransferID()
	totalSize := int64(len(data))
	filename := filepath.Base(localPath)
	
	fmt.Printf("Uploading in %d chunks (%.2f MB)...\n", totalChunks, float64(totalSize)/1024/1024)

	// 尝试获取已上传的分片（断点续传）
	startChunk := c.getUploadProgress(transferID)
	if startChunk > 0 {
		fmt.Printf("Resuming from chunk %d/%d\n", startChunk+1, totalChunks)
	}

	for i := startChunk; i < totalChunks; i++ {
		start := i * ChunkSize
		end := start + ChunkSize
		if end > len(data) {
			end = len(data)
		}
		chunkData := data[start:end]

		// 为每个分片创建等待通道
		chunkResultCh := make(chan *Message, 1)
		chunkID := fmt.Sprintf("%s-%d", transferID, i)
		c.mu.Lock()
		c.pending[chunkID] = chunkResultCh
		c.mu.Unlock()

		// 发送分片
		err := c.writeJSON(Message{
			Type:        "file_chunk",
			TransferID:  transferID,
			TargetID:    c.targetID,
			Filename:    filename,
			Data:        base64.StdEncoding.EncodeToString(chunkData),
			Cmd:         remotePath,
			ChunkIndex:  i,
			TotalChunks: totalChunks,
			TotalSize:   totalSize,
			ChunkSize:   len(chunkData),
		})
		if err != nil {
			c.mu.Lock()
			delete(c.pending, chunkID)
			c.mu.Unlock()
			c.saveUploadProgress(transferID, i) // 保存进度
			return fmt.Errorf("chunk %d failed: %v", i+1, err)
		}

		// 等待分片确认
		select {
		case result := <-chunkResultCh:
			c.mu.Lock()
			delete(c.pending, chunkID)
			c.mu.Unlock()
			if result.Error != "" {
				c.saveUploadProgress(transferID, i)
				return fmt.Errorf("chunk %d error: %s", i+1, result.Error)
			}
		case <-time.After(60 * time.Second):
			c.mu.Lock()
			delete(c.pending, chunkID)
			c.mu.Unlock()
			c.saveUploadProgress(transferID, i)
			return fmt.Errorf("chunk %d timeout", i+1)
		}

		// 显示进度
		progress := float64(i+1) / float64(totalChunks) * 100
		fmt.Printf("\r  Progress: %d/%d chunks (%.1f%%)  ", i+1, totalChunks, progress)
	}
	fmt.Println()

	// 清理进度文件
	c.clearUploadProgress(transferID)
	return nil
}

// getUploadProgress 获取上传进度（断点续传）
func (c *Client) getUploadProgress(transferID string) int {
	progressFile := filepath.Join(c.localCwd, ".upload_progress_"+transferID)
	data, err := os.ReadFile(progressFile)
	if err != nil {
		return 0
	}
	var progress int
	fmt.Sscanf(string(data), "%d", &progress)
	return progress
}

// saveUploadProgress 保存上传进度
func (c *Client) saveUploadProgress(transferID string, chunkIndex int) {
	progressFile := filepath.Join(c.localCwd, ".upload_progress_"+transferID)
	os.WriteFile(progressFile, []byte(fmt.Sprintf("%d", chunkIndex)), 0644)
}

// clearUploadProgress 清理进度文件
func (c *Client) clearUploadProgress(transferID string) {
	progressFile := filepath.Join(c.localCwd, ".upload_progress_"+transferID)
	os.Remove(progressFile)
}

// Download 从远程下载文件
func (c *Client) Download(remotePath, localPath string) error {
	transferID, _ := crypto.GenerateTransferID()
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

	c.writeJSON(Message{Type: "file_download", TransferID: transferID})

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
	targetID := flag.String("target", "", "Target Agent ID")
	execCmd := flag.String("exec", "", "Execute command and exit")
	uploadFile := flag.String("upload", "", "Upload file: local:remote")
	downloadFile := flag.String("download", "", "Download file: remote:local")
	flag.Parse()

	cfgPath := *configFile
	if cfgPath == "" {
		cfgPath = filepath.Join(config.GetExeDir(), "config.json")
	}
	cfg, err := config.LoadCLIConfig(cfgPath)
	if err != nil {
		fmt.Printf("Warning: Failed to load config: %v\n", err)
		cfg = config.DefaultCLIConfig()
	}

	if *serverURL == "" {
		*serverURL = cfg.Server
	}
	if *apiKey == "" {
		*apiKey = cfg.Key
	}
	if *targetID == "" {
		*targetID = cfg.Target
		if *targetID == "" {
			*targetID = "default"
		}
	}

	// 使用机器唯一标识作为客户端密钥
	clientKey, err := crypto.GetMachineKey()
	if err != nil {
		fmt.Printf("Failed to get machine key: %v\n", err)
		os.Exit(1)
	}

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
					client.writeJSON(Message{Type: "ping"})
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
					client.writeJSON(Message{Type: "ping"})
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
				client.writeJSON(Message{Type: "ping"})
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
