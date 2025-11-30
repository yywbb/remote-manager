// Package crypto 提供安全的密钥生成和处理功能
package crypto

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
)

const (
	// DefaultKeyLength 默认密钥长度（字节）
	DefaultKeyLength = 32
	// DefaultIDLength 默认 ID 长度（字节）
	DefaultIDLength = 8
)

// GenerateSecureKey 生成安全的随机密钥
// 使用 crypto/rand 确保密码学安全的随机性
func GenerateSecureKey(length int) (string, error) {
	if length <= 0 {
		length = DefaultKeyLength
	}
	bytes := make([]byte, length)
	if _, err := rand.Read(bytes); err != nil {
		return "", fmt.Errorf("failed to generate secure key: %w", err)
	}
	return hex.EncodeToString(bytes), nil
}

// GenerateAPIKey 生成 API 密钥（64 字符 hex）
func GenerateAPIKey() (string, error) {
	return GenerateSecureKey(DefaultKeyLength)
}

// GenerateClientKey 生成客户端密钥（64 字符 hex）
func GenerateClientKey() (string, error) {
	return GenerateSecureKey(DefaultKeyLength)
}

// GenerateAgentID 生成 Agent ID
// 格式: AGENT-XXXXXXXX (大写字母和数字)
func GenerateAgentID() (string, error) {
	const charset = "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	bytes := make([]byte, DefaultIDLength)
	if _, err := rand.Read(bytes); err != nil {
		return "", fmt.Errorf("failed to generate agent ID: %w", err)
	}
	result := make([]byte, DefaultIDLength)
	for i, b := range bytes {
		result[i] = charset[int(b)%len(charset)]
	}
	return "AGENT-" + string(result), nil
}

// GenerateTransferID 生成文件传输 ID（16 字符 hex）
func GenerateTransferID() (string, error) {
	return GenerateSecureKey(8)
}

// GenerateCmdID 生成命令 ID（16 字符 hex）
func GenerateCmdID() (string, error) {
	return GenerateSecureKey(8)
}

// LoadOrCreateKey 从文件加载密钥，不存在则创建
func LoadOrCreateKey(keyFile string) (string, error) {
	// 尝试读取现有密钥
	if data, err := os.ReadFile(keyFile); err == nil {
		key := strings.TrimSpace(string(data))
		if len(key) >= 32 {
			return key, nil
		}
	}

	// 生成新密钥
	key, err := GenerateClientKey()
	if err != nil {
		return "", err
	}

	// 保存到文件
	if err := os.WriteFile(keyFile, []byte(key), 0600); err != nil {
		return "", fmt.Errorf("failed to save key to %s: %w", keyFile, err)
	}

	return key, nil
}

// LoadOrCreateAgentID 从文件加载 Agent ID，不存在则创建
func LoadOrCreateAgentID(idFile string) (string, error) {
	// 尝试读取现有 ID
	if data, err := os.ReadFile(idFile); err == nil {
		id := strings.TrimSpace(string(data))
		if len(id) >= 8 {
			return id, nil
		}
	}

	// 生成新 ID
	id, err := GenerateAgentID()
	if err != nil {
		return "", err
	}

	// 保存到文件
	if err := os.WriteFile(idFile, []byte(id), 0600); err != nil {
		return "", fmt.Errorf("failed to save agent ID to %s: %w", idFile, err)
	}

	return id, nil
}

// ValidateKey 验证密钥格式
func ValidateKey(key string) bool {
	if len(key) < 32 {
		return false
	}
	// 检查是否是有效的 hex 字符
	for _, c := range key {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}
