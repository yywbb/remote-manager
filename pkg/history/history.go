// Package history 提供命令历史和审计日志功能
package history

import (
	"encoding/json"
	"os"
	"sync"
	"time"
)

// CommandRecord 命令执行记录
type CommandRecord struct {
	ID         string    `json:"id"`
	AgentID    string    `json:"agent_id"`
	ClientKey  string    `json:"client_key,omitempty"`
	Command    string    `json:"command"`
	Cwd        string    `json:"cwd,omitempty"`
	StartTime  time.Time `json:"start_time"`
	EndTime    time.Time `json:"end_time,omitempty"`
	Duration   int64     `json:"duration_ms,omitempty"`
	Success    bool      `json:"success"`
	ReturnCode int       `json:"return_code"`
	Stdout     string    `json:"stdout,omitempty"`
	Stderr     string    `json:"stderr,omitempty"`
	Error      string    `json:"error,omitempty"`
}

// AuditEvent 审计事件
type AuditEvent struct {
	ID        string                 `json:"id"`
	Timestamp time.Time              `json:"timestamp"`
	Type      string                 `json:"type"` // auth, command, file, admin
	Action    string                 `json:"action"`
	AgentID   string                 `json:"agent_id,omitempty"`
	ClientKey string                 `json:"client_key,omitempty"`
	ClientIP  string                 `json:"client_ip,omitempty"`
	Success   bool                   `json:"success"`
	Details   map[string]interface{} `json:"details,omitempty"`
}

// AuditType 审计类型常量
const (
	AuditTypeAuth    = "auth"
	AuditTypeCommand = "command"
	AuditTypeFile    = "file"
	AuditTypeAdmin   = "admin"
)

// Store 历史记录存储
type Store struct {
	mu           sync.RWMutex
	commands     []*CommandRecord
	audits       []*AuditEvent
	maxCommands  int
	maxAudits    int
	commandFile  string
	auditFile    string
	persistAsync bool
}

// Config 存储配置
type Config struct {
	CommandFile  string
	AuditFile    string
	MaxCommands  int
	MaxAudits    int
	PersistAsync bool
}

// DefaultConfig 默认配置
func DefaultConfig() *Config {
	return &Config{
		CommandFile:  "command_history.json",
		AuditFile:    "audit_log.json",
		MaxCommands:  1000,
		MaxAudits:    10000,
		PersistAsync: true,
	}
}

// NewStore 创建历史存储
func NewStore(cfg *Config) *Store {
	if cfg == nil {
		cfg = DefaultConfig()
	}
	s := &Store{
		commands:     make([]*CommandRecord, 0),
		audits:       make([]*AuditEvent, 0),
		maxCommands:  cfg.MaxCommands,
		maxAudits:    cfg.MaxAudits,
		commandFile:  cfg.CommandFile,
		auditFile:    cfg.AuditFile,
		persistAsync: cfg.PersistAsync,
	}
	s.load()
	return s
}

// load 加载历史数据
func (s *Store) load() {
	// 加载命令历史
	if s.commandFile != "" {
		if data, err := os.ReadFile(s.commandFile); err == nil {
			json.Unmarshal(data, &s.commands)
		}
	}
	// 加载审计日志
	if s.auditFile != "" {
		if data, err := os.ReadFile(s.auditFile); err == nil {
			json.Unmarshal(data, &s.audits)
		}
	}
}

// saveCommands 保存命令历史
func (s *Store) saveCommands() {
	if s.commandFile == "" {
		return
	}
	data, _ := json.MarshalIndent(s.commands, "", "  ")
	os.WriteFile(s.commandFile, data, 0644)
}

// saveAudits 保存审计日志
func (s *Store) saveAudits() {
	if s.auditFile == "" {
		return
	}
	data, _ := json.MarshalIndent(s.audits, "", "  ")
	os.WriteFile(s.auditFile, data, 0644)
}

