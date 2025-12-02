// Remote CLI
// 远程命令行客户端，通过中转服务器控制远程 Agent

package main

import (
	"bufio"
	"context"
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
	minioutil "remote-manager/pkg/minio"
	"remote-manager/pkg/protocol"
)

// 使用公共协议定义
type Message = protocol.Message

// parsePathPair 解析路径对，处理 Windows 驱动器号
// 格式: local:remote 或 C:\local:D:\remote
func parsePathPair(s string) []string {
	parts := strings.Split(s, ":")
	if len(parts) < 2 {
		return nil
	}
	// Windows 驱动器号处理: 如果某部分是单字母，则与下一部分合并
	var result []string
	for i := 0; i < len(parts); i++ {
		if len(parts[i]) == 1 && i+1 < len(parts) {
			// 驱动器号，合并
			result = append(result, parts[i]+":"+parts[i+1])
			i++
		} else {
			result = append(result, parts[i])
		}
	}
	if len(result) != 2 {
		return nil
	}
	return result
}

// 需要审计的危险命令列表
var dangerousCommands = map[string]bool{
	"rm": true, "del": true, "rmdir": true, "rd": true,
	"mv": true, "move": true, "ren": true, "rename": true,
	"cp": true, "copy": true, "xcopy": true,
	"cat": true, "type": true, "more": true,
	"echo": true, "touch": true,
	"chmod": true, "chown": true,
	"format": true, "fdisk": true,
	"shutdown": true, "reboot": true,
	"kill": true, "taskkill": true,
}

// isPathInBaseDir 检查路径是否在基础目录内
func isPathInBaseDir(path, baseDir string) bool {
	if baseDir == "" {
		return true // 未设置基础目录，跳过检查
	}
	// 标准化路径
	path = strings.ToLower(strings.ReplaceAll(path, "\\", "/"))
	baseDir = strings.ToLower(strings.ReplaceAll(baseDir, "\\", "/"))

	// 检查是否以基础目录开头
	if !strings.HasPrefix(path, baseDir) {
		return false
	}
	return true
}

// extractPathsFromCommand 从命令中提取路径
func extractPathsFromCommand(cmd string) []string {
	parts := strings.Fields(cmd)
	if len(parts) < 2 {
		return nil
	}
	// 跳过第一个部分（命令本身）
	return parts[1:]
}

// needsConfirmation 检查命令是否需要确认
func (c *Client) needsConfirmation(cmd string) (bool, string) {
	if c.agentBaseDir == "" {
		return false, ""
	}

	parts := strings.Fields(cmd)
	if len(parts) == 0 {
		return false, ""
	}

	cmdName := strings.ToLower(parts[0])

	// 检查是否是危险命令
	if !dangerousCommands[cmdName] {
		return false, ""
	}

	// 提取路径参数并检查
	paths := extractPathsFromCommand(cmd)
	for _, p := range paths {
		// 跳过命令选项（以 - 开头）
		if strings.HasPrefix(p, "-") {
			continue
		}

		// 解析路径（相对于远程当前目录）
		fullPath := p
		if !filepath.IsAbs(p) && c.remoteCwd != "" {
			fullPath = filepath.Join(c.remoteCwd, p)
		}

		if !isPathInBaseDir(fullPath, c.agentBaseDir) {
			return true, fmt.Sprintf("路径 '%s' 超出 Agent 安全目录 '%s'", fullPath, c.agentBaseDir)
		}
	}

	return false, ""
}

// confirmAction 请求用户确认
func (c *Client) confirmAction(reason string) bool {
	fmt.Printf("\n⚠️  安全警告: %s\n", reason)
	fmt.Print("确认执行? (y/N): ")

	if c.scanner == nil {
		c.scanner = bufio.NewScanner(os.Stdin)
	}

	if c.scanner.Scan() {
		input := strings.TrimSpace(strings.ToLower(c.scanner.Text()))
		return input == "y" || input == "yes"
	}
	return false
}

