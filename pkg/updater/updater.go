package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"remote-manager/pkg/version"
)

// Release 发布信息（与 relay 保持一致）
type Release struct {
	Version      string `json:"version"`
	DownloadURL  string `json:"download_url"`
	Checksum     string `json:"checksum"`
	Size         int64  `json:"size"`
	ReleaseNotes string `json:"release_notes"`
	ForceUpdate  bool   `json:"force_update"`
}

// Updater 更新器
type Updater struct {
	serverURL      string
	component      string // agent, cli, etc.
	currentVersion *version.SemVer
	verifyChecksum bool
}

// NewUpdater 创建更新器
func NewUpdater(serverURL, component string) (*Updater, error) {
	current, err := version.ParseSemVer(version.Version)
	if err != nil {
		return nil, fmt.Errorf("parse current version failed: %w", err)
	}

	if component == "" {
		component = "agent"
	}

	return &Updater{
		serverURL:      serverURL,
		component:      component,
		currentVersion: current,
		verifyChecksum: true,
	}, nil
}

// CheckForUpdate 检查更新
func (u *Updater) CheckForUpdate(ctx context.Context) (*Release, error) {
	url := fmt.Sprintf("%s/api/version/check?current=%s&os=%s&arch=%s&component=%s",
		u.serverURL, version.Version, runtime.GOOS, runtime.GOARCH, u.component)

	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	var result struct {
		UpdateAvailable bool     `json:"update_available"`
		LatestVersion   string   `json:"latest_version"`
		Release         *Release `json:"release,omitempty"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, err
	}

	if !result.UpdateAvailable {
		return nil, nil
	}

	return result.Release, nil
}

// DownloadUpdate 下载更新
func (u *Updater) DownloadUpdate(ctx context.Context, release *Release) (string, error) {
	tempFile := filepath.Join(os.TempDir(),
		fmt.Sprintf("agent-update-%s", release.Version))

	// 下载文件
	if err := u.downloadFile(ctx, release.DownloadURL, tempFile); err != nil {
		return "", fmt.Errorf("download failed: %w", err)
	}

	// 验证校验和
	if u.verifyChecksum {
		if err := u.verifyFileChecksum(tempFile, release.Checksum); err != nil {
			os.Remove(tempFile)
			return "", fmt.Errorf("checksum verification failed: %w", err)
		}
	}

	return tempFile, nil
}

// InstallUpdate 安装更新（不重启）
func (u *Updater) InstallUpdate(updateFile string) (string, error) {
	exePath, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("get executable failed: %w", err)
	}
	exePath, _ = filepath.EvalSymlinks(exePath)

	backupPath := exePath + ".backup"
	newPath := exePath + ".new"

	// 1. 复制更新文件到 .new
	if err := u.copyFile(updateFile, newPath); err != nil {
		return "", fmt.Errorf("copy update failed: %w", err)
	}
	os.Chmod(newPath, 0755)

	// 2. 备份当前版本
	os.Remove(backupPath)
	if err := os.Rename(exePath, backupPath); err != nil {
		os.Remove(newPath)
		return "", fmt.Errorf("backup failed: %w", err)
	}

	// 3. 安装新版本
	if err := os.Rename(newPath, exePath); err != nil {
		// 回滚
		os.Rename(backupPath, exePath)
		return "", fmt.Errorf("install failed: %w", err)
	}

	return backupPath, nil
}

// downloadFile 下载文件
func (u *Updater) downloadFile(ctx context.Context, url, dest string) error {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return err
	}

	client := &http.Client{Timeout: 10 * time.Minute}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	file, err := os.Create(dest)
	if err != nil {
		return err
	}
	defer file.Close()

	_, err = io.Copy(file, resp.Body)
	return err
}

// verifyFileChecksum 验证文件 SHA256
func (u *Updater) verifyFileChecksum(filePath, expected string) error {
	file, err := os.Open(filePath)
	if err != nil {
		return err
	}
	defer file.Close()

	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return err
	}

	actual := hex.EncodeToString(hash.Sum(nil))
	if actual != expected {
		return fmt.Errorf("checksum mismatch: expected %s, got %s",
			expected, actual)
	}

	return nil
}

// copyFile 复制文件
func (u *Updater) copyFile(src, dst string) error {
	source, err := os.Open(src)
	if err != nil {
		return err
	}
	defer source.Close()

	destination, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer destination.Close()

	_, err = io.Copy(destination, source)
	return err
}
