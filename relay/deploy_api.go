// 部署资源管理 API 处理器

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"remote-manager/pkg/auth"
	"remote-manager/pkg/config"
	"remote-manager/pkg/logger"
	minioutil "remote-manager/pkg/minio"
)

// DeployPackage 部署包
type DeployPackage struct {
	ID          string       `json:"id"`
	Name        string       `json:"name"`
	Description string       `json:"description"`
	Files       []DeployFile `json:"files"`
	Doc         string       `json:"doc"`
	CreatedAt   string       `json:"created_at"`
	UpdatedAt   string       `json:"updated_at"`
}

// DeployFile 部署文件
type DeployFile struct {
	Name        string `json:"name"`
	Size        int64  `json:"size"`
	Description string `json:"description"`
	UploadedAt  string `json:"uploaded_at"`
}

// DeployAPIHandler 部署资源管理 API 处理器
type DeployAPIHandler struct {
	server   *RelayServer
	authMgr  *auth.Manager
	minioCfg config.MinIOConfig
	log      *logger.Logger
}

// NewDeployAPIHandler 创建部署资源管理 API 处理器
func NewDeployAPIHandler(server *RelayServer, authMgr *auth.Manager, minioCfg config.MinIOConfig, log *logger.Logger) *DeployAPIHandler {
	return &DeployAPIHandler{server: server, authMgr: authMgr, minioCfg: minioCfg, log: log}
}

// RegisterRoutes 注册部署资源管理路由
func (h *DeployAPIHandler) RegisterRoutes() {
	http.HandleFunc("/api/deploy/packages", h.authMgr.Middleware(h.handlePackages))
	http.HandleFunc("/api/deploy/package", h.authMgr.Middleware(h.handlePackage))
	http.HandleFunc("/api/deploy/package/save", h.authMgr.Middleware(h.handleSavePackage))
	http.HandleFunc("/api/deploy/package/delete", h.authMgr.Middleware(h.handleDeletePackage))
	http.HandleFunc("/api/deploy/file/upload", h.authMgr.Middleware(h.handleUploadFile))
	http.HandleFunc("/api/deploy/file/delete", h.authMgr.Middleware(h.handleDeleteFile))
	http.HandleFunc("/api/deploy/file/download", h.authMgr.Middleware(h.handleDownloadFile))
}

// getMinioClient 获取 MinIO 客户端
func (h *DeployAPIHandler) getMinioClient() (*minioutil.Client, error) {
	return minioutil.NewClient(h.minioCfg)
}

// loadPackages 加载部署包配置
func (h *DeployAPIHandler) loadPackages(ctx context.Context, client *minioutil.Client) ([]DeployPackage, error) {
	data, err := client.DownloadToMemory(ctx, "deploy/packages.json")
	if err != nil {
		return []DeployPackage{}, nil
	}
	var config struct {
		Packages []DeployPackage `json:"packages"`
	}
	if err := json.Unmarshal(data, &config); err != nil {
		return []DeployPackage{}, nil
	}
	return config.Packages, nil
}

// savePackages 保存部署包配置
func (h *DeployAPIHandler) savePackages(ctx context.Context, client *minioutil.Client, packages []DeployPackage) error {
	config := map[string]interface{}{"packages": packages}
	data, _ := json.MarshalIndent(config, "", "  ")
	return client.UploadFromReader(ctx, "deploy/packages.json", bytes.NewReader(data), int64(len(data)))
}

// handlePackages 获取所有部署包列表
func (h *DeployAPIHandler) handlePackages(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if h.minioCfg.Endpoint == "" {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "MinIO not configured"})
		return
	}
	client, err := h.getMinioClient()
	if err != nil {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": err.Error()})
		return
	}
	ctx := context.Background()
	packages, _ := h.loadPackages(ctx, client)
	json.NewEncoder(w).Encode(map[string]interface{}{"packages": packages})
}

// handlePackage 获取单个部署包详情
func (h *DeployAPIHandler) handlePackage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	packageID := r.URL.Query().Get("id")
	if packageID == "" {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "id required"})
		return
	}
	if h.minioCfg.Endpoint == "" {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "MinIO not configured"})
		return
	}
	client, err := h.getMinioClient()
	if err != nil {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": err.Error()})
		return
	}
	ctx := context.Background()
	packages, _ := h.loadPackages(ctx, client)
	for _, pkg := range packages {
		if pkg.ID == packageID {
			json.NewEncoder(w).Encode(map[string]interface{}{"package": pkg})
			return
		}
	}
	json.NewEncoder(w).Encode(map[string]interface{}{"error": "Package not found"})
}

