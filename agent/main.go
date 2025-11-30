// Remote Agent
// 远程命令代理，接收并执行来自中转服务器的命令

package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/gorilla/websocket"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/transform"
)

// disableQuickEdit 禁用 Windows 控制台的 Quick Edit 模式
// Quick Edit 模式会导致程序在用户点击控制台时暂停
func disableQuickEdit() {
	kernel32 := syscall.NewLazyDLL("kernel32.dll")
	setConsoleMode := kernel32.NewProc("SetConsoleMode")
	getConsoleMode := kernel32.NewProc("GetConsoleMode")
	getStdHandle := kernel32.NewProc("GetStdHandle")

	handle, _, _ := getStdHandle.Call(uintptr(0xFFFFFFF6)) // STD_INPUT_HANDLE
	if handle == 0 {
		return
	}

	var mode uint32
	getConsoleMode.Call(handle, uintptr(unsafe.Pointer(&mode)))
	// 禁用 ENABLE_QUICK_EDIT_MODE (0x0040) 和 ENABLE_INSERT_MODE (0x0020)
	mode &^= 0x0040 | 0x0020
	// 启用 ENABLE_EXTENDED_FLAGS (0x0080)
	mode |= 0x0080
	setConsoleMode.Call(handle, uintptr(mode))
}

// getExeDir 获取可执行文件所在目录
func getExeDir() string {
	exe, err := os.Executable()
	if err != nil {
		return "."
	}
	return filepath.Dir(exe)
}

// Config 运行时配置
type Config struct {
	ServerURL    string
	APIKey       string
	ClientKey    string
	KeyFile      string
	AgentID      string
	ReconnectSec int
}

// AppConfig 配置文件结构
type AppConfig struct {
	Server   string `json:"server"`
	Key      string `json:"key"`
	KeyFile  string `json:"keyfile"`
	AgentID  string `json:"agent_id"`
	IDFile   string `json:"idfile"`
}

// loadConfig 加载配置文件
func loadConfig(configFile string) *AppConfig {
	config := &AppConfig{
		Server:  "http://localhost:8850",
		KeyFile: ".agent_key",
	}
	data, err := os.ReadFile(configFile)
	if err != nil {
		return config
	}
	json.Unmarshal(data, config)
	return config
}

// loadOrCreateAgentID 加载或创建 Agent ID
func loadOrCreateAgentID(idFile string) string {
	if data, err := os.ReadFile(idFile); err == nil {
		id := strings.TrimSpace(string(data))
		if len(id) >= 8 {
			return id
		}
	}
	// 生成格式: AGENT-XXXXXXXX
	const charset = "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	b := make([]byte, 8)
	seed := uint64(time.Now().UnixNano())
	for i := range b {
		seed = seed*1103515245 + 12345
		b[i] = charset[(seed>>16)%uint64(len(charset))]
	}
	id := "AGENT-" + string(b)
	os.WriteFile(idFile, []byte(id), 0600)
	fmt.Printf("Generated Agent ID: %s\n", id)
	return id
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
	Data       string                 `json:"data,omitempty"`
	Filename   string                 `json:"filename,omitempty"`
	AgentID    string                 `json:"agent_id,omitempty"`
	APIKey     string                 `json:"api_key,omitempty"`
	ClientKey  string                 `json:"client_key,omitempty"`
	Error      string                 `json:"error,omitempty"`
}

// Agent WebSocket 代理
type Agent struct {
	config  *Config
	conn    *websocket.Conn
	connMu  sync.Mutex
	cwd     string
}

// NewAgent 创建代理实例
func NewAgent(config *Config) *Agent {
	return &Agent{config: config}
}

// writeJSON 安全写入 JSON 消息
func (a *Agent) writeJSON(msg interface{}) error {
	a.connMu.Lock()
	defer a.connMu.Unlock()
	if a.conn == nil {
		return fmt.Errorf("connection closed")
	}
	// 设置写入超时，避免阻塞
	a.conn.SetWriteDeadline(time.Now().Add(30 * time.Second))
	err := a.conn.WriteJSON(msg)
	a.conn.SetWriteDeadline(time.Time{}) // 清除超时
	return err
}