// AddCommand 添加命令记录
func (s *Store) AddCommand(record *CommandRecord) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.commands = append(s.commands, record)
	// 超过限制时删除旧记录
	if len(s.commands) > s.maxCommands {
		s.commands = s.commands[len(s.commands)-s.maxCommands:]
	}

	if s.persistAsync {
		go s.saveCommands()
	} else {
		s.saveCommands()
	}
}

// AddAudit 添加审计事件
func (s *Store) AddAudit(event *AuditEvent) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if event.Timestamp.IsZero() {
		event.Timestamp = time.Now()
	}
	s.audits = append(s.audits, event)
	// 超过限制时删除旧记录
	if len(s.audits) > s.maxAudits {
		s.audits = s.audits[len(s.audits)-s.maxAudits:]
	}

	if s.persistAsync {
		go s.saveAudits()
	} else {
		s.saveAudits()
	}
}

// GetCommands 获取命令历史
func (s *Store) GetCommands(limit int) []*CommandRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if limit <= 0 || limit > len(s.commands) {
		limit = len(s.commands)
	}
	result := make([]*CommandRecord, limit)
	copy(result, s.commands[len(s.commands)-limit:])
	return result
}

// GetCommandsByAgent 获取指定 Agent 的命令历史
func (s *Store) GetCommandsByAgent(agentID string, limit int) []*CommandRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()

	result := make([]*CommandRecord, 0)
	for i := len(s.commands) - 1; i >= 0 && len(result) < limit; i-- {
		if s.commands[i].AgentID == agentID {
			result = append(result, s.commands[i])
		}
	}
	return result
}

// GetAudits 获取审计日志
func (s *Store) GetAudits(limit int) []*AuditEvent {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if limit <= 0 || limit > len(s.audits) {
		limit = len(s.audits)
	}
	result := make([]*AuditEvent, limit)
	copy(result, s.audits[len(s.audits)-limit:])
	return result
}

// GetAuditsByType 按类型获取审计日志
func (s *Store) GetAuditsByType(auditType string, limit int) []*AuditEvent {
	s.mu.RLock()
	defer s.mu.RUnlock()

	result := make([]*AuditEvent, 0)
	for i := len(s.audits) - 1; i >= 0 && len(result) < limit; i-- {
		if s.audits[i].Type == auditType {
			result = append(result, s.audits[i])
		}
	}
	return result
}

// GetAuditsByAgent 按 Agent 获取审计日志
func (s *Store) GetAuditsByAgent(agentID string, limit int) []*AuditEvent {
	s.mu.RLock()
	defer s.mu.RUnlock()

	result := make([]*AuditEvent, 0)
	for i := len(s.audits) - 1; i >= 0 && len(result) < limit; i-- {
		if s.audits[i].AgentID == agentID {
			result = append(result, s.audits[i])
		}
	}
	return result
}

// SearchCommands 搜索命令历史
func (s *Store) SearchCommands(keyword string, limit int) []*CommandRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()

	result := make([]*CommandRecord, 0)
	for i := len(s.commands) - 1; i >= 0 && len(result) < limit; i-- {
		cmd := s.commands[i]
		if contains(cmd.Command, keyword) || contains(cmd.AgentID, keyword) {
			result = append(result, cmd)
		}
	}
	return result
}

// contains 检查字符串是否包含子串（简单实现）
func contains(s, substr string) bool {
	return len(s) >= len(substr) && (s == substr || len(substr) == 0 ||
		(len(s) > 0 && len(substr) > 0 && findSubstring(s, substr)))
}

func findSubstring(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}

// Stats 统计信息
type Stats struct {
	TotalCommands   int `json:"total_commands"`
	SuccessCommands int `json:"success_commands"`
	FailedCommands  int `json:"failed_commands"`
	TotalAudits     int `json:"total_audits"`
}

// GetStats 获取统计信息
func (s *Store) GetStats() *Stats {
	s.mu.RLock()
	defer s.mu.RUnlock()

	stats := &Stats{
		TotalCommands: len(s.commands),
		TotalAudits:   len(s.audits),
	}
	for _, cmd := range s.commands {
		if cmd.Success {
			stats.SuccessCommands++
		} else {
			stats.FailedCommands++
		}
	}
	return stats
}