// handleSavePackage 保存/更新部署包
func (h *DeployAPIHandler) handleSavePackage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method != "POST" {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "Method not allowed"})
		return
	}
	var req struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		Description string `json:"description"`
		Doc         string `json:"doc"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "Invalid request"})
		return
	}
	if req.ID == "" || req.Name == "" {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "id and name required"})
		return
	}
	// 验证 ID 格式（只允许字母、数字、下划线、中划线）
	for _, c := range req.ID {
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
			json.NewEncoder(w).Encode(map[string]interface{}{"error": "ID 只能包含字母、数字、下划线和中划线"})
			return
		}
	}
	if h.minioCfg.Endpoint == "" {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "MinIO not configured"})
		return
	}
	client, err := h.getMinioClient()
	if err != nil {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": err.Error()})
		return
	}
	ctx := context.Background()
	packages, _ := h.loadPackages(ctx, client)

	now := time.Now().Format("2006-01-02 15:04:05")
	found := false
	for i, pkg := range packages {
		if pkg.ID == req.ID {
			packages[i].Name = req.Name
			packages[i].Description = req.Description
			packages[i].Doc = req.Doc
			packages[i].UpdatedAt = now
			found = true
			break
		}
	}
	if !found {
		packages = append(packages, DeployPackage{
			ID:          req.ID,
			Name:        req.Name,
			Description: req.Description,
			Doc:         req.Doc,
			Files:       []DeployFile{},
			CreatedAt:   now,
			UpdatedAt:   now,
		})
	}

	if err := h.savePackages(ctx, client, packages); err != nil {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "Failed to save: " + err.Error()})
		return
	}

	h.log.Info("Deploy package saved", map[string]interface{}{"id": req.ID, "name": req.Name})
	json.NewEncoder(w).Encode(map[string]interface{}{"success": true, "message": "Package saved"})
}

// handleDeletePackage 删除部署包
func (h *DeployAPIHandler) handleDeletePackage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method != "POST" {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "Method not allowed"})
		return
	}
	var req struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.ID == "" {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "id required"})
		return
	}
	if h.minioCfg.Endpoint == "" {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "MinIO not configured"})
		return
	}
	client, err := h.getMinioClient()
	if err != nil {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": err.Error()})
		return
	}
	ctx := context.Background()
	packages, _ := h.loadPackages(ctx, client)

	var deletedPkg *DeployPackage
	newPackages := []DeployPackage{}
	for _, pkg := range packages {
		if pkg.ID == req.ID {
			deletedPkg = &pkg
			continue
		}
		newPackages = append(newPackages, pkg)
	}

	if deletedPkg == nil {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "Package not found"})
		return
	}

	// 删除包内的所有文件
	for _, f := range deletedPkg.Files {
		objectKey := "deploy/" + req.ID + "/" + f.Name
		client.DeleteObject(ctx, objectKey)
	}

	if err := h.savePackages(ctx, client, newPackages); err != nil {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "Failed to save: " + err.Error()})
		return
	}

	h.log.Info("Deploy package deleted", map[string]interface{}{"id": req.ID})
	json.NewEncoder(w).Encode(map[string]interface{}{"success": true, "message": "Package deleted"})
}

// handleUploadFile 上传文件到部署包
func (h *DeployAPIHandler) handleUploadFile(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method != "POST" {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "Method not allowed"})
		return
	}
	if err := r.ParseMultipartForm(500 << 20); err != nil {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "Failed to parse form: " + err.Error()})
		return
	}
	packageID := r.FormValue("package_id")
	description := strings.TrimSpace(r.FormValue("description"))
	if packageID == "" {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "package_id required"})
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "Failed to get file: " + err.Error()})
		return
	}
	defer file.Close()

	if h.minioCfg.Endpoint == "" {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "MinIO not configured"})
		return
	}
	client, err := h.getMinioClient()
	if err != nil {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": err.Error()})
		return
	}
	ctx := context.Background()
	packages, _ := h.loadPackages(ctx, client)

	var targetPkg *DeployPackage
	var targetIdx int
	for i, pkg := range packages {
		if pkg.ID == packageID {
			targetPkg = &packages[i]
			targetIdx = i
			break
		}
	}
	if targetPkg == nil {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "Package not found"})
		return
	}

	// 上传文件到 MinIO
	objectKey := "deploy/" + packageID + "/" + header.Filename
	if err := client.UploadFromReader(ctx, objectKey, file, header.Size); err != nil {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "Upload failed: " + err.Error()})
		return
	}

	// 更新文件列表
	now := time.Now().Format("2006-01-02 15:04:05")
	found := false
	for i, f := range targetPkg.Files {
		if f.Name == header.Filename {
			targetPkg.Files[i].Size = header.Size
			targetPkg.Files[i].Description = description
			targetPkg.Files[i].UploadedAt = now
			found = true
			break
		}
	}
	if !found {
		targetPkg.Files = append(targetPkg.Files, DeployFile{
			Name:        header.Filename,
			Size:        header.Size,
			Description: description,
			UploadedAt:  now,
		})
	}
	targetPkg.UpdatedAt = now
	packages[targetIdx] = *targetPkg

	if err := h.savePackages(ctx, client, packages); err != nil {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "Failed to update config: " + err.Error()})
		return
	}

	h.log.Info("Deploy file uploaded", map[string]interface{}{"package": packageID, "file": header.Filename})
	json.NewEncoder(w).Encode(map[string]interface{}{"success": true, "message": "File uploaded", "filename": header.Filename})
}

// handleDeleteFile 从部署包删除文件
func (h *DeployAPIHandler) handleDeleteFile(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method != "POST" {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "Method not allowed"})
		return
	}
	var req struct {
		PackageID string `json:"package_id"`
		Filename  string `json:"filename"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.PackageID == "" || req.Filename == "" {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "package_id and filename required"})
		return
	}
	if h.minioCfg.Endpoint == "" {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "MinIO not configured"})
		return
	}
	client, err := h.getMinioClient()
	if err != nil {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": err.Error()})
		return
	}
	ctx := context.Background()
	packages, _ := h.loadPackages(ctx, client)

	var targetPkg *DeployPackage
	var targetIdx int
	for i, pkg := range packages {
		if pkg.ID == req.PackageID {
			targetPkg = &packages[i]
			targetIdx = i
			break
		}
	}
	if targetPkg == nil {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "Package not found"})
		return
	}

	// 删除 MinIO 中的文件
	objectKey := "deploy/" + req.PackageID + "/" + req.Filename
	client.DeleteObject(ctx, objectKey)

	// 更新文件列表
	newFiles := []DeployFile{}
	for _, f := range targetPkg.Files {
		if f.Name != req.Filename {
			newFiles = append(newFiles, f)
		}
	}
	targetPkg.Files = newFiles
	targetPkg.UpdatedAt = time.Now().Format("2006-01-02 15:04:05")
	packages[targetIdx] = *targetPkg

	if err := h.savePackages(ctx, client, packages); err != nil {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "Failed to update config: " + err.Error()})
		return
	}

	h.log.Info("Deploy file deleted", map[string]interface{}{"package": req.PackageID, "file": req.Filename})
	json.NewEncoder(w).Encode(map[string]interface{}{"success": true, "message": "File deleted"})
}

// handleDownloadFile 获取部署文件下载链接
func (h *DeployAPIHandler) handleDownloadFile(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	packageID := r.URL.Query().Get("package_id")
	filename := r.URL.Query().Get("filename")
	if packageID == "" || filename == "" {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "package_id and filename required"})
		return
	}
	if h.minioCfg.Endpoint == "" {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "MinIO not configured"})
		return
	}
	client, err := h.getMinioClient()
	if err != nil {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": err.Error()})
		return
	}
	ctx := context.Background()
	objectKey := "deploy/" + packageID + "/" + filename
	presignedURL, err := client.GetPresignedDownloadURL(ctx, objectKey, 10*time.Minute)
	if err != nil {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "Generate download URL failed: " + err.Error()})
		return
	}
	json.NewEncoder(w).Encode(map[string]interface{}{"url": presignedURL, "filename": filename})
}