// Client 客户端结构
type Client struct {
	serverURL    string
	apiKey       string
	clientKey    string
	targetID     string
	conn         *websocket.Conn
	localCwd     string
	remoteCwd    string // 远程当前目录
	agentBaseDir string // Agent 安装目录（安全边界）
	pending      map[string]chan *Message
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

// ProxyExecute 通过跳板机代理执行远程命令
// jumpAgentID: 跳板机 Agent ID
// proxyServer: 目标 Relay 服务器地址
// proxyTarget: 目标 Agent ID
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
		TargetID:    jumpAgentID, // 跳板机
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

// ProxyUpload 通过代理上传文件
func (c *Client) ProxyUpload(localPath, remotePath string, jumpAgentID, proxyServer, proxyTarget string) error {
	if !filepath.IsAbs(localPath) {
		localPath = filepath.Join(c.localCwd, localPath)
	}

	fileInfo, err := os.Stat(localPath)
	if err != nil {
		return err
	}
	if fileInfo.Size() > 100*1024*1024 {
		return fmt.Errorf("file too large for proxy transfer (max 100MB)")
	}

	// 初始化 MinIO
	if err := c.initMinIO(); err != nil {
		return err
	}

	transferID, _ := crypto.GenerateTransferID()
	objectKey := fmt.Sprintf("proxy-uploads/%s/%s", transferID, filepath.Base(localPath))

	// 1. 上传到 MinIO
	ctx := context.Background()
	fmt.Printf("Uploading to MinIO: %s (%.2f MB)\n", filepath.Base(localPath), float64(fileInfo.Size())/1024/1024)
	if err := c.minioClient.UploadFile(ctx, localPath, objectKey, true); err != nil {
		return fmt.Errorf("MinIO upload failed: %v", err)
	}

	// 2. 通知跳板机 Agent 进行代理传输
	resultCh := make(chan *Message, 1)
	c.mu.Lock()
	c.pending[transferID] = resultCh
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.pending, transferID)
		c.mu.Unlock()
	}()

	fmt.Printf("Proxy transfer: %s -> %s -> %s\n", jumpAgentID, proxyServer, proxyTarget)
	err = c.writeJSON(Message{
		Type:        "proxy_upload",
		TransferID:  transferID,
		TargetID:    jumpAgentID,
		Filename:    filepath.Base(localPath),
		DestPath:    remotePath,
		ProxyServer: proxyServer,
		ProxyTarget: proxyTarget,
		MinioBucket: c.minioCfg.Bucket,
		MinioKey:    objectKey,
	})
	if err != nil {
		return err
	}

	select {
	case result := <-resultCh:
		if result.Error != "" {
			return fmt.Errorf(result.Error)
		}
		fmt.Printf("Proxy upload complete: %s\n", remotePath)
		return nil
	case <-time.After(5 * time.Minute):
		return fmt.Errorf("proxy upload timeout")
	}
}

// ProxyDownload 通过代理下载文件
func (c *Client) ProxyDownload(remotePath, localPath string, jumpAgentID, proxyServer, proxyTarget string) error {
	if !filepath.IsAbs(localPath) {
		localPath = filepath.Join(c.localCwd, localPath)
	}

	// 初始化 MinIO
	if err := c.initMinIO(); err != nil {
		return err
	}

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

	fmt.Printf("Proxy download: %s <- %s <- %s\n", jumpAgentID, proxyServer, proxyTarget)
	err := c.writeJSON(Message{
		Type:        "proxy_download",
		TransferID:  transferID,
		TargetID:    jumpAgentID,
		Filename:    remotePath,
		ProxyServer: proxyServer,
		ProxyTarget: proxyTarget,
	})
	if err != nil {
		return err
	}

	// 等待跳板机完成下载并上传到 MinIO
	var result *Message
	select {
	case result = <-resultCh:
		if result.Error != "" {
			return fmt.Errorf(result.Error)
		}
	case <-time.After(5 * time.Minute):
		return fmt.Errorf("proxy download timeout")
	}

	// 从 MinIO 下载
	minioKey, ok := result.Result["minio_key"].(string)
	if !ok || minioKey == "" {
		return fmt.Errorf("no MinIO key in response")
	}

	ctx := context.Background()
	fmt.Printf("Downloading from MinIO: %s\n", minioKey)
	if err := c.minioClient.DownloadFile(ctx, minioKey, localPath, true); err != nil {
		return fmt.Errorf("MinIO download failed: %v", err)
	}

	fmt.Printf("Proxy download complete: %s\n", localPath)
	return nil
}

