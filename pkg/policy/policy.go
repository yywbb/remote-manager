// Package policy 提供基于 OPA 的命令审计和策略检查功能
package policy

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/open-policy-agent/opa/rego"
)

// DefaultPolicy 默认安全策略
const DefaultPolicy = `
package command.authz

import future.keywords.in

# 默认拒绝危险命令
default allow = true
default dangerous = false

# 危险命令模式（完全匹配或包含）
dangerous_patterns = [
    "rm -rf /",
    "rm -rf /*",
    "rm -rf ~",
    "rm -rf .",
    "> /dev/sda",
    "> /dev/hda",
    "mkfs.",
    ":(){:|:&};:",
    "chmod -R 777 /",
    "chown -R",
    "dd if=/dev/zero",
    "dd if=/dev/random",
]

# 危险命令前缀
dangerous_prefixes = [
    "rm -rf /",
    "sudo rm -rf /",
    "mv /* ",
    "mv / ",
    "dd if=",
    "mkfs",
    "> /dev/",
    "wget http",
    "curl http",
]

# 危险命令后缀（管道执行）
dangerous_suffixes = [
    "| sh",
    "| bash",
    "| zsh",
    "|sh",
    "|bash",
    "| sudo sh",
    "| sudo bash",
]

# 需要审核的高危命令前缀
audit_required_prefixes = [
    "sudo ",
    "su ",
    "chmod ",
    "chown ",
    "kill ",
    "killall ",
    "pkill ",
    "shutdown",
    "reboot",
    "halt",
    "poweroff",
    "systemctl stop",
    "systemctl disable",
    "service ",
    "iptables ",
    "firewall-cmd",
    "rm -r",
    "rm -f",
    "rmdir",
    "mv /",
    "cp /",
]

# 检查是否为危险命令
dangerous {
    some pattern in dangerous_patterns
    contains(input.command, pattern)
}

dangerous {
    some prefix in dangerous_prefixes
    startswith(input.command, prefix)
}

dangerous {
    some suffix in dangerous_suffixes
    endswith(input.command, suffix)
}

# 如果是危险命令则拒绝
allow = false {
    dangerous
}

# 检查是否需要审核
audit_required {
    some prefix in audit_required_prefixes
    startswith(input.command, prefix)
}

# 获取拒绝原因
deny_reason = "危险命令: 可能导致系统损坏" {
    dangerous
}
`

// CheckResult 策略检查结果
type CheckResult struct {
	Allowed       bool   `json:"allowed"`
	Dangerous     bool   `json:"dangerous"`
	AuditRequired bool   `json:"audit_required"`
	DenyReason    string `json:"deny_reason,omitempty"`
	Command       string `json:"command"`
	AgentID       string `json:"agent_id"`
	Timestamp     string `json:"timestamp"`
}

// AuditLog 审计日志条目
type AuditLog struct {
	ID        string       `json:"id"`
	Timestamp string       `json:"timestamp"`
	AgentID   string       `json:"agent_id"`
	Username  string       `json:"username,omitempty"`
	Command   string       `json:"command"`
	Result    *CheckResult `json:"result"`
	Executed  bool         `json:"executed"`
}

// Manager 策略管理器
type Manager struct {
	mu          sync.RWMutex
	enabled     bool
	policyPath  string
	auditPath   string
	query       rego.PreparedEvalQuery
	auditLogs   []AuditLog
	maxAuditLog int
}

// Config 策略配置
type Config struct {
	Enabled     bool   `json:"enabled"`
	PolicyFile  string `json:"policy_file"`
	AuditFile   string `json:"audit_file"`
	MaxAuditLog int    `json:"max_audit_log"`
}

// NewManager 创建策略管理器
func NewManager(cfg Config) (*Manager, error) {
	m := &Manager{
		enabled:     cfg.Enabled,
		policyPath:  cfg.PolicyFile,
		auditPath:   cfg.AuditFile,
		maxAuditLog: cfg.MaxAuditLog,
	}

	if m.maxAuditLog == 0 {
		m.maxAuditLog = 10000
	}

	if !m.enabled {
		return m, nil
	}

	// 加载策略
	if err := m.loadPolicy(); err != nil {
		return nil, err
	}

	// 加载审计日志
	m.loadAuditLogs()

	return m, nil
}

