// HTTP API 处理器

package main

import (
	"encoding/json"
	"fmt"
	"net/http"

	"remote-manager/pkg/auth"
	"remote-manager/pkg/logger"
)

// APIHandler API 处理器
type APIHandler struct {
	server  *RelayServer
	authMgr *auth.Manager
	log     *logger.Logger
}

// NewAPIHandler 创建 API 处理器
func NewAPIHandler(server *RelayServer, authMgr *auth.Manager, log *logger.Logger) *APIHandler {
	return &APIHandler{server: server, authMgr: authMgr, log: log}
}

// RegisterRoutes 注册 API 路由
func (h *APIHandler) RegisterRoutes() {
	http.HandleFunc("/api/login", h.authMgr.LoginHandler)
	http.HandleFunc("/api/logout", h.authMgr.LogoutHandler)
	http.HandleFunc("/api/me", h.authMgr.Middleware(h.authMgr.MeHandler))
	http.HandleFunc("/api/change-password", h.authMgr.Middleware(h.handleChangePassword))
	http.HandleFunc("/api/agents", h.authMgr.Middleware(h.handleAgents))
	http.HandleFunc("/api/history", h.authMgr.Middleware(h.handleHistory))
}

// handleChangePassword 修改密码
func (h *APIHandler) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method != "POST" {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "Method not allowed"})
		return
	}
	var req struct {
		OldPassword string `json:"old_password"`
		NewPassword string `json:"new_password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "Invalid request"})
		return
	}
	if req.NewPassword == "" || len(req.NewPassword) < 6 {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "Password must be at least 6 characters"})
		return
	}
	username := r.Header.Get("X-User")
	if username == "" {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "Not authenticated"})
		return
	}
	if _, err := h.authMgr.Authenticate(username, req.OldPassword); err != nil {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "Current password is incorrect"})
		return
	}
	if err := h.authMgr.UpdatePassword(username, req.NewPassword); err != nil {
		json.NewEncoder(w).Encode(map[string]interface{}{"error": err.Error()})
		return
	}
	h.log.Info("Password changed", map[string]interface{}{"user": username})
	json.NewEncoder(w).Encode(map[string]interface{}{"success": true, "message": "Password changed successfully"})
}

// handleAgents 获取 Agent 列表
func (h *APIHandler) handleAgents(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	agentList := h.server.agentMgr.List()
	details := make([]map[string]interface{}, 0, len(agentList))
	for _, a := range agentList {
		h.server.mu.RLock()
		_, online := h.server.agents[a.ID]
		h.server.mu.RUnlock()
		status := a.Status
		if online {
			status = "online"
		}
		details = append(details, map[string]interface{}{
			"id": a.ID, "name": a.Name, "group": a.Group, "tag": a.Tag, "tags": a.Tags,
			"hostname": a.Hostname, "os": a.OS, "status": status,
			"connected_at": a.ConnectedAt, "last_seen_at": a.LastSeenAt,
		})
	}
	json.NewEncoder(w).Encode(map[string]interface{}{"agents": details})
}

// handleHistory 获取命令历史
func (h *APIHandler) handleHistory(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	limit := 50
	if l := r.URL.Query().Get("limit"); l != "" {
		fmt.Sscanf(l, "%d", &limit)
	}
	cmds := h.server.history.GetCommands(limit)
	json.NewEncoder(w).Encode(map[string]interface{}{"history": cmds})
}
