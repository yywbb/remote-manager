package main

import (
	"fmt"
	"time"

	"remote-manager/agent/core"
	"remote-manager/pkg/config"
	"remote-manager/pkg/updater"
)

// StartAutoUpdater 启动自动更新器
func StartAutoUpdater(agent *core.Agent, cfg config.AutoUpdateConfig) {
	if !cfg.Enabled {
		return
	}

	u, err := updater.NewUpdater(agent.Config.ServerURL)
	if err != nil {
		fmt.Printf("[AutoUpdate] Failed to create updater: %v\n", err)
		return
	}

	interval := time.Duration(cfg.CheckInterval) * time.Hour
	scheduler := updater.NewScheduler(u, interval, cfg.AutoInstall)

	// 启动更新调度器
	go func() {
		// 启动后等待 10 秒进行首次检查
		time.Sleep(10 * time.Second)
		scheduler.Start()
	}()
}
