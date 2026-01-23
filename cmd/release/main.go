package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"time"

	"remote-manager/pkg/config"
	"remote-manager/pkg/minio"
)

// ReleaseConfig matches the structure of versions.json
type Release struct {
	Version      string `json:"version"`
	MinIOKey     string `json:"minio_key"`
	DownloadURL  string `json:"download_url,omitempty"`
	Checksum     string `json:"checksum"`
	Size         int64  `json:"size"`
	ReleaseNotes string `json:"release_notes"`
	ForceUpdate  bool   `json:"force_update"`
}

// ComponentRegistry 组件版本信息
type ComponentRegistry struct {
	LatestVersion string              `json:"latest_version"`
	MinVersion    string              `json:"min_version"`
	Releases      map[string]*Release `json:"releases"`
}

type VersionRegistry struct {
	ComponentRegistry                    // 默认 (Agent)
	CLI               *ComponentRegistry `json:"cli,omitempty"`
}

func main() {
	version := flag.String("version", "", "Version string (e.g. 1.2.0)")
	binaryPath := flag.String("file", "", "Path to binary")
	component := flag.String("component", "agent", "Component type: agent or cli")
	configFile := flag.String("config", "build/relay_config.json", "Path to relay config (for MinIO creds)")
	registryPath := flag.String("registry", "relay/versions.json", "Path to versions.json")
	osName := flag.String("os", "windows", "Target OS")
	arch := flag.String("arch", "amd64", "Target Arch")
	notes := flag.String("notes", "Auto-released version", "Release notes")
	bump := flag.Bool("bump", false, "Bump version in file")
	reloadURL := flag.String("reload-url", "", "Relay server reload URL (e.g. http://localhost:8080/api/version/reload)")
	apiKey := flag.String("api-key", "", "Relay server API key for reload")
	flag.Parse()

	if *bump {
		if *binaryPath == "" {
			fmt.Println("Error: -file is required for bump")
			os.Exit(1)
		}
		if err := bumpVersion(*binaryPath); err != nil {
			fmt.Printf("Error bumping version: %v\n", err)
			os.Exit(1)
		}
		return
	}

	if *version == "" || *binaryPath == "" {
		fmt.Println("Error: -version and -file are required")
		flag.Usage()
		os.Exit(1)
	}

	// 1. Calculate Checksum
	checksum, size, err := calculateChecksum(*binaryPath)
	if err != nil {
		fmt.Printf("Error calculating checksum: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("File size: %.2f MB\n", float64(size)/1024/1024)
	fmt.Printf("Checksum: %s\n", checksum)

	// 2. Upload to MinIO
	minioKey := fmt.Sprintf("updates/%s_%s_%s_%s.exe", *component, *version, *osName, *arch)
	if *osName != "windows" {
		minioKey = fmt.Sprintf("updates/%s_%s_%s_%s", *component, *version, *osName, *arch)
	}

	if err := uploadToMinIO(*configFile, *binaryPath, minioKey); err != nil {
		fmt.Printf("Error uploading to MinIO: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("Uploaded to: %s\n", minioKey)

	// 3. Update versions.json
	if err := updateRegistry(*registryPath, *component, *version, *osName, *arch, minioKey, checksum, size, *notes); err != nil {
		fmt.Printf("Error updating registry: %v\n", err)
		os.Exit(1)
	}
	fmt.Println("Registry updated successfully!")

	// 4. Update Relay Server
	if *reloadURL != "" && *apiKey != "" {
		if err := updateRelay(*reloadURL, *apiKey, *registryPath); err != nil {
			fmt.Printf("Warning: Failed to update relay server: %v\n", err)
		} else {
			fmt.Println("Relay Server updated successfully!")
		}
	}
}

func calculateChecksum(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()

	h := sha256.New()
	size, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}

	return hex.EncodeToString(h.Sum(nil)), size, nil
}

func updateRelay(url, key, registryPath string) error {
	// Read registry file
	content, err := os.ReadFile(registryPath)
	if err != nil {
		return fmt.Errorf("failed to read registry file: %v", err)
	}

	// Create Request
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(content))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)

	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("server returned status %d: %s", resp.StatusCode, string(body))
	}
	return nil
}

func uploadToMinIO(configPath, filePath, key string) error {
	// Load config to get MinIO creds
	cfgData, err := os.ReadFile(configPath)
	if err != nil {
		return fmt.Errorf("failed to read config: %v", err)
	}

	var cfg struct {
		MinIO config.MinIOConfig `json:"minio"`
	}
	if err := json.Unmarshal(cfgData, &cfg); err != nil {
		return fmt.Errorf("failed to parse config: %v", err)
	}

	client, err := minio.NewClient(cfg.MinIO)
	if err != nil {
		return fmt.Errorf("failed to create minio client: %v", err)
	}

	return client.UploadFile(context.Background(), filePath, key, true)
}

func updateRegistry(registryPath, component, version, osName, arch, minioKey, checksum string, size int64, notes string) error {
	data, err := os.ReadFile(registryPath)
	if err != nil {
		return err
	}

	var registry VersionRegistry
	if err := json.Unmarshal(data, &registry); err != nil {
		return err
	}

	var target *ComponentRegistry
	if component == "cli" {
		if registry.CLI == nil {
			registry.CLI = &ComponentRegistry{
				Releases: make(map[string]*Release),
			}
		}
		target = registry.CLI
	} else {
		// Agent (default)
		target = &registry.ComponentRegistry
	}

	if target.Releases == nil {
		target.Releases = make(map[string]*Release)
	}

	releaseKey := fmt.Sprintf("%s-%s", osName, arch)
	target.Releases[releaseKey] = &Release{
		Version:      version,
		MinIOKey:     minioKey,
		Checksum:     checksum,
		Size:         size,
		ReleaseNotes: notes,
		ForceUpdate:  false,
	}

	// Simple logic: update latest version if this is newer or just overwrite it
	// For now, we assume this release IS the latest
	target.LatestVersion = version
	target.MinVersion = "1.0.0" // Default min version

	newData, err := json.MarshalIndent(registry, "", "  ")
	if err != nil {
		return err
	}

	return os.WriteFile(registryPath, newData, 0644)
}

func bumpVersion(path string) error {
	content, err := os.ReadFile(path)
	if err != nil {
		return err
	}

	// Pattern for batch file: set VERSION=1.2.3
	re := regexp.MustCompile(`set VERSION=(\d+)\.(\d+)\.(\d+)`)

	changed := false
	newContent := re.ReplaceAllStringFunc(string(content), func(match string) string {
		parts := re.FindStringSubmatch(match)
		major, _ := strconv.Atoi(parts[1])
		minor, _ := strconv.Atoi(parts[2])
		patch, _ := strconv.Atoi(parts[3])

		newPatch := patch + 1
		newVer := fmt.Sprintf("%d.%d.%d", major, minor, newPatch)
		fmt.Println(newVer) // Print to stdout for script to pick up
		changed = true
		return fmt.Sprintf("set VERSION=%s", newVer)
	})

	if !changed {
		return fmt.Errorf("no version string found to bump")
	}

	return os.WriteFile(path, []byte(newContent), 0644)
}
