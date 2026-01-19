// 辅助函数和安全检查

package main

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// parsePathPair 解析路径对，处理 Windows 驱动器号
// 格式: local:remote 或 C:\local:D:\remote
func parsePathPair(s string) []string {
	parts := strings.Split(s, ":")
	if len(parts) < 2 {
		return nil
	}
	var result []string
	for i := 0; i < len(parts); i++ {
		if len(parts[i]) == 1 && i+1 < len(parts) {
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
		return true
	}
	path = strings.ToLower(strings.ReplaceAll(path, "\\", "/"))
	baseDir = strings.ToLower(strings.ReplaceAll(baseDir, "\\", "/"))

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

	if !dangerousCommands[cmdName] {
		return false, ""
	}

	paths := extractPathsFromCommand(cmd)
	for _, p := range paths {
		if strings.HasPrefix(p, "-") {
			continue
		}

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

// printHelp 打印帮助信息
func printHelp() {
	fmt.Println("Commands:")
	fmt.Println("  ls [path]              - List remote directory (Windows: dir, ll)")
	fmt.Println("  cd <path>              - Change remote directory")
	fmt.Println("  pwd                    - Print current directory")
	fmt.Println("  cat <file>             - View file content (Windows: type)")
	fmt.Println("  head <file> [-n N]     - View first N lines (default: 10)")
	fmt.Println("  tail <file> [-n N]     - View last N lines (default: 10)")
	fmt.Println("  wc <file>              - Count lines/words/bytes")
	fmt.Println("  stat <file>            - Show file information")
	fmt.Println("  mkdir <path>           - Create directory")
	fmt.Println("  rm [-rf] <path>        - Remove file/directory (Windows: del)")
	fmt.Println("  rmdir <path>           - Remove empty directory (Windows: rd)")
	fmt.Println("  cp [-rf] <src> <dst>   - Copy file/directory (Windows: copy)")
	fmt.Println("  mv [-f] <old> <new>    - Move/rename (Windows: move, ren)")
	fmt.Println("  touch <file>           - Create empty file")
	fmt.Println("  df                     - Show disk space")
	fmt.Println("  du <path>              - Show directory size")
	fmt.Println("  whoami                 - Current user")
	fmt.Println("  hostname               - Hostname")
	fmt.Println("  uname [-a]             - System information")
	fmt.Println("  env [VAR]              - Environment variables")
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
	fmt.Println("Tools Management:")
	fmt.Println("  tools / tools list      - List available tools")
	fmt.Println("  tools status           - Show installed tools")
	fmt.Println("  tools install <name>   - Install tool (nginx/jdk/python/mysql/winsw)")
	fmt.Println("  tools remove <name>    - Remove installed tool")
	fmt.Println()
	fmt.Println("Supported formats: zip, 7z, tar, gzip, bzip2, xz")
}
