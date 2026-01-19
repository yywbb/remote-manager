// 工具管理 API 处理器

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"remote-manager/pkg/auth"
	"remote-manager/pkg/config"
	"remote-manager/pkg/logger"
	minioutil "remote-manager/pkg/minio"
	"remote-manager/pkg/tools"
)

// ToolsAPIHandler 工具管理 API 处理器
type ToolsAPIHandler struct {
	server   *RelayServer
	authMgr  *auth.Manager
	minioCfg config.MinIOConfig
	log      *logger.Logger
}

// NewToolsAPIHandler 创建工具管理 API 处理器
func NewToolsAPIHandler(server *RelayServer, authMgr *auth.Manager, minioCfg config.MinIOConfig, log *logger.Logger) *ToolsAPIHandler {
	return &ToolsAPIHandler{server: server, authMgr: authMgr, minioCfg: minioCfg, log: log}
}

// RegisterRoutes 注册工具管理路由
func (h *ToolsAPIHandler) RegisterRoutes() {
	http.HandleFunc("/api/tools", h.authMgr.Middleware(h.handleList))
	http.HandleFunc("/api/tools/install", h.authMgr.Middleware(h.handleInstall))
	http.HandleFunc("/api/tools/remove", h.authMgr.Middleware(h.handleRemove))
	http.HandleFunc("/api/tools/upload", h.authMgr.Middleware(h.handleUpload))
	http.HandleFunc("/api/tools/delete", h.authMgr.Middleware(h.handleDelete))
	http.HandleFunc("/api/tools/status", h.authMgr.Middleware(h.handleStatus))
	http.HandleFunc("/api/tools/download", h.authMgr.Middleware(h.handleDownload))
}

// handleList 获取工具列表
func (h *ToolsAPIHandler) handleList(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if h.minioCfg.Endpoint == "" {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "MinIO not configured"})
		return
	}
	minioClient, err := minioutil.NewClient(h.minioCfg)
	if err != nil {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": err.Error()})
		return
	}
	ctx := context.Background()
	data, err := minioClient.DownloadToMemory(ctx, "tools/tools.json")
	if err != nil {
		// 文件不存在时返回空列表
		json.NewEncoder(w).Encode(map[string]interface{}{"tools": []interface{}{}})
		return
	}
	var toolsConfig map[string]interface{}
	json.Unmarshal(data, &toolsConfig)
	json.NewEncoder(w).Encode(toolsConfig)
}

// handleInstall 安装工具到 Agent
func (h *ToolsAPIHandler) handleInstall(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method != "POST" {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "Method not allowed"})
		return
	}
	var req struct {
		AgentID  string `json:"agent_id"`
		ToolName string `json:"tool_name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "Invalid request"})
		return
	}
	h.server.mu.RLock()
	conn, ok := h.server.agents[req.AgentID]
	h.server.mu.RUnlock()
	if !ok {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "Agent not found or offline"})
		return
	}
	cmdID := fmt.Sprintf("tools-install-%d", time.Now().UnixNano())
	msg := Message{Type: "exec", CmdID: cmdID, Cmd: "tools install " + req.ToolName}
	if err := conn.WriteJSON(msg); err != nil {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "Failed to send command"})
		return
	}
	json.NewEncoder(w).Encode(map[string]interface{}{"success": true, "cmd_id": cmdID, "message": "Install command sent"})
}

// handleRemove 从 Agent 移除工具
func (h *ToolsAPIHandler) handleRemove(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method != "POST" {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "Method not allowed"})
		return
	}
	var req struct {
		AgentID  string `json:"agent_id"`
		ToolName string `json:"tool_name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "Invalid request"})
		return
	}
	h.server.mu.RLock()
	conn, ok := h.server.agents[req.AgentID]
	h.server.mu.RUnlock()
	if !ok {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "Agent not found or offline"})
		return
	}
	cmdID := fmt.Sprintf("tools-remove-%d", time.Now().UnixNano())
	msg := Message{Type: "exec", CmdID: cmdID, Cmd: "tools remove " + req.ToolName}
	if err := conn.WriteJSON(msg); err != nil {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "Failed to send command"})
		return
	}
	json.NewEncoder(w).Encode(map[string]interface{}{"success": true, "cmd_id": cmdID, "message": "Remove command sent"})
}