// loadPolicy 加载策略文件
func (m *Manager) loadPolicy() error {
	var policyContent string

	if m.policyPath != "" {
		data, err := os.ReadFile(m.policyPath)
		if err != nil {
			if os.IsNotExist(err) {
				// 策略文件不存在，创建默认策略
				if err := os.WriteFile(m.policyPath, []byte(DefaultPolicy), 0644); err != nil {
					return fmt.Errorf("failed to create default policy: %w", err)
				}
				policyContent = DefaultPolicy
			} else {
				return fmt.Errorf("failed to read policy file: %w", err)
			}
		} else {
			policyContent = string(data)
		}
	} else {
		policyContent = DefaultPolicy
	}

	// 编译策略
	ctx := context.Background()
	query, err := rego.New(
		rego.Query("data.command.authz"),
		rego.Module("policy.rego", policyContent),
	).PrepareForEval(ctx)

	if err != nil {
		return fmt.Errorf("failed to compile policy: %w", err)
	}

	m.query = query
	return nil
}

// loadAuditLogs 加载审计日志
func (m *Manager) loadAuditLogs() {
	if m.auditPath == "" {
		m.auditPath = "audit_log.json"
	}

	data, err := os.ReadFile(m.auditPath)
	if err != nil {
		m.auditLogs = make([]AuditLog, 0)
		return
	}

	json.Unmarshal(data, &m.auditLogs)
}

// saveAuditLogs 保存审计日志
func (m *Manager) saveAuditLogs() {
	if len(m.auditLogs) > m.maxAuditLog {
		m.auditLogs = m.auditLogs[len(m.auditLogs)-m.maxAuditLog:]
	}

	data, _ := json.MarshalIndent(m.auditLogs, "", "  ")
	os.WriteFile(m.auditPath, data, 0644)
}

// Check 检查命令是否允许执行
func (m *Manager) Check(agentID, command string) *CheckResult {
	result := &CheckResult{
		Allowed:   true,
		Command:   command,
		AgentID:   agentID,
		Timestamp: time.Now().Format(time.RFC3339),
	}

	if !m.enabled {
		return result
	}

	// 清理命令
	cmd := strings.TrimSpace(command)
	if cmd == "" {
		return result
	}

	// 执行策略检查
	ctx := context.Background()
	input := map[string]interface{}{
		"command":  cmd,
		"agent_id": agentID,
	}

	results, err := m.query.Eval(ctx, rego.EvalInput(input))
	if err != nil || len(results) == 0 {
		return result
	}

	// 解析结果
	if len(results) > 0 && len(results[0].Expressions) > 0 {
		if data, ok := results[0].Expressions[0].Value.(map[string]interface{}); ok {
			if allow, ok := data["allow"].(bool); ok {
				result.Allowed = allow
			}
			if dangerous, ok := data["dangerous"].(bool); ok {
				result.Dangerous = dangerous
			}
			if auditRequired, ok := data["audit_required"].(bool); ok {
				result.AuditRequired = auditRequired
			}
			if reason, ok := data["deny_reason"].(string); ok {
				result.DenyReason = reason
			}
		}
	}

	return result
}

// Audit 记录审计日志
func (m *Manager) Audit(agentID, username, command string, result *CheckResult, executed bool) {
	if !m.enabled {
		return
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	log := AuditLog{
		ID:        fmt.Sprintf("%d", time.Now().UnixNano()),
		Timestamp: time.Now().Format(time.RFC3339),
		AgentID:   agentID,
		Username:  username,
		Command:   command,
		Result:    result,
		Executed:  executed,
	}

	m.auditLogs = append(m.auditLogs, log)
	m.saveAuditLogs()
}

// GetAuditLogs 获取审计日志
func (m *Manager) GetAuditLogs(limit int) []AuditLog {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if limit <= 0 || limit > len(m.auditLogs) {
		limit = len(m.auditLogs)
	}

	start := len(m.auditLogs) - limit
	if start < 0 {
		start = 0
	}

	result := make([]AuditLog, limit)
	copy(result, m.auditLogs[start:])
	return result
}

// GetBlockedCommands 获取被拦截的命令
func (m *Manager) GetBlockedCommands(limit int) []AuditLog {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var blocked []AuditLog
	for i := len(m.auditLogs) - 1; i >= 0 && len(blocked) < limit; i-- {
		if !m.auditLogs[i].Executed {
			blocked = append(blocked, m.auditLogs[i])
		}
	}
	return blocked
}

// ReloadPolicy 重新加载策略
func (m *Manager) ReloadPolicy() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.loadPolicy()
}

// IsEnabled 检查策略是否启用
func (m *Manager) IsEnabled() bool {
	return m.enabled
}
