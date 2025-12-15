// Package handler 提供消息处理功能
package handler

import (
	"encoding/base64"
	"fmt"
	"os"
	"strings"

	"remote-manager/pkg/command"

	"remote-manager/agent/core"
)

// HandleCommand 处理命令消息
func HandleCommand(a *core.Agent, msg *core.Message) map[string]interface{} {
	cmd := msg.Cmd
	cmdLower := strings.ToLower(cmd)
	parts := strings.Fields(cmd)

	switch {
	// CD 命令需要特殊处理（更新工作目录）
	case strings.HasPrefix(cmdLower, "cd "):
		path := strings.TrimSpace(cmd[3:])
		newPath := a.CmdHandler.ResolvePath(path)
		info, err := os.Stat(newPath)
		if err != nil || !info.IsDir() {
			return map[string]interface{}{"stderr": fmt.Sprintf("Directory not found: %s\n", path), "returncode": 1}
		}
		a.Cwd = newPath
		a.CmdHandler.SetCwd(newPath)
		return map[string]interface{}{"success": true, "stdout": a.Cwd + "\n", "returncode": 0}

	// 内置命令使用跨平台处理器
	case command.IsBuiltinCommand(cmd):
		result := a.CmdHandler.Execute(cmd)
		return map[string]interface{}{
			"success":    result.Success,
			"stdout":     result.Stdout,
			"stderr":     result.Stderr,
			"returncode": result.ReturnCode,
		}

	case strings.HasPrefix(cmdLower, "__receive_file__ "):
		if len(parts) >= 3 {
			return ReceiveFile(a, parts[1], parts[2])
		}
		return map[string]interface{}{"stderr": "Invalid params\n", "returncode": 1}

	case strings.HasPrefix(cmdLower, "__send_file__ "):
		if len(parts) >= 3 {
			return SendFile(a, parts[1], parts[2])
		}
		return map[string]interface{}{"stderr": "Invalid params\n", "returncode": 1}

	// 解压命令
	case strings.HasPrefix(cmdLower, "extract "):
		return HandleExtract(a, cmd, parts)

	// 压缩命令
	case strings.HasPrefix(cmdLower, "compress "):
		return HandleCompress(a, cmd, parts)

	// 初始化解压工具
	case cmdLower == "extract --init" || cmdLower == "compress --init" || cmdLower == "7z --init":
		return InitArchiveTool(a)

	// 检查解压工具状态
	case cmdLower == "7z --version" || cmdLower == "7z -v":
		return CheckArchiveTool(a)

	// 部署工具管理命令
	case cmdLower == "tools list" || cmdLower == "tools":
		return HandleToolsList(a)
	case cmdLower == "tools status":
		return HandleToolsStatus(a)
	case strings.HasPrefix(cmdLower, "tools install "):
		return HandleToolsInstall(a, parts)
	case strings.HasPrefix(cmdLower, "tools remove "):
		return HandleToolsRemove(a, parts)

	// 读取文件并返回 base64 编码（用于代理下载）
	case strings.HasPrefix(cmdLower, "base64_file "):
		filePath := strings.TrimSpace(cmd[12:])
		filePath = a.ResolvePath(filePath)
		data, err := os.ReadFile(filePath)
		if err != nil {
			return map[string]interface{}{
				"stderr":     fmt.Sprintf("Read file failed: %v\n", err),
				"returncode": 1,
			}
		}
		if len(data) > 100*1024*1024 {
			return map[string]interface{}{
				"stderr":     "File too large for proxy transfer (max 100MB)\n",
				"returncode": 1,
			}
		}
		return map[string]interface{}{
			"success":    true,
			"stdout":     base64.StdEncoding.EncodeToString(data),
			"returncode": 0,
		}

	default:
		return a.ExecuteCommand(cmd, msg.Cwd, msg.Timeout)
	}
}
