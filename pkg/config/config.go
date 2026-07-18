// Package config 提供配置管理功能
package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
)

// RelayConfig Relay 服务器配置
type RelayConfig struct {
	ListenAddress string `json:"listen_address"`
	Port          int    `json:"port"`
	Key           string `json:"key"`
	KeysFile      string `json:"keys_file"`
	LogFile       string `json:"log_file"`
	TLS           struct {
		Enabled  bool   `json:"enabled"`
		CertFile string `json:"cert_file"`
		KeyFile  string `json:"key_file"`
	} `json:"tls"`
	Auth struct {
		Enabled       bool   `json:"enabled"`
		UsersFile     string `json:"users_file"`
		SessionTTL    int    `json:"session_ttl_hours"`
		AdminUser     string `json:"admin_user"`
		AdminPassword string `json:"admin_password"`
	} `json:"auth"`
	Policy struct {
		Enabled     bool   `json:"enabled"`
		PolicyFile  string `json:"policy_file"`
		AuditFile   string `json:"audit_file"`
		MaxAuditLog int    `json:"max_audit_log"`
	} `json:"policy"`
	MinIO MinIOConfig `json:"minio"`
}

// MinIOConfig MinIO 配置
type MinIOConfig struct {
	Endpoint  string `json:"endpoint"`
	AccessKey string `json:"access_key"`
	SecretKey string `json:"secret_key"`
	Bucket    string `json:"bucket"`
	UseSSL    bool   `json:"use_ssl"`
}

// AutoUpdateConfig 自动更新配置
type AutoUpdateConfig struct {
	Enabled        bool `json:"enabled"`         // 是否启用自动更新
	CheckInterval  int  `json:"check_interval"`  // 检查间隔（小时）
	AutoInstall    bool `json:"auto_install"`    // 自动安装（默认true）
	AutoRestart    bool `json:"auto_restart"`    // 自动重启（默认false）
	VerifyChecksum bool `json:"verify_checksum"` // 验证SHA256（默认true）
}

// ProxyTargetConfig 代理目标配置
type ProxyTargetConfig struct {
	ID        string `json:"id"`         // 目标 Agent ID
	Server    string `json:"server"`     // 目标 Relay 服务器地址
	APIKey    string `json:"api_key"`    // API 密钥
	ClientKey string `json:"client_key"` // 客户端密钥
}

// AgentConfig Agent 配置
type AgentConfig struct {
	Server       string              `json:"server"`
	Key          string              `json:"key"`
	AgentID      string              `json:"agent_id"`
	Tag          string              `json:"tag"`
	IDFile       string              `json:"idfile"`
	ReconnectSec int                 `json:"reconnect_sec"`
	MinIO        MinIOConfig         `json:"minio"`
	ProxyTargets []ProxyTargetConfig `json:"proxy_targets"` // 代理目标列表
	AutoUpdate   AutoUpdateConfig    `json:"auto_update"`   // 新增
}

// CLIConfig CLI 客户端配置
type CLIConfig struct {
	Server  string      `json:"server"`
	Key     string      `json:"key"`
	Target  string      `json:"target"`
	Timeout int         `json:"timeout"`
	MinIO   MinIOConfig `json:"minio"`
}

// DefaultRelayConfig 返回默认 Relay 配置
func DefaultRelayConfig() *RelayConfig {
	return &RelayConfig{
		Port:     8850,
		KeysFile: "trusted_keys.json",
	}
}

// DefaultMinIOConfig 返回默认 MinIO 配置
func DefaultMinIOConfig() MinIOConfig {
	return MinIOConfig{
		Bucket: "remote-manager",
	}
}

// DefaultAutoUpdateConfig 默认自动更新配置
func DefaultAutoUpdateConfig() AutoUpdateConfig {
	return AutoUpdateConfig{
		Enabled:        false, // 默认关闭，需手动启用
		CheckInterval:  24,    // 每24小时检查一次
		AutoInstall:    true,  // 自动安装
		AutoRestart:    false, // 需手动重启
		VerifyChecksum: true,  // 强制验证
	}
}

// DefaultAgentConfig 返回默认 Agent 配置
func DefaultAgentConfig() *AgentConfig {
	return &AgentConfig{
		Server:       "http://localhost:8851",
		IDFile:       ".agent_id",
		ReconnectSec: 5,
		MinIO:        DefaultMinIOConfig(),
		AutoUpdate:   DefaultAutoUpdateConfig(),
	}
}

// DefaultCLIConfig 返回默认 CLI 配置
func DefaultCLIConfig() *CLIConfig {
	return &CLIConfig{
		Server:  "http://localhost:8851",
		Target:  "default",
		Timeout: 60,
		MinIO:   DefaultMinIOConfig(),
	}
}