// 分片大小常量
const ChunkSize = 5 * 1024 * 1024     // 5MB per chunk
const MaxFileSize = 500 * 1024 * 1024 // 500MB max (MinIO 支持更大文件)

// Upload 上传文件到远程（通过 MinIO）
func (c *Client) Upload(localPath, remotePath string) error {
	if !filepath.IsAbs(localPath) {
		localPath = filepath.Join(c.localCwd, localPath)
	}

	// 获取文件信息
	fileInfo, err := os.Stat(localPath)
	if err != nil {
		return err
	}
	if fileInfo.Size() > MaxFileSize {
		return fmt.Errorf("file too large (max 500MB)")
	}

	// 初始化 MinIO 客户端
	if err := c.initMinIO(); err != nil {
		return err
	}

	// 生成唯一的 Object Key
	transferID, _ := crypto.GenerateTransferID()
	objectKey := fmt.Sprintf("transfers/%s/%s", transferID, filepath.Base(localPath))

	// 上传到 MinIO（带进度条）
	ctx := context.Background()
	fmt.Printf("Uploading: %s (%.2f MB)\n", filepath.Base(localPath), float64(fileInfo.Size())/1024/1024)

	err = c.minioClient.UploadFile(ctx, localPath, objectKey, true)
	if err != nil {
		return fmt.Errorf("MinIO upload failed: %v", err)
	}

	// 通知 Agent 从 MinIO 下载
	return c.notifyAgentDownload(transferID, objectKey, remotePath, fileInfo.Size())
}

// notifyAgentDownload 通知 Agent 从 MinIO 下载文件
func (c *Client) notifyAgentDownload(transferID, objectKey, destPath string, fileSize int64) error {
	resultCh := make(chan *Message, 1)
	c.mu.Lock()
	c.pending[transferID] = resultCh
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.pending, transferID)
		c.mu.Unlock()
	}()

	fmt.Println("  Notifying agent to download...")
	err := c.writeJSON(Message{
		Type:        "minio_download",
		TransferID:  transferID,
		TargetID:    c.targetID,
		MinioBucket: c.minioCfg.Bucket,
		MinioKey:    objectKey,
		DestPath:    destPath,
		Filename:    filepath.Base(objectKey),
		TotalSize:   fileSize,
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
	case <-time.After(300 * time.Second): // 大文件需要更长超时
		return fmt.Errorf("download timeout")
	}
}

// Download 从远程下载文件（通过 MinIO）
func (c *Client) Download(remotePath, localPath string) error {
	// 初始化 MinIO 客户端
	if err := c.initMinIO(); err != nil {
		return err
	}

	// 生成唯一的 Object Key
	transferID, _ := crypto.GenerateTransferID()
	objectKey := fmt.Sprintf("transfers/%s/%s", transferID, filepath.Base(remotePath))

	// 通知 Agent 上传到 MinIO
	resultCh := make(chan *Message, 1)
	c.mu.Lock()
	c.pending[transferID] = resultCh
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.pending, transferID)
		c.mu.Unlock()
	}()

	fmt.Println("Requesting file from agent...")
	err := c.writeJSON(Message{
		Type:        "minio_upload",
		TransferID:  transferID,
		TargetID:    c.targetID,
		MinioBucket: c.minioCfg.Bucket,
		MinioKey:    objectKey,
		Cmd:         remotePath, // 源文件路径
		Filename:    filepath.Base(remotePath),
	})
	if err != nil {
		return err
	}

	// 等待 Agent 上传完成
	select {
	case result := <-resultCh:
		if result.Error != "" {
			return fmt.Errorf(result.Error)
		}
	case <-time.After(300 * time.Second):
		return fmt.Errorf("upload timeout")
	}

	// 从 MinIO 下载到本地
	if !filepath.IsAbs(localPath) {
		localPath = filepath.Join(c.localCwd, localPath)
	}
	if info, err := os.Stat(localPath); err == nil && info.IsDir() {
		localPath = filepath.Join(localPath, filepath.Base(remotePath))
	}

	fmt.Printf("Downloading: %s\n", filepath.Base(remotePath))
	ctx := context.Background()
	err = c.minioClient.DownloadFile(ctx, objectKey, localPath, true)
	if err != nil {
		return fmt.Errorf("MinIO download failed: %v", err)
	}

	// 清理 MinIO 上的临时文件
	c.minioClient.DeleteObject(ctx, objectKey)

	fileInfo, _ := os.Stat(localPath)
	size := int64(0)
	if fileInfo != nil {
		size = fileInfo.Size()
	}
	fmt.Printf("Saved: %s (%.2f MB)\n", localPath, float64(size)/1024/1024)
	return nil
}

