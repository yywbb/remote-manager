// Package protocol 定义通信协议和消息格式
package protocol

// MessageType 消息类型常量
const (
	// 认证相关
	TypeConnected = "connected"
	TypeError     = "error"

	// 命令执行
	TypeExec   = "exec"
	TypeResult = "result"

	// Agent 管理
	TypeListAgents = "list_agents"
	TypeAgents     = "agents"

	// 文件传输
	TypeFileUpload   = "file_upload"
	TypeFileToAgent  = "file_to_agent"
	TypeFileDownload = "file_download"
	TypeFileData     = "file_data"
	TypeFileNotFound = "file_not_found"
	TypeFileResult   = "file_result"
	TypeSaveFile     = "save_file"
	TypeFileUploaded = "file_uploaded"

	// 心跳
	TypePing = "ping"
	TypePong = "pong"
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

// CommandResult 命令执行结果
type CommandResult struct {
	Success    bool   `json:"success"`
	Stdout     string `json:"stdout"`
	Stderr     string `json:"stderr"`
	ReturnCode int    `json:"returncode"`
	Error      string `json:"error,omitempty"`
}

// NewResult 创建命令结果 map
func NewResult(success bool, stdout, stderr string, returnCode int) map[string]interface{} {
	return map[string]interface{}{
		"success":    success,
		"stdout":     stdout,
		"stderr":     stderr,
		"returncode": returnCode,
	}
}

// NewErrorResult 创建错误结果 map
func NewErrorResult(err string) map[string]interface{} {
	return map[string]interface{}{
		"error":      err,
		"returncode": 1,
	}
}
