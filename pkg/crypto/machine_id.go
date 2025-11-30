// Package crypto 机器唯一标识生成
package crypto

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// GetMachineID 获取机器唯一标识
// Windows: 使用 MachineGuid
// Linux/Mac: 使用 /etc/machine-id 或 hostname
func GetMachineID() (string, error) {
	var rawID string
	var err error

	switch runtime.GOOS {
	case "windows":
		rawID, err = getWindowsMachineID()
	case "linux":
		rawID, err = getLinuxMachineID()
	case "darwin":
		rawID, err = getMacMachineID()
	default:
		rawID, err = getFallbackMachineID()
	}

	if err != nil || rawID == "" {
		rawID, err = getFallbackMachineID()
	}

	if err != nil {
		return "", err
	}

	// 对原始 ID 进行 hash，生成固定长度的标识
	return hashMachineID(rawID), nil
}

// getWindowsMachineID 获取 Windows 机器 GUID
func getWindowsMachineID() (string, error) {
	// 从注册表读取 MachineGuid
	cmd := exec.Command("reg", "query", 
		`HKEY_LOCAL_MACHINE\SOFTWARE\Microsoft\Cryptography`, 
		"/v", "MachineGuid")
	output, err := cmd.Output()
	if err != nil {
		return "", err
	}

	// 解析输出，提取 GUID
	lines := strings.Split(string(output), "\n")
	for _, line := range lines {
		if strings.Contains(line, "MachineGuid") {
			parts := strings.Fields(line)
			if len(parts) >= 3 {
				return parts[len(parts)-1], nil
			}
		}
	}

	return "", nil
}

// getLinuxMachineID 获取 Linux 机器 ID
func getLinuxMachineID() (string, error) {
	// 尝试读取 /etc/machine-id
	if data, err := os.ReadFile("/etc/machine-id"); err == nil {
		return strings.TrimSpace(string(data)), nil
	}

	// 备选：/var/lib/dbus/machine-id
	if data, err := os.ReadFile("/var/lib/dbus/machine-id"); err == nil {
		return strings.TrimSpace(string(data)), nil
	}

	return getFallbackMachineID()
}

// getMacMachineID 获取 macOS 机器 ID
func getMacMachineID() (string, error) {
	// 使用 IOPlatformUUID
	cmd := exec.Command("ioreg", "-rd1", "-c", "IOPlatformExpertDevice")
	output, err := cmd.Output()
	if err != nil {
		return getFallbackMachineID()
	}

	lines := strings.Split(string(output), "\n")
	for _, line := range lines {
		if strings.Contains(line, "IOPlatformUUID") {
			parts := strings.Split(line, "=")
			if len(parts) >= 2 {
				uuid := strings.TrimSpace(parts[1])
				uuid = strings.Trim(uuid, `"`)
				return uuid, nil
			}
		}
	}

	return getFallbackMachineID()
}

// getFallbackMachineID 备选方案：使用 hostname + 用户名
func getFallbackMachineID() (string, error) {
	hostname, _ := os.Hostname()
	username := os.Getenv("USERNAME")
	if username == "" {
		username = os.Getenv("USER")
	}
	return hostname + "-" + username, nil
}

// hashMachineID 对机器 ID 进行 hash，生成 64 字符的标识
func hashMachineID(rawID string) string {
	// 添加固定盐值，避免直接暴露原始机器信息
	salt := "remote-cli-v2"
	hash := sha256.Sum256([]byte(salt + rawID))
	return hex.EncodeToString(hash[:])
}

// GetMachineKey 获取基于机器的客户端密钥
// 同一台机器始终返回相同的密钥
func GetMachineKey() (string, error) {
	return GetMachineID()
}