// handleUpload 上传工具到 MinIO
func (h *ToolsAPIHandler) handleUpload(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method != "POST" {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "Method not allowed"})
		return
	}
	if err := r.ParseMultipartForm(100 << 20); err != nil {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "Failed to parse form: " + err.Error()})
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "Failed to get file: " + err.Error()})
		return
	}
	defer file.Close()

	toolMeta := tools.BuildToolMeta(
		header.Filename,
		r.FormValue("name"),
		r.FormValue("description"),
		strings.TrimSpace(r.FormValue("category")),
	)
	toolName := toolMeta.Name
	toolDesc := toolMeta.Description
	toolCategory := toolMeta.Category
	toolDisplayName := toolMeta.DisplayName

	if h.minioCfg.Endpoint == "" {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "MinIO not configured"})
		return
	}
	minioClient, err := minioutil.NewClient(h.minioCfg)
	if err != nil {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": err.Error()})
		return
	}

	ctx := context.Background()
	objectKey := "tools/" + header.Filename
	if err := minioClient.UploadFromReader(ctx, objectKey, file, header.Size); err != nil {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "Upload failed: " + err.Error()})
		return
	}

	// 更新 tools.json
	var toolsConfig map[string]interface{}
	data, err := minioClient.DownloadToMemory(ctx, "tools/tools.json")
	if err != nil {
		toolsConfig = map[string]interface{}{"tools": []interface{}{}}
	} else {
		json.Unmarshal(data, &toolsConfig)
	}

	tools, ok := toolsConfig["tools"].([]interface{})
	if !ok {
		tools = []interface{}{}
	}

	found := false
	for i, t := range tools {
		if tm, ok := t.(map[string]interface{}); ok {
			if tm["name"] == toolName {
				tm["file"] = header.Filename
				tm["description"] = toolDesc
				if toolDisplayName != "" {
					tm["display_name"] = toolDisplayName
				}
				if toolCategory != "" {
					tm["category"] = toolCategory
				}
				tm["size"] = header.Size
				tm["updated_at"] = time.Now().Format("2006-01-02 15:04:05")
				tools[i] = tm
				found = true
				break
			}
		}
	}
	if !found {
		entry := map[string]interface{}{
			"name":        toolName,
			"file":        header.Filename,
			"description": toolDesc,
			"size":        header.Size,
			"created_at":  time.Now().Format("2006-01-02 15:04:05"),
		}
		if toolDisplayName != "" {
			entry["display_name"] = toolDisplayName
		}
		if toolCategory != "" {
			entry["category"] = toolCategory
		}
		tools = append(tools, entry)
	}
	toolsConfig["tools"] = tools

	configData, _ := json.MarshalIndent(toolsConfig, "", "  ")
	if err := minioClient.UploadFromReader(ctx, "tools/tools.json", bytes.NewReader(configData), int64(len(configData))); err != nil {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "Failed to update config: " + err.Error()})
		return
	}

	h.log.Info("Tool uploaded", map[string]interface{}{"name": toolName, "file": header.Filename})
	json.NewEncoder(w).Encode(map[string]interface{}{"success": true, "message": "Tool uploaded", "name": toolName})
}

// handleDelete 删除工具
func (h *ToolsAPIHandler) handleDelete(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method != "POST" {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "Method not allowed"})
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Name == "" {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "name required"})
		return
	}

	if h.minioCfg.Endpoint == "" {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "MinIO not configured"})
		return
	}
	minioClient, err := minioutil.NewClient(h.minioCfg)
	if err != nil {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": err.Error()})
		return
	}

	ctx := context.Background()
	data, err := minioClient.DownloadToMemory(ctx, "tools/tools.json")
	if err != nil {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "Tools config not found"})
		return
	}

	var toolsConfig map[string]interface{}
	json.Unmarshal(data, &toolsConfig)
	tools, _ := toolsConfig["tools"].([]interface{})

	var filename string
	newTools := []interface{}{}
	for _, t := range tools {
		if tm, ok := t.(map[string]interface{}); ok {
			if tm["name"] == req.Name {
				filename, _ = tm["file"].(string)
				continue
			}
			newTools = append(newTools, t)
		}
	}
	toolsConfig["tools"] = newTools

	if filename != "" {
		minioClient.DeleteObject(ctx, "tools/"+filename)
	}

	configData, _ := json.MarshalIndent(toolsConfig, "", "  ")
	minioClient.UploadFromReader(ctx, "tools/tools.json", bytes.NewReader(configData), int64(len(configData)))

	h.log.Info("Tool deleted", map[string]interface{}{"name": req.Name})
	json.NewEncoder(w).Encode(map[string]interface{}{"success": true, "message": "Tool deleted"})
}

// handleStatus 查询 Agent 工具状态
func (h *ToolsAPIHandler) handleStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	agentID := r.URL.Query().Get("agent_id")
	if agentID == "" {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "agent_id required"})
		return
	}
	h.server.mu.RLock()
	conn, ok := h.server.agents[agentID]
	h.server.mu.RUnlock()
	if !ok {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "Agent not found or offline"})
		return
	}
	cmdID := fmt.Sprintf("tools-status-%d", time.Now().UnixNano())
	msg := Message{Type: "exec", CmdID: cmdID, Cmd: "tools status"}
	if err := conn.WriteJSON(msg); err != nil {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "Failed to send command"})
		return
	}
	json.NewEncoder(w).Encode(map[string]interface{}{"success": true, "cmd_id": cmdID, "message": "Status command sent"})
}

// handleDownload 获取工具下载链接
func (h *ToolsAPIHandler) handleDownload(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	filename := r.URL.Query().Get("file")
	if filename == "" {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "file parameter required"})
		return
	}

	if h.minioCfg.Endpoint == "" {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "MinIO not configured"})
		return
	}
	minioClient, err := minioutil.NewClient(h.minioCfg)
	if err != nil {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": err.Error()})
		return
	}

	ctx := context.Background()
	objectKey := "tools/" + filename
	presignedURL, err := minioClient.GetPresignedDownloadURL(ctx, objectKey, 10*time.Minute)
	if err != nil {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "Generate download URL failed: " + err.Error()})
		return
	}

	json.NewEncoder(w).Encode(map[string]interface{}{"url": presignedURL, "filename": filename})
}
