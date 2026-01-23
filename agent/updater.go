package main

import (
	"fmt"
	"time"

	"remote-manager/agent/core"
	"remote-manager/pkg/config"
	"remote-manager/pkg/updater"
)

// SetupAutoUpdater 设置自动更新器
func SetupAutoUpdater(agent *core.Agent, cfg config.AutoUpdateConfig) *updater.Scheduler {
	if !cfg.Enabled {
		return nil
	}

	u, err := updater.NewUpdater(agent.Config.ServerURL, "agent")
	if err != nil {
		fmt.Printf("[AutoUpdate] Failed to create updater: %v\n", err)
		return nil
	}

	interval := time.Duration(cfg.CheckInterval) * time.Hour
	scheduler := updater.NewScheduler(u, interval, cfg.AutoInstall)

	return scheduler
}
