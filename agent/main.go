// Remote Agent
// 远程命令代理，接收并执行来自中转服务器的命令

package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"remote-manager/agent/core"
	"remote-manager/agent/handler"
	"remote-manager/pkg/config"
	"remote-manager/pkg/crypto"
	"remote-manager/pkg/proxy"
	"remote-manager/pkg/version"
)

func main() {
	// 禁用 Quick Edit 模式，防止控制台点击导致程序暂停
	disableQuickEdit()

	showVersion := flag.Bool("version", false, "Show version")
	configFile := flag.String("config", "", "Config file path")
	serverURL := flag.String("server", "", "Relay server URL")
	apiKey := flag.String("key", "", "API Key (for first registration)")
	agentID := flag.String("id", "", "Agent ID")
	reconnect := flag.Int("reconnect", 5, "Reconnect interval (seconds)")
	flag.Parse()

	if *showVersion {
		info := version.GetInfo()
		fmt.Printf("Remote Agent v%s\n", info.Version)
		fmt.Printf("Commit: %s\n", info.GitCommit)
		fmt.Printf("Build Date: %s\n", info.BuildDate)
		fmt.Printf("OS/Arch: %s/%s\n", info.OS, info.Arch)
		return
	}

	cfgPath := *configFile
	if cfgPath == "" {
		cfgPath = filepath.Join(config.GetExeDir(), "config.json")
	}
	cfg, err := config.LoadAgentConfig(cfgPath)
	if err != nil {
		fmt.Printf("Warning: Failed to load config: %v\n", err)
		cfg = config.DefaultAgentConfig()
	}

	if *serverURL == "" {
		*serverURL = cfg.Server
	}
	if *apiKey == "" {
		*apiKey = cfg.Key
	}

	// 加载或生成 Agent ID
	idFile := cfg.IDFile
	if idFile == "" {
		idFile = ".agent_id"
	}
	idFile = filepath.Join(config.GetExeDir(), idFile)

	if *agentID == "" {
		*agentID = cfg.AgentID
	}
	if *agentID == "" {
		*agentID, err = crypto.LoadOrCreateAgentID(idFile)
		if err != nil {
			fmt.Printf("Failed to load/create agent ID: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("Generated Agent ID: %s\n", *agentID)
	}

	// 使用机器唯一标识作为客户端密钥
	clientKey, err := crypto.GetMachineKey()
	if err != nil {
		fmt.Printf("Failed to get machine key: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("Server: %s\n", *serverURL)
	fmt.Printf("Agent ID: %s\n", *agentID)
	fmt.Printf("Key: %s...\n", clientKey[:16])

	// 输出本机 IP 信息
	localIPs := core.GetLocalIPs()
	if len(localIPs) > 0 {
		fmt.Printf("Local IP: %s\n", strings.Join(localIPs, ", "))
	}
	fmt.Printf("Public IP: %s\n", core.GetPublicIP())

	runtimeCfg := &core.RuntimeConfig{
		ServerURL:    *serverURL,
		APIKey:       *apiKey,
		ClientKey:    clientKey,
		AgentID:      *agentID,
		Tag:          cfg.Tag,
		ReconnectSec: *reconnect,
	}

	// 转换代理目标配置
	proxyTargets := make(map[string]*proxy.ProxyTarget)
	for _, pt := range cfg.ProxyTargets {
		proxyTargets[pt.ID] = &proxy.ProxyTarget{
			ID:        pt.ID,
			Server:    pt.Server,
			APIKey:    pt.APIKey,
			ClientKey: pt.ClientKey,
		}
	}
	if len(proxyTargets) > 0 {
		fmt.Printf("Proxy targets: %d configured\n", len(proxyTargets))
	}

	agent := core.NewAgent(runtimeCfg, proxyTargets)

	// 配置自动更新器
	scheduler := SetupAutoUpdater(agent, cfg.AutoUpdate)
	if scheduler != nil {
		agent.UpdateScheduler = scheduler
		go scheduler.Start()
	}

	agent.Run(handler.HandleMessage)
}
