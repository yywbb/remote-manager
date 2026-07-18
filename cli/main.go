// Remote CLI
// 远程命令行客户端，通过中转服务器控制远程 Agent

package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"remote-manager/pkg/config"
	"remote-manager/pkg/crypto"
	"remote-manager/pkg/updater"
)

func main() {
	configFile := flag.String("config", "", "Config file path")
	serverURL := flag.String("server", "", "Relay server URL")
	apiKey := flag.String("key", "", "API Key (for first registration)")
	targetID := flag.String("target", "", "Target Agent ID")
	execCmd := flag.String("exec", "", "Execute command and exit")
	uploadFile := flag.String("upload", "", "Upload file: local:remote")
	downloadFile := flag.String("download", "", "Download file: remote:local")
	updateAgent := flag.String("update", "", "Update remote agent with binary file")
	upgradeCLI := flag.Bool("upgrade", false, "Upgrade CLI to latest version")
	flag.Parse()

	cfgPath := *configFile
	if cfgPath == "" {
		cfgPath = filepath.Join(config.GetExeDir(), "config.json")
	}
	cfg, err := config.LoadCLIConfig(cfgPath)
	if err != nil {
		fmt.Printf("Warning: Failed to load config: %v\n", err)
		cfg = config.DefaultCLIConfig()
	}

	if *serverURL == "" {
		*serverURL = cfg.Server
	}
	if *apiKey == "" {
		*apiKey = cfg.Key
	}
	if *targetID == "" {
		*targetID = cfg.Target
		if *targetID == "" {
			*targetID = "default"
		}
	}

	// CLI 自身更新
	if *upgradeCLI {
		u, err := updater.NewUpdater(*serverURL, "cli")
		if err != nil {
			fmt.Printf("Failed to create updater: %v\n", err)
			os.Exit(1)
		}

		ctx := context.Background()
		fmt.Println("Checking for updates...")
		release, err := u.CheckForUpdate(ctx)
		if err != nil {
			fmt.Printf("Check failed: %v\n", err)
			os.Exit(1)
		}

		if release == nil {
			fmt.Println("Already up to date.")
			return
		}

		fmt.Printf("New version available: %s\n", release.Version)
		fmt.Printf("Release notes: %s\n", release.ReleaseNotes)
		fmt.Printf("Downloading (%.2f MB)...\n", float64(release.Size)/1024/1024)

		path, err := u.DownloadUpdate(ctx, release)
		if err != nil {
			fmt.Printf("Download failed: %v\n", err)
			os.Exit(1)
		}
		defer os.Remove(path)

		fmt.Printf("Installing...\n")
		backup, err := u.InstallUpdate(path)
		if err != nil {
			fmt.Printf("Install failed: %v\n", err)
			os.Exit(1)
		}

		fmt.Printf("Upgraded successfully! Backup: %s\n", backup)
		return
	}

	// 使用机器唯一标识作为客户端密钥
	clientKey, err := crypto.GetMachineKey()
	if err != nil {
		fmt.Printf("Failed to get machine key: %v\n", err)
		os.Exit(1)
	}

	if *apiKey == "" {
		fmt.Println("Note: Use -key for first registration")
		fmt.Println()
	}

	client := NewClient(*serverURL, *apiKey, clientKey, *targetID, cfg.MinIO)

	fmt.Println("Connecting...")
	if err := client.Connect(); err != nil {
		fmt.Printf("Connection failed: %v\n", err)
		os.Exit(1)
	}

	// 异步检查更新
	go func() {
		u, err := updater.NewUpdater(*serverURL, "cli")
		if err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			release, _ := u.CheckForUpdate(ctx)
			if release != nil {
				fmt.Printf("\n[Update] New CLI version available: %s. Run with -upgrade to update.\n", release.Version)
			}
		}
	}()

	// 单命令模式
	if *execCmd != "" {
		time.Sleep(500 * time.Millisecond) // 等待接收循环启动
		// 启动心跳
		go func() {
			ticker := time.NewTicker(15 * time.Second)
			defer ticker.Stop()
			for range ticker.C {
				if client.conn != nil {
					client.writeJSON(Message{Type: "ping"})
				}
			}
		}()
		result, err := client.Execute(*execCmd, 60)
		if err != nil {
			fmt.Printf("Error: %v\n", err)
			os.Exit(1)
		}
		if result.Error != "" {
			fmt.Printf("Error: %s\n", result.Error)
			os.Exit(1)
		}
		if result.Result != nil {
			if stdout, ok := result.Result["stdout"].(string); ok && stdout != "" {
				fmt.Print(stdout)
			}
			if stderr, ok := result.Result["stderr"].(string); ok && stderr != "" {
				fmt.Print(stderr)
			}
			if remoteError, ok := remoteResultError(result.Result); ok {
				fmt.Fprintf(os.Stderr, "Error: %s\n", remoteError)
				os.Exit(1)
			}
			if remoteCode, ok := remoteExitCode(result.Result); ok && remoteCode != 0 {
				fmt.Fprintf(os.Stderr, "[exit: %d]\n", remoteCode)
				os.Exit(processExitCode(remoteCode))
			}
		}
		return
	}

	// 文件上传模式
	if *uploadFile != "" {
		time.Sleep(500 * time.Millisecond)
		// 启动心跳
		go func() {
			ticker := time.NewTicker(15 * time.Second)
			defer ticker.Stop()
			for range ticker.C {
				if client.conn != nil {
					client.writeJSON(Message{Type: "ping"})
				}
			}
		}()
		parts := parsePathPair(*uploadFile)
		if len(parts) != 2 {
			fmt.Println("Usage: -upload local_path:remote_path")
			os.Exit(1)
		}
		fmt.Printf("Uploading %s -> %s\n", parts[0], parts[1])
		if err := client.Upload(parts[0], parts[1]); err != nil {
			fmt.Printf("Error: %v\n", err)
			os.Exit(1)
		}
		return
	}

	// 文件下载模式
	if *downloadFile != "" {
		time.Sleep(500 * time.Millisecond)
		parts := parsePathPair(*downloadFile)
		if len(parts) != 2 {
			fmt.Println("Usage: -download remote_path:local_path")
			os.Exit(1)
		}
		fmt.Printf("Downloading %s -> %s\n", parts[0], parts[1])
		if err := client.Download(parts[0], parts[1]); err != nil {
			fmt.Printf("Error: %v\n", err)
			os.Exit(1)
		}
		return
	}

	// Agent 更新模式
	if *updateAgent != "" {
		time.Sleep(500 * time.Millisecond)
		// 启动心跳
		go func() {
			ticker := time.NewTicker(15 * time.Second)
			defer ticker.Stop()
			for range ticker.C {
				if client.conn != nil {
					client.writeJSON(Message{Type: "ping"})
				}
			}
		}()
		fmt.Printf("Updating agent with: %s\n", *updateAgent)
		if err := client.UpdateAgent(*updateAgent); err != nil {
			fmt.Printf("Error: %v\n", err)
			os.Exit(1)
		}
		return
	}

	// 获取 Agent 工作目录作为安全边界
	time.Sleep(500 * time.Millisecond)
	result, err := client.Execute("cd", 10) // Windows 用 cd，Linux 用 pwd
	if err == nil && result.Result != nil {
		if stdout, ok := result.Result["stdout"].(string); ok {
			client.agentBaseDir = strings.TrimSpace(stdout)
			client.remoteCwd = client.agentBaseDir
		}
	}

	fmt.Println("============================================================")
	fmt.Println("  Remote CLI")
	fmt.Printf("  Server: %s\n", *serverURL)
	fmt.Printf("  Target: %s\n", client.targetID)
	if client.agentBaseDir != "" {
		fmt.Printf("  Safe Dir: %s\n", client.agentBaseDir)
	}
	fmt.Println("============================================================")
	fmt.Println("  Type 'help' for commands")
	fmt.Println("============================================================")
	fmt.Println()

	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			if client.conn != nil {
				client.writeJSON(Message{Type: "ping"})
			}
		}
	}()

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sigChan
		fmt.Println("\nBye!")
		os.Exit(0)
	}()

	scanner := bufio.NewScanner(os.Stdin)
	client.scanner = scanner
	for {
		fmt.Printf("[%s]> ", client.targetID)
		if !scanner.Scan() {
			break
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		parts := strings.Fields(line)
		cmd := strings.ToLower(parts[0])

		switch cmd {
		case "exit", "quit", "q":
			fmt.Println("Bye!")
			return
		case "help", "?":
			printHelp()
		case "agents":
			client.ListAgents()
			time.Sleep(200 * time.Millisecond)
		case "target":
			if len(parts) > 1 {
				client.targetID = parts[1]
				fmt.Printf("Target: %s\n", client.targetID)
			} else {
				fmt.Printf("Current target: %s\n", client.targetID)
			}
		case "lcd":
			if len(parts) > 1 {
				newPath := parts[1]
				if !filepath.IsAbs(newPath) {
					newPath = filepath.Join(client.localCwd, newPath)
				}
				if info, err := os.Stat(newPath); err == nil && info.IsDir() {
					client.localCwd, _ = filepath.Abs(newPath)
					fmt.Printf("Local dir: %s\n", client.localCwd)
				} else {
					fmt.Printf("Not found: %s\n", newPath)
				}
			} else {
				fmt.Printf("Local dir: %s\n", client.localCwd)
			}
		case "lls":
			entries, err := os.ReadDir(client.localCwd)
			if err != nil {
				fmt.Printf("Error: %v\n", err)
				continue
			}
			for _, entry := range entries {
				if entry.IsDir() {
					fmt.Printf("[DIR]  %s\n", entry.Name())
				} else {
					info, _ := entry.Info()
					size := int64(0)
					if info != nil {
						size = info.Size()
					}
					fmt.Printf("[FILE] %s (%d bytes)\n", entry.Name(), size)
				}
			}
		case "upload":
			if len(parts) >= 3 {
				remotePath := parts[2]
				if !filepath.IsAbs(remotePath) && client.remoteCwd != "" {
					remotePath = filepath.Join(client.remoteCwd, remotePath)
				}
				if !isPathInBaseDir(remotePath, client.agentBaseDir) {
					if !client.confirmAction(fmt.Sprintf("上传目标 '%s' 超出安全目录 '%s'", remotePath, client.agentBaseDir)) {
						fmt.Println("已取消")
						continue
					}
				}
				fmt.Println("Uploading...")
				if err := client.Upload(parts[1], parts[2]); err != nil {
					fmt.Printf("Error: %v\n", err)
				}
			} else {
				fmt.Println("Usage: upload <local> <remote>")
			}
		case "download":
			if len(parts) >= 3 {
				remotePath := parts[1]
				if !filepath.IsAbs(remotePath) && client.remoteCwd != "" {
					remotePath = filepath.Join(client.remoteCwd, remotePath)
				}
				if !isPathInBaseDir(remotePath, client.agentBaseDir) {
					if !client.confirmAction(fmt.Sprintf("下载源 '%s' 超出安全目录 '%s'", remotePath, client.agentBaseDir)) {
						fmt.Println("已取消")
						continue
					}
				}
				fmt.Println("Downloading...")
				if err := client.Download(parts[1], parts[2]); err != nil {
					fmt.Printf("Error: %v\n", err)
				}
			} else {
				fmt.Println("Usage: download <remote> <local>")
			}
		case "update":
			if len(parts) >= 2 {
				// 有参数：推送本地文件更新
				fmt.Println("Pushing local update to agent...")
				if err := client.UpdateAgent(parts[1]); err != nil {
					fmt.Printf("Error: %v\n", err)
				}
			} else {
				// 无参数：触发远程检查更新
				fmt.Println("Triggering remote update check...")
				if err := client.CheckUpdate(); err != nil {
					fmt.Printf("Error: %v\n", err)
				}
			}
		case "proxy":
			// proxy <jump> <server> <target> <command...>
			if len(parts) >= 5 {
				jumpAgent := parts[1]
				proxyServer := parts[2]
				proxyTarget := parts[3]
				proxyCmd := strings.Join(parts[4:], " ")
				fmt.Printf("Proxy: %s -> %s -> %s\n", jumpAgent, proxyServer, proxyTarget)
				result, err := client.ProxyExecute(proxyCmd, 60, jumpAgent, proxyServer, proxyTarget, "")
				if err != nil {
					fmt.Printf("Error: %v\n", err)
					continue
				}
				if result.Error != "" {
					fmt.Printf("Error: %s\n", result.Error)
					continue
				}
				if result.Result != nil {
					if stdout, ok := result.Result["stdout"].(string); ok && stdout != "" {
						fmt.Print(stdout)
					}
					if stderr, ok := result.Result["stderr"].(string); ok && stderr != "" {
						fmt.Printf("[stderr] %s", stderr)
					}
				}
			} else {
				fmt.Println("Usage: proxy <jump_agent> <target_server> <target_agent> <command>")
			}
		case "proxy-upload":
			// proxy-upload <jump> <server> <target> <local> <remote>
			if len(parts) >= 6 {
				jumpAgent := parts[1]
				proxyServer := parts[2]
				proxyTarget := parts[3]
				localPath := parts[4]
				remotePath := parts[5]
				fmt.Println("Proxy uploading...")
				if err := client.ProxyUpload(localPath, remotePath, jumpAgent, proxyServer, proxyTarget); err != nil {
					fmt.Printf("Error: %v\n", err)
				}
			} else {
				fmt.Println("Usage: proxy-upload <jump_agent> <target_server> <target_agent> <local_file> <remote_path>")
			}
		case "proxy-download":
			// proxy-download <jump> <server> <target> <remote> <local>
			if len(parts) >= 6 {
				jumpAgent := parts[1]
				proxyServer := parts[2]
				proxyTarget := parts[3]
				remotePath := parts[4]
				localPath := parts[5]
				fmt.Println("Proxy downloading...")
				if err := client.ProxyDownload(remotePath, localPath, jumpAgent, proxyServer, proxyTarget); err != nil {
					fmt.Printf("Error: %v\n", err)
				}
			} else {
				fmt.Println("Usage: proxy-download <jump_agent> <target_server> <target_agent> <remote_file> <local_path>")
			}
		case "proxy-set":
			// proxy-set <jump> <server> <target>
			if len(parts) >= 4 {
				client.proxyJump = parts[1]
				client.proxyServer = parts[2]
				client.proxyTarget = parts[3]
				client.proxyEnabled = true
				fmt.Printf("Proxy chain set: %s -> %s -> %s\n", client.proxyJump, client.proxyServer, client.proxyTarget)
			} else {
				fmt.Println("Usage: proxy-set <jump_agent> <target_server> <target_agent>")
			}
		case "proxy-clear":
			client.proxyEnabled = false
			client.proxyJump = ""
			client.proxyServer = ""
			client.proxyTarget = ""
			fmt.Println("Proxy settings cleared")
		default:
			// 安全审计：检查命令是否涉及安全目录外的操作
			if needConfirm, reason := client.needsConfirmation(line); needConfirm {
				if !client.confirmAction(reason) {
					fmt.Println("已取消")
					continue
				}
			}

			var result *Message
			var err error

			// 如果启用了代理模式，使用代理执行
			if client.proxyEnabled {
				result, err = client.ProxyExecute(line, 60, client.proxyJump, client.proxyServer, client.proxyTarget, client.proxyKey)
			} else {
				result, err = client.Execute(line, 60)
			}

			if err != nil {
				fmt.Printf("Error: %v\n", err)
				continue
			}
			if result.Error != "" {
				fmt.Printf("Error: %s\n", result.Error)
				continue
			}
			if result.Result != nil {
				if stdout, ok := result.Result["stdout"].(string); ok && stdout != "" {
					fmt.Print(stdout)
				}
				if stderr, ok := result.Result["stderr"].(string); ok && stderr != "" {
					fmt.Printf("[stderr] %s", stderr)
				}
				if remoteError, ok := remoteResultError(result.Result); ok {
					fmt.Printf("[error] %s\n", remoteError)
				}
				if rc, ok := result.Result["returncode"].(float64); ok && rc != 0 {
					fmt.Printf("[exit: %d]\n", int(rc))
				}
			}

			// 跟踪 cd 命令更新远程当前目录（仅非代理模式）
			if !client.proxyEnabled && strings.HasPrefix(strings.ToLower(line), "cd ") && result.Result != nil {
				if rc, ok := result.Result["returncode"].(float64); ok && rc == 0 {
					// 获取新的工作目录
					pwdResult, _ := client.Execute("cd", 5)
					if pwdResult != nil && pwdResult.Result != nil {
						if stdout, ok := pwdResult.Result["stdout"].(string); ok {
							client.remoteCwd = strings.TrimSpace(stdout)
						}
					}
				}
			}
		}
	}
}