// LoadRelayConfig 加载 Relay 配置
func LoadRelayConfig(configFile string) (*RelayConfig, error) {
	cfg := DefaultRelayConfig()
	if err := loadJSON(configFile, cfg); err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("failed to load relay config: %w", err)
	}
	applyRelayEnv(cfg)
	if err := validateRelayConfig(cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}

// LoadAgentConfig 加载 Agent 配置
func LoadAgentConfig(configFile string) (*AgentConfig, error) {
	cfg := DefaultAgentConfig()
	if err := loadJSON(configFile, cfg); err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("failed to load agent config: %w", err)
	}
	applyAgentEnv(cfg)
	if err := validateAgentConfig(cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}

// LoadCLIConfig 加载 CLI 配置
func LoadCLIConfig(configFile string) (*CLIConfig, error) {
	cfg := DefaultCLIConfig()
	if err := loadJSON(configFile, cfg); err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("failed to load cli config: %w", err)
	}
	applyCLIEnv(cfg)
	if err := validateCLIConfig(cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}

// loadJSON 从 JSON 文件加载配置
func loadJSON(file string, v interface{}) error {
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

// applyRelayEnv 应用环境变量覆盖 Relay 配置
func applyRelayEnv(cfg *RelayConfig) {
	if listenAddress := os.Getenv("RELAY_LISTEN_ADDRESS"); listenAddress != "" {
		cfg.ListenAddress = listenAddress
	}
	if port := os.Getenv("RELAY_PORT"); port != "" {
		if p, err := strconv.Atoi(port); err == nil {
			cfg.Port = p
		}
	}
	if key := os.Getenv("RELAY_API_KEY"); key != "" {
		cfg.Key = key
	}
	if keysFile := os.Getenv("RELAY_KEYS_FILE"); keysFile != "" {
		cfg.KeysFile = keysFile
	}
	if logFile := os.Getenv("RELAY_LOG_FILE"); logFile != "" {
		cfg.LogFile = logFile
	}
	// TLS 环境变量
	if tlsEnabled := os.Getenv("RELAY_TLS_ENABLED"); tlsEnabled == "true" || tlsEnabled == "1" {
		cfg.TLS.Enabled = true
	}
	if certFile := os.Getenv("RELAY_TLS_CERT"); certFile != "" {
		cfg.TLS.CertFile = certFile
	}
	if keyFile := os.Getenv("RELAY_TLS_KEY"); keyFile != "" {
		cfg.TLS.KeyFile = keyFile
	}
}

// applyAgentEnv 应用环境变量覆盖 Agent 配置
func applyAgentEnv(cfg *AgentConfig) {
	if server := os.Getenv("AGENT_SERVER"); server != "" {
		cfg.Server = server
	}
	if key := os.Getenv("AGENT_API_KEY"); key != "" {
		cfg.Key = key
	}
	if agentID := os.Getenv("AGENT_ID"); agentID != "" {
		cfg.AgentID = agentID
	}
}

// applyCLIEnv 应用环境变量覆盖 CLI 配置
func applyCLIEnv(cfg *CLIConfig) {
	if server := os.Getenv("CLI_SERVER"); server != "" {
		cfg.Server = server
	}
	if key := os.Getenv("CLI_API_KEY"); key != "" {
		cfg.Key = key
	}
	if target := os.Getenv("CLI_TARGET"); target != "" {
		cfg.Target = target
	}
}

// validateRelayConfig 验证 Relay 配置
func validateRelayConfig(cfg *RelayConfig) error {
	if cfg.Port <= 0 || cfg.Port > 65535 {
		return fmt.Errorf("invalid port: %d (must be 1-65535)", cfg.Port)
	}
	// 验证 TLS 配置
	if cfg.TLS.Enabled {
		if cfg.TLS.CertFile == "" {
			return fmt.Errorf("TLS enabled but cert_file not specified")
		}
		if cfg.TLS.KeyFile == "" {
			return fmt.Errorf("TLS enabled but key_file not specified")
		}
	}
	return nil
}

// validateAgentConfig 验证 Agent 配置
func validateAgentConfig(cfg *AgentConfig) error {
	if cfg.Server == "" {
		return fmt.Errorf("server URL is required")
	}
	if cfg.ReconnectSec < 1 {
		cfg.ReconnectSec = 5
	}
	return nil
}

// validateCLIConfig 验证 CLI 配置
func validateCLIConfig(cfg *CLIConfig) error {
	if cfg.Server == "" {
		return fmt.Errorf("server URL is required")
	}
	if cfg.Timeout < 1 {
		cfg.Timeout = 60
	}
	return nil
}

// GetExeDir 获取可执行文件所在目录
func GetExeDir() string {
	exe, err := os.Executable()
	if err != nil {
		return "."
	}
	return filepath.Dir(exe)
}
