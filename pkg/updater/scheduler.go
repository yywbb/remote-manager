package updater

import (
	"context"
	"fmt"
	"os"
	"time"
)

// Scheduler 自动更新调度器
type Scheduler struct {
	updater       *Updater
	checkInterval time.Duration
	autoInstall   bool
	stopCh        chan struct{}
}

// NewScheduler 创建调度器
func NewScheduler(updater *Updater, interval time.Duration, autoInstall bool) *Scheduler {
	return &Scheduler{
		updater:       updater,
		checkInterval: interval,
		autoInstall:   autoInstall,
		stopCh:        make(chan struct{}),
	}
}

// Start 启动定时检查（阻塞）
func (s *Scheduler) Start() {
	ticker := time.NewTicker(s.checkInterval)
	defer ticker.Stop()

	fmt.Printf("[AutoUpdate] Scheduler started, check interval: %s\n",
		s.checkInterval)

	// 启动后延迟5分钟再首次检查（避免启动时网络问题）
	time.Sleep(5 * time.Minute)
	s.checkAndUpdate()

	for {
		select {
		case <-ticker.C:
			s.checkAndUpdate()
		case <-s.stopCh:
			fmt.Println("[AutoUpdate] Scheduler stopped")
			return
		}
	}
}

// Stop 停止调度器
func (s *Scheduler) Stop() {
	close(s.stopCh)
}

// checkAndUpdate 检查并更新
func (s *Scheduler) checkAndUpdate() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	fmt.Println("[AutoUpdate] Checking for updates...")

	// 检查更新
	release, err := s.updater.CheckForUpdate(ctx)
	if err != nil {
		fmt.Printf("[AutoUpdate] Check failed: %v\n", err)
		return
	}

	if release == nil {
		fmt.Println("[AutoUpdate] Already up to date")
		return
	}

	fmt.Printf("[AutoUpdate] New version available: %s\n", release.Version)
	fmt.Printf("[AutoUpdate] Release notes:\n%s\n", release.ReleaseNotes)

	// 如果不自动安装且非强制更新，只记录日志
	if !s.autoInstall && !release.ForceUpdate {
		fmt.Println("[AutoUpdate] Auto-install disabled, skipping update")
		fmt.Println("[AutoUpdate] Please update manually using CLI")
		return
	}

	// 下载更新
	fmt.Printf("[AutoUpdate] Downloading update (%.2f MB)...\n",
		float64(release.Size)/1024/1024)

	updateFile, err := s.updater.DownloadUpdate(ctx, release)
	if err != nil {
		fmt.Printf("[AutoUpdate] Download failed: %v\n", err)
		return
	}
	defer os.Remove(updateFile)

	fmt.Println("[AutoUpdate] Download completed")

	// 安装更新
	fmt.Println("[AutoUpdate] Installing update...")
	backupPath, err := s.updater.InstallUpdate(updateFile)
	if err != nil {
		fmt.Printf("[AutoUpdate] Install failed: %v\n", err)
		return
	}

	fmt.Printf("[AutoUpdate] Update installed successfully!\n")
	fmt.Printf("[AutoUpdate] Backup: %s\n", backupPath)
	fmt.Println("[AutoUpdate] ⚠️  Please restart the agent to use the new version")

	// 注意：不自动重启，需要用户手动重启
}
