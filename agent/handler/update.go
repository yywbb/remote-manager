package handler

import (
	"context"
	"fmt"
	"os"
	"remote-manager/agent/core"
	"remote-manager/pkg/updater"
	"time"
)

// HandleCheckUpdate 处理手动检查更新请求
func HandleCheckUpdate(a *core.Agent, msg *core.Message) map[string]interface{} {
	u, err := updater.NewUpdater(a.Config.ServerURL, "agent")
	if err != nil {
		return map[string]interface{}{"error": fmt.Sprintf("Failed to create updater: %v", err), "returncode": 1}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	// 1. Check
	release, err := u.CheckForUpdate(ctx)
	if err != nil {
		return map[string]interface{}{"error": fmt.Sprintf("Check failed: %v", err), "returncode": 1}
	}

	if release == nil {
		return map[string]interface{}{
			"success":    true,
			"stdout":     "Already up to date.\n",
			"returncode": 0,
		}
	}

	output := fmt.Sprintf("New version available: %s\n", release.Version)
	output += fmt.Sprintf("Release notes:\n%s\n", release.ReleaseNotes)
	output += fmt.Sprintf("Downloading update (%.2f MB)...\n", float64(release.Size)/1024/1024)

	// 2. Download
	updateFile, err := u.DownloadUpdate(ctx, release)
	if err != nil {
		return map[string]interface{}{
			"error":      fmt.Sprintf("Download failed: %v", err),
			"stdout":     output, // Return what we have so far
			"returncode": 1,
		}
	}
	defer os.Remove(updateFile)

	output += "Download completed. Installing...\n"

	// 3. Install
	backupPath, err := u.InstallUpdate(updateFile)
	if err != nil {
		return map[string]interface{}{
			"error":      fmt.Sprintf("Install failed: %v", err),
			"stdout":     output,
			"returncode": 1,
		}
	}

	output += fmt.Sprintf("Update installed successfully!\nBackup: %s\n", backupPath)
	output += "Agent restarting...\n"

	return map[string]interface{}{
		"success":    true,
		"stdout":     output,
		"returncode": 0,
		"restarting": true, // Flag to indicate restart needed
	}
}