// UpdateAgent 更新远程 Agent
func (c *Client) UpdateAgent(agentBinaryPath string) error {
	// 检查文件是否存在
	fileInfo, err := os.Stat(agentBinaryPath)
	if err != nil {
		return fmt.Errorf("agent binary not found: %v", err)
	}

	// 初始化 MinIO 客户端
	if err := c.initMinIO(); err != nil {
		return err
	}

	// 生成唯一的 Object Key
	transferID, _ := crypto.GenerateTransferID()
	objectKey := fmt.Sprintf("updates/%s/%s", transferID, filepath.Base(agentBinaryPath))

	// 上传到 MinIO（带进度条）
	ctx := context.Background()
	fmt.Printf("Uploading agent binary: %s (%.2f MB)\n", filepath.Base(agentBinaryPath), float64(fileInfo.Size())/1024/1024)

	err = c.minioClient.UploadFile(ctx, agentBinaryPath, objectKey, true)
	if err != nil {
		return fmt.Errorf("upload failed: %v", err)
	}

	// 通知 Agent 更新
	resultCh := make(chan *Message, 1)
	c.mu.Lock()
	c.pending[transferID] = resultCh
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.pending, transferID)
		c.mu.Unlock()
	}()

	fmt.Println("Sending update command to agent...")
	err = c.writeJSON(Message{
		Type:        "agent_update",
		TransferID:  transferID,
		TargetID:    c.targetID,
		MinioBucket: c.minioCfg.Bucket,
		MinioKey:    objectKey,
	})
	if err != nil {
		return err
	}

	// 等待 Agent 响应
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
		fmt.Println("Agent update initiated. Agent will restart automatically.")
		return nil
	case <-time.After(300 * time.Second):
		return fmt.Errorf("update timeout")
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
	fmt.Println("  update <agent_binary>  - Update remote agent")
	fmt.Println("  lcd <path>             - Change local directory")
	fmt.Println("  lls                    - List local directory")
	fmt.Println("  agents                 - List online agents")
	fmt.Println("  target <id>            - Switch target agent")
	fmt.Println("  help                   - Show help")
	fmt.Println("  exit                   - Exit")
	fmt.Println()
	fmt.Println("Proxy Commands (Multi-hop):")
	fmt.Println("  proxy <jump> <server> <target> <command>")
	fmt.Println("                         - Execute command via proxy chain")
	fmt.Println("  proxy-upload <jump> <server> <target> <local> <remote>")
	fmt.Println("                         - Upload file via proxy (max 100MB)")
	fmt.Println("  proxy-download <jump> <server> <target> <remote> <local>")
	fmt.Println("                         - Download file via proxy")
	fmt.Println("  proxy-set <jump> <server> <target>")
	fmt.Println("                         - Set default proxy chain")
	fmt.Println("  proxy-clear            - Clear proxy settings")
	fmt.Println()
	fmt.Println("Archive Commands (7-Zip):")
	fmt.Println("  extract <archive> [dest] [--password=xxx]")
	fmt.Println("                         - Extract archive file")
	fmt.Println("  compress <src> <dest> [--format=zip] [--password=xxx] [--level=5]")
	fmt.Println("                         - Compress file/directory")
	fmt.Println("  7z --init              - Download 7za.exe to agent")
	fmt.Println("  7z --version           - Check 7za.exe status")
	fmt.Println()
	fmt.Println("Supported formats: zip, 7z, tar, gzip, bzip2, xz")
}