// gbkToUtf8 GBK 编码转 UTF-8
func gbkToUtf8(s []byte) string {
	reader := transform.NewReader(bytes.NewReader(s), simplifiedchinese.GBK.NewDecoder())
	d, _ := io.ReadAll(reader)
	return string(d)
}

// executeCommand 执行系统命令
func (a *Agent) executeCommand(cmd string, cwd string, timeout int) map[string]interface{} {
	workDir := cwd
	if workDir == "" {
		workDir = a.cwd
	}
	c := exec.Command("cmd", "/c", cmd)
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
		result := map[string]interface{}{
			"success":    err == nil,
			"stdout":     gbkToUtf8(stdout.Bytes()),
			"stderr":     gbkToUtf8(stderr.Bytes()),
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

// resolvePath 解析相对路径为绝对路径
func (a *Agent) resolvePath(path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	if a.cwd != "" {
		return filepath.Join(a.cwd, path)
	}
	return path
}

// handleCommand 处理命令消息
func (a *Agent) handleCommand(msg *Message) map[string]interface{} {
	cmd := msg.Cmd
	cmdLower := strings.ToLower(cmd)
	parts := strings.Fields(cmd)

	switch {
	case strings.HasPrefix(cmdLower, "cd "):
		path := strings.TrimSpace(cmd[3:])
		result := a.executeCommand(fmt.Sprintf(`cd /d "%s" && cd`, path), "", 5)
		if rc, ok := result["returncode"].(int); ok && rc == 0 {
			a.cwd = strings.TrimSpace(result["stdout"].(string))
			return map[string]interface{}{"success": true, "stdout": fmt.Sprintf("Changed to: %s\n", a.cwd), "returncode": 0}
		}
		return map[string]interface{}{"stderr": fmt.Sprintf("Directory not found: %s\n", path), "returncode": 1}

	case cmdLower == "ls" || strings.HasPrefix(cmdLower, "ls "):
		path := a.cwd
		if len(parts) > 1 {
			path = a.resolvePath(parts[1])
		}
		if path == "" {
			path = "."
		}
		entries, err := os.ReadDir(path)
		if err != nil {
			return map[string]interface{}{"stderr": err.Error() + "\n", "returncode": 1}
		}
		var sb strings.Builder
		sb.WriteString(fmt.Sprintf("Directory: %s\n\n", path))
		for _, entry := range entries {
			info, _ := entry.Info()
			t := "FILE"
			size := ""
			if entry.IsDir() {
				t = "DIR "
				size = "<DIR>"
			} else if info != nil {
				size = fmt.Sprintf("%d", info.Size())
			}
			mod := ""
			if info != nil {
				mod = info.ModTime().Format("2006-01-02 15:04")
			}
			sb.WriteString(fmt.Sprintf("[%s] %s  %10s  %s\n", t, mod, size, entry.Name()))
		}
		return map[string]interface{}{"success": true, "stdout": sb.String(), "returncode": 0}

	case strings.HasPrefix(cmdLower, "mkdir "):
		if len(parts) > 1 {
			path := a.resolvePath(parts[1])
			if err := os.MkdirAll(path, 0755); err != nil {
				return map[string]interface{}{"stderr": err.Error() + "\n", "returncode": 1}
			}
			return map[string]interface{}{"success": true, "stdout": fmt.Sprintf("Created: %s\n", path), "returncode": 0}
		}
		return map[string]interface{}{"stderr": "Usage: mkdir <path>\n", "returncode": 1}

	case strings.HasPrefix(cmdLower, "rm "):
		if len(parts) > 1 {
			path := a.resolvePath(parts[1])
			info, err := os.Stat(path)
			if err != nil {
				return map[string]interface{}{"stderr": err.Error() + "\n", "returncode": 1}
			}
			if info.IsDir() {
				err = os.RemoveAll(path)
			} else {
				err = os.Remove(path)
			}
			if err != nil {
				return map[string]interface{}{"stderr": err.Error() + "\n", "returncode": 1}
			}
			return map[string]interface{}{"success": true, "stdout": fmt.Sprintf("Deleted: %s\n", path), "returncode": 0}
		}
		return map[string]interface{}{"stderr": "Usage: rm <path>\n", "returncode": 1}

	case strings.HasPrefix(cmdLower, "mv "):
		if len(parts) >= 3 {
			old := a.resolvePath(parts[1])
			new := a.resolvePath(parts[2])
			if err := os.Rename(old, new); err != nil {
				return map[string]interface{}{"stderr": err.Error() + "\n", "returncode": 1}
			}
			return map[string]interface{}{"success": true, "stdout": fmt.Sprintf("Moved: %s -> %s\n", old, new), "returncode": 0}
		}
		return map[string]interface{}{"stderr": "Usage: mv <old> <new>\n", "returncode": 1}

	case strings.HasPrefix(cmdLower, "cat "):
		if len(parts) > 1 {
			path := a.resolvePath(parts[1])
			data, err := os.ReadFile(path)
			if err != nil {
				return map[string]interface{}{"stderr": err.Error() + "\n", "returncode": 1}
			}
			return map[string]interface{}{"success": true, "stdout": gbkToUtf8(data), "returncode": 0}
		}
		return map[string]interface{}{"stderr": "Usage: cat <file>\n", "returncode": 1}

	case strings.HasPrefix(cmdLower, "stat "):
		if len(parts) > 1 {
			path := a.resolvePath(parts[1])
			info, err := os.Stat(path)
			if err != nil {
				return map[string]interface{}{"stderr": err.Error() + "\n", "returncode": 1}
			}
			t := "File"
			if info.IsDir() {
				t = "Directory"
			}
			var sb strings.Builder
			sb.WriteString(fmt.Sprintf("Path: %s\n", path))
			sb.WriteString(fmt.Sprintf("Type: %s\n", t))
			sb.WriteString(fmt.Sprintf("Size: %d bytes\n", info.Size()))
			sb.WriteString(fmt.Sprintf("Modified: %s\n", info.ModTime().Format("2006-01-02 15:04:05")))
			return map[string]interface{}{"success": true, "stdout": sb.String(), "returncode": 0}
		}
		return map[string]interface{}{"stderr": "Usage: stat <path>\n", "returncode": 1}

	case strings.HasPrefix(cmdLower, "__receive_file__ "):
		if len(parts) >= 3 {
			return a.receiveFile(parts[1], parts[2])
		}
		return map[string]interface{}{"stderr": "Invalid params\n", "returncode": 1}

	case strings.HasPrefix(cmdLower, "__send_file__ "):
		if len(parts) >= 3 {
			return a.sendFile(parts[1], parts[2])
		}
		return map[string]interface{}{"stderr": "Invalid params\n", "returncode": 1}

	default:
		return a.executeCommand(cmd, msg.Cwd, msg.Timeout)
	}
}

// receiveFile 接收文件（通过 HTTP）
func (a *Agent) receiveFile(transferID, destPath string) map[string]interface{} {
	destPath = a.resolvePath(destPath)
	url := fmt.Sprintf("%s/api/remote/file/download/%s", a.config.ServerURL, transferID)
	req, _ := http.NewRequest("GET", url, nil)
	if a.config.APIKey != "" {
		req.Header.Set("X-API-Key", a.config.APIKey)
	}
	if a.config.ClientKey != "" {
		req.Header.Set("X-Client-Key", a.config.ClientKey)
	}
	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return map[string]interface{}{"stderr": fmt.Sprintf("Download failed: %v\n", err), "returncode": 1}
	}
	defer resp.Body.Close()

	var result struct {
		Success  bool   `json:"success"`
		Data     string `json:"data"`
		Filename string `json:"filename"`
		Error    string `json:"error"`
	}
	json.NewDecoder(resp.Body).Decode(&result)
	if result.Error != "" {
		return map[string]interface{}{"stderr": result.Error + "\n", "returncode": 1}
	}
	data, err := base64.StdEncoding.DecodeString(result.Data)
	if err != nil {
		return map[string]interface{}{"stderr": fmt.Sprintf("Decode failed: %v\n", err), "returncode": 1}
	}
	if info, err := os.Stat(destPath); err == nil && info.IsDir() {
		destPath = filepath.Join(destPath, result.Filename)
	}
	os.MkdirAll(filepath.Dir(destPath), 0755)
	if err := os.WriteFile(destPath, data, 0644); err != nil {
		return map[string]interface{}{"stderr": fmt.Sprintf("Write failed: %v\n", err), "returncode": 1}
	}
	return map[string]interface{}{"success": true, "stdout": fmt.Sprintf("Saved: %s (%d bytes)\n", destPath, len(data)), "returncode": 0}
}

// saveFile 保存从 CLI 直接发送的文件
func (a *Agent) saveFile(msg *Message) map[string]interface{} {
	destPath := msg.Cmd // 目标路径存储在 Cmd 字段
	if destPath == "" {
		destPath = msg.Filename
	}
	destPath = a.resolvePath(destPath)

	// 解码 base64 数据
	data, err := base64.StdEncoding.DecodeString(msg.Data)
	if err != nil {
		return map[string]interface{}{"error": fmt.Sprintf("Decode failed: %v", err), "returncode": 1}
	}

	// 如果目标是目录，使用原文件名
	if info, err := os.Stat(destPath); err == nil && info.IsDir() {
		destPath = filepath.Join(destPath, msg.Filename)
	}

	// 创建父目录
	os.MkdirAll(filepath.Dir(destPath), 0755)

	// 写入文件
	if err := os.WriteFile(destPath, data, 0644); err != nil {
		return map[string]interface{}{"error": fmt.Sprintf("Write failed: %v", err), "returncode": 1}
	}

	fmt.Printf("  Saved: %s (%d bytes)\n", destPath, len(data))
	return map[string]interface{}{
		"success":    true,
		"stdout":     fmt.Sprintf("Saved: %s (%d bytes)\n", destPath, len(data)),
		"returncode": 0,
	}
}

// sendFile 发送文件（通过 WebSocket）
func (a *Agent) sendFile(srcPath, transferID string) map[string]interface{} {
	srcPath = a.resolvePath(srcPath)
	data, err := os.ReadFile(srcPath)
	if err != nil {
		return map[string]interface{}{"stderr": fmt.Sprintf("Read failed: %v\n", err), "returncode": 1}
	}
	msg := Message{
		Type:       "file_upload",
		TransferID: transferID,
		Filename:   filepath.Base(srcPath),
		Data:       base64.StdEncoding.EncodeToString(data),
	}
	if err := a.conn.WriteJSON(msg); err != nil {
		return map[string]interface{}{"stderr": fmt.Sprintf("Upload failed: %v\n", err), "returncode": 1}
	}
	return map[string]interface{}{"success": true, "stdout": fmt.Sprintf("Uploaded: %s (%d bytes)\n", srcPath, len(data)), "returncode": 0}
}

// connect 连接到中转服务器
func (a *Agent) connect() error {
	serverURL := a.config.ServerURL
	serverURL = strings.Replace(serverURL, "http://", "ws://", 1)
	serverURL = strings.Replace(serverURL, "https://", "wss://", 1)
	wsURL := serverURL + "/ws/agent"

	u, err := url.Parse(wsURL)
	if err != nil {
		return err
	}
	dialer := websocket.Dialer{HandshakeTimeout: 10 * time.Second}
	conn, _, err := dialer.Dial(u.String(), nil)
	if err != nil {
		return err
	}
	a.conn = conn

	authMap := map[string]string{
		"agent_id":   a.config.AgentID,
		"api_key":    a.config.APIKey,
		"client_key": a.config.ClientKey,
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
		return fmt.Errorf(resp.Error)
	}
	return nil
}

// Run 运行代理主循环
func (a *Agent) Run() {
	fmt.Println("============================================================")
	fmt.Println("  Remote Agent (WebSocket)")
	fmt.Printf("  Server: %s\n", a.config.ServerURL)
	fmt.Printf("  Agent ID: %s\n", a.config.AgentID)
	fmt.Println("============================================================")

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sigChan
		fmt.Println("\nStopping Agent...")
		if a.conn != nil {
			a.conn.Close()
		}
		os.Exit(0)
	}()

	for {
		fmt.Println("Connecting...")
		if err := a.connect(); err != nil {
			fmt.Printf("[Connection failed] %v\n", err)
			fmt.Printf("  Retry in %d seconds...\n", a.config.ReconnectSec)
			time.Sleep(time.Duration(a.config.ReconnectSec) * time.Second)
			continue
		}
		fmt.Println("[Connected] Waiting for commands...")

		go func() {
			ticker := time.NewTicker(30 * time.Second)
			defer ticker.Stop()
			for range ticker.C {
				if a.conn == nil {
					return
				}
				a.writeJSON(Message{Type: "ping"})
			}
		}()

		for {
			var msg Message
			if err := a.conn.ReadJSON(&msg); err != nil {
				fmt.Printf("[Disconnected] %v\n", err)
				os.Stdout.Sync()
				break
			}
			switch msg.Type {
			case "exec":
				// 异步处理命令，避免阻塞消息循环
				go func(m Message) {
					fmt.Printf("[Command] %s\n", m.Cmd)
					os.Stdout.Sync()
					result := a.handleCommand(&m)
					resp := Message{Type: "result", CmdID: m.CmdID, Result: result}
					a.writeJSON(resp)
					if stdout, ok := result["stdout"].(string); ok && stdout != "" {
						fmt.Print(stdout)
					}
					if stderr, ok := result["stderr"].(string); ok && stderr != "" {
						fmt.Printf("[stderr] %s", stderr)
					}
					os.Stdout.Sync()
				}(msg)
			case "pong":
			case "save_file":
				// 异步保存文件
				go func(m Message) {
					fmt.Printf("[Save File] %s -> %s\n", m.Filename, m.Cmd)
					os.Stdout.Sync()
					result := a.saveFile(&m)
					resp := Message{Type: "file_result", TransferID: m.TransferID, Result: result}
					if errMsg, ok := result["error"].(string); ok && errMsg != "" {
						resp.Error = errMsg
					}
					a.writeJSON(resp)
					os.Stdout.Sync()
				}(msg)
			}
		}
		a.conn = nil
		fmt.Printf("  Reconnecting in %d seconds...\n", a.config.ReconnectSec)
		time.Sleep(time.Duration(a.config.ReconnectSec) * time.Second)
	}
}

