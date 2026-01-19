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
	TypeListAgents   = "list_agents"
	TypeAgents       = "agents"
	TypeAgentInfo    = "agent_info"
	TypeAgentsDetail = "agents_detail"
	TypeSetGroup     = "set_group"
	TypeAddTag       = "add_tag"
	TypeRemoveTag    = "remove_tag"

	// 批量命令
	TypeBatchExec   = "batch_exec"
	TypeBatchResult = "batch_result"

	// 历史记录
	TypeGetHistory = "get_history"
	TypeHistory    = "history"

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

	// 代理文件传输
	TypeProxyUpload   = "proxy_upload"   // 代理上传：CLI -> 跳板机 -> 内网机
	TypeProxyDownload = "proxy_download" // 代理下载：内网机 -> 跳板机 -> CLI

	// 资源下载请求（Agent 向 CLI 请求下载地址）
	TypeResourceRequest  = "resource_request"  // Agent 请求资源下载地址
	TypeResourceResponse = "resource_response" // CLI 返回预签名 URL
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

	// 分片传输字段
	ChunkIndex  int   `json:"chunk_index,omitempty"`  // 当前分片索引 (0-based)
	TotalChunks int   `json:"total_chunks,omitempty"` // 总分片数
	TotalSize   int64 `json:"total_size,omitempty"`   // 文件总大小
	ChunkSize   int   `json:"chunk_size,omitempty"`   // 分片大小

	// 进度广播字段
	Progress float64 `json:"progress,omitempty"` // 进度百分比 (0-100)
	Current  int64   `json:"current,omitempty"`  // 当前已传输字节数

	// MinIO 文件传输字段
	MinioBucket  string `json:"minio_bucket,omitempty"`  // MinIO Bucket
	MinioKey     string `json:"minio_key,omitempty"`     // MinIO Object Key
	DestPath     string `json:"dest_path,omitempty"`     // 目标路径
	PresignedURL string `json:"presigned_url,omitempty"` // 预签名 URL（Agent 无需 MinIO 配置）

	// Agent 扩展信息
	Hostname string   `json:"hostname,omitempty"`
	OS       string   `json:"os,omitempty"`
	Arch     string   `json:"arch,omitempty"`
	Version  string   `json:"version,omitempty"`
	Group    string   `json:"group,omitempty"`
	Tag      string   `json:"tag,omitempty"`
	Tags     []string `json:"tags,omitempty"`

	// 批量命令
	TargetIDs []string               `json:"target_ids,omitempty"`
	Results   map[string]interface{} `json:"results,omitempty"`

	// 历史记录
	Limit   int           `json:"limit,omitempty"`
	History []interface{} `json:"history,omitempty"`

	// 代理链路字段 (Agent → Agent 转发)
	ProxyTarget  string   `json:"proxy_target,omitempty"`  // 最终目标 Agent ID
	ProxyChain   []string `json:"proxy_chain,omitempty"`   // 代理链路 [A, B, C] 表示 A→B→C
	ProxyHop     int      `json:"proxy_hop,omitempty"`     // 当前跳数
	ProxyServer  string   `json:"proxy_server,omitempty"`  // 下一跳服务器地址
	ProxyKey     string   `json:"proxy_key,omitempty"`     // 下一跳认证密钥
	IsProxyReq   bool     `json:"is_proxy_req,omitempty"`  // 是否为代理请求
	OriginClient string   `json:"origin_client,omitempty"` // 原始客户端标识

	// 资源下载请求字段
	ResourceType string `json:"resource_type,omitempty"` // 资源类型: tool, file 等
	ResourceName string `json:"resource_name,omitempty"` // 资源名称
}

// KeyType 密钥类型
const (
	KeyTypeAgent = "agent"
	KeyTypeCLI   = "cli"
)

// TrustedKey 受信任的客户端公钥
type TrustedKey struct {
	Key       string `json:"key"`
	Name      string `json:"name"`
	Type      string `json:"type"` // agent 或 cli
	IP        string `json:"ip"`   // 注册时的客户端 IP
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