func main() {
	configFile := flag.String("config", "", "Config file path")
	serverURL := flag.String("server", "", "Relay server URL")
	apiKey := flag.String("key", "", "API Key (for first registration)")
	targetID := flag.String("target", "", "Target Agent ID")
	execCmd := flag.String("exec", "", "Execute command and exit")
	uploadFile := flag.String("upload", "", "Upload file: local:remote")
	downloadFile := flag.String("download", "", "Download file: remote:local")
	updateAgent := flag.String("update", "", "Update remote agent with binary file")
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

	client := NewClient(*serverURL, *apiKey, clientKey, *targetID, cfg.MinIO)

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
		parts := parsePathPair(*uploadFile)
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
		parts := parsePathPair(*downloadFile)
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

	// Agent 更新模式
	if *updateAgent != "" {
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
		fmt.Printf("Updating agent with: %s\n", *updateAgent)
		if err := client.UpdateAgent(*updateAgent); err != nil {
			fmt.Printf("Error: %v\n", err)
			os.Exit(1)
		}
		return
	}

	// 获取 Agent 工作目录作为安全边界
	time.Sleep(500 * time.Millisecond)
	result, err := client.Execute("cd", 10) // Windows 用 cd，Linux 用 pwd
	if err == nil && result.Result != nil {
		if stdout, ok := result.Result["stdout"].(string); ok {
			client.agentBaseDir = strings.TrimSpace(stdout)
			client.remoteCwd = client.agentBaseDir
		}
	}

	fmt.Println("============================================================")
	fmt.Println("  Remote CLI")
	fmt.Printf("  Server: %s\n", *serverURL)
	fmt.Printf("  Target: %s\n", client.targetID)
	if client.agentBaseDir != "" {
		fmt.Printf("  Safe Dir: %s\n", client.agentBaseDir)
	}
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
	client.scanner = scanner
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
				remotePath := parts[2]
				if !filepath.IsAbs(remotePath) && client.remoteCwd != "" {
					remotePath = filepath.Join(client.remoteCwd, remotePath)
				}
				if !isPathInBaseDir(remotePath, client.agentBaseDir) {
					if !client.confirmAction(fmt.Sprintf("上传目标 '%s' 超出安全目录 '%s'", remotePath, client.agentBaseDir)) {
						fmt.Println("已取消")
						continue
					}
				}
				fmt.Println("Uploading...")
				if err := client.Upload(parts[1], parts[2]); err != nil {
					fmt.Printf("Error: %v\n", err)
				}
			} else {
				fmt.Println("Usage: upload <local> <remote>")
			}
		case "download":
			if len(parts) >= 3 {
				remotePath := parts[1]
				if !filepath.IsAbs(remotePath) && client.remoteCwd != "" {
					remotePath = filepath.Join(client.remoteCwd, remotePath)
				}
				if !isPathInBaseDir(remotePath, client.agentBaseDir) {
					if !client.confirmAction(fmt.Sprintf("下载源 '%s' 超出安全目录 '%s'", remotePath, client.agentBaseDir)) {
						fmt.Println("已取消")
						continue
					}
				}
				fmt.Println("Downloading...")
				if err := client.Download(parts[1], parts[2]); err != nil {
					fmt.Printf("Error: %v\n", err)
				}
			} else {
				fmt.Println("Usage: download <remote> <local>")
			}
		case "update":
			if len(parts) >= 2 {
				fmt.Println("Updating agent...")
				if err := client.UpdateAgent(parts[1]); err != nil {
					fmt.Printf("Error: %v\n", err)
				}
			} else {
				fmt.Println("Usage: update <agent_binary_path>")
			}
		case "proxy":
			// proxy <jump> <server> <target> <command...>
			if len(parts) >= 5 {
				jumpAgent := parts[1]
				proxyServer := parts[2]
				proxyTarget := parts[3]
				proxyCmd := strings.Join(parts[4:], " ")
				fmt.Printf("Proxy: %s -> %s -> %s\n", jumpAgent, proxyServer, proxyTarget)
				result, err := client.ProxyExecute(proxyCmd, 60, jumpAgent, proxyServer, proxyTarget, "")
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
				}
			} else {
				fmt.Println("Usage: proxy <jump_agent> <target_server> <target_agent> <command>")
			}
		case "proxy-upload":
			// proxy-upload <jump> <server> <target> <local> <remote>
			if len(parts) >= 6 {
				jumpAgent := parts[1]
				proxyServer := parts[2]
				proxyTarget := parts[3]
				localPath := parts[4]
				remotePath := parts[5]
				fmt.Println("Proxy uploading...")
				if err := client.ProxyUpload(localPath, remotePath, jumpAgent, proxyServer, proxyTarget); err != nil {
					fmt.Printf("Error: %v\n", err)
				}
			} else {
				fmt.Println("Usage: proxy-upload <jump_agent> <target_server> <target_agent> <local_file> <remote_path>")
			}
		case "proxy-download":
			// proxy-download <jump> <server> <target> <remote> <local>
			if len(parts) >= 6 {
				jumpAgent := parts[1]
				proxyServer := parts[2]
				proxyTarget := parts[3]
				remotePath := parts[4]
				localPath := parts[5]
				fmt.Println("Proxy downloading...")
				if err := client.ProxyDownload(remotePath, localPath, jumpAgent, proxyServer, proxyTarget); err != nil {
					fmt.Printf("Error: %v\n", err)
				}
			} else {
				fmt.Println("Usage: proxy-download <jump_agent> <target_server> <target_agent> <remote_file> <local_path>")
			}
		case "proxy-set":
			// proxy-set <jump> <server> <target>
			if len(parts) >= 4 {
				client.proxyJump = parts[1]
				client.proxyServer = parts[2]
				client.proxyTarget = parts[3]
				client.proxyEnabled = true
				fmt.Printf("Proxy chain set: %s -> %s -> %s\n", client.proxyJump, client.proxyServer, client.proxyTarget)
			} else {
				fmt.Println("Usage: proxy-set <jump_agent> <target_server> <target_agent>")
			}
		case "proxy-clear":
			client.proxyEnabled = false
			client.proxyJump = ""
			client.proxyServer = ""
			client.proxyTarget = ""
			fmt.Println("Proxy settings cleared")
		default:
			// 安全审计：检查命令是否涉及安全目录外的操作
			if needConfirm, reason := client.needsConfirmation(line); needConfirm {
				if !client.confirmAction(reason) {
					fmt.Println("已取消")
					continue
				}
			}

			var result *Message
			var err error

			// 如果启用了代理模式，使用代理执行
			if client.proxyEnabled {
				result, err = client.ProxyExecute(line, 60, client.proxyJump, client.proxyServer, client.proxyTarget, client.proxyKey)
			} else {
				result, err = client.Execute(line, 60)
			}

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

			// 跟踪 cd 命令更新远程当前目录（仅非代理模式）
			if !client.proxyEnabled && strings.HasPrefix(strings.ToLower(line), "cd ") && result.Result != nil {
				if rc, ok := result.Result["returncode"].(float64); ok && rc == 0 {
					// 获取新的工作目录
					pwdResult, _ := client.Execute("cd", 5)
					if pwdResult != nil && pwdResult.Result != nil {
						if stdout, ok := pwdResult.Result["stdout"].(string); ok {
							client.remoteCwd = strings.TrimSpace(stdout)
						}
					}
				}
			}
		}
	}
}