func main() {
	// 禁用 Quick Edit 模式，防止控制台点击导致程序暂停
	disableQuickEdit()

	configFile := flag.String("config", "", "Config file path")
	serverURL := flag.String("server", "", "Relay server URL")
	apiKey := flag.String("key", "", "API Key (for first registration)")
	keyFile := flag.String("keyfile", "", "Local key file")
	agentID := flag.String("id", "", "Agent ID")
	reconnect := flag.Int("reconnect", 5, "Reconnect interval (seconds)")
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
			*keyFile = ".agent_key"
		}
	}
	// 加载或生成 Agent ID
	idFile := cfg.IDFile
	if idFile == "" {
		idFile = ".agent_id"
	}
	idFile = filepath.Join(getExeDir(), idFile)
	
	if *agentID == "" {
		*agentID = cfg.AgentID
	}
	if *agentID == "" {
		*agentID = loadOrCreateAgentID(idFile)
	}

	clientKey := loadOrCreateKey(*keyFile)
	fmt.Printf("Server: %s\n", *serverURL)
	fmt.Printf("Agent ID: %s\n", *agentID)
	fmt.Printf("Key: %s...\n", clientKey[:16])

	config := &Config{
		ServerURL:    *serverURL,
		APIKey:       *apiKey,
		ClientKey:    clientKey,
		KeyFile:      *keyFile,
		AgentID:      *agentID,
		ReconnectSec: *reconnect,
	}
	agent := NewAgent(config)
	agent.Run()
}
