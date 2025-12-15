// Remote Relay Server
// 远程命令中转服务器

package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"remote-manager/pkg/auth"
	"remote-manager/pkg/config"
	"remote-manager/pkg/crypto"
	"remote-manager/pkg/logger"
	minioutil "remote-manager/pkg/minio"
	"remote-manager/pkg/policy"
)

func main() {
	configFile := flag.String("config", "config.json", "Config file")
	port := flag.Int("port", 0, "Port")
	apiKey := flag.String("key", "", "API Key")
	keysFile := flag.String("keys", "", "Trusted keys file")
	logFile := flag.String("log", "", "Log file")
	jsonLog := flag.Bool("json-log", false, "Use JSON log format")
	tlsEnabled := flag.Bool("tls", false, "Enable TLS/HTTPS")
	tlsCert := flag.String("tls-cert", "", "TLS certificate file")
	tlsKey := flag.String("tls-key", "", "TLS private key file")
	authEnabled := flag.Bool("auth", false, "Enable Web UI authentication")
	flag.Parse()

	cfg, err := config.LoadRelayConfig(*configFile)
	if err != nil {
		fmt.Printf("Failed to load config: %v\n", err)
		os.Exit(1)
	}

	logPath := *logFile
	if logPath == "" {
		logPath = cfg.LogFile
	}
	var logOutput io.Writer = os.Stdout
	if logPath != "" {
		f, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
		if err != nil {
			fmt.Printf("Warning: Cannot open log file %s: %v\n", logPath, err)
		} else {
			logOutput = io.MultiWriter(os.Stdout, f)
		}
	}
	log := logger.New(&logger.Config{Level: logger.INFO, Output: logOutput, JSONMode: *jsonLog})

	if *port == 0 {
		*port = cfg.Port
	}
	if *apiKey == "" {
		*apiKey = cfg.Key
	}
	if *keysFile == "" {
		*keysFile = cfg.KeysFile
	}
	if *apiKey == "" {
		*apiKey, err = crypto.GenerateAPIKey()
		if err != nil {
			log.Errorf("Failed to generate API key: %v", err)
			os.Exit(1)
		}
		log.Info("Generated API Key", map[string]interface{}{"key": *apiKey})
	}

	server := NewRelayServer(*apiKey, *keysFile, log, cfg.MinIO)

	useAuth := *authEnabled || cfg.Auth.Enabled
	authMgr := auth.NewManager(&auth.Config{Enabled: useAuth, UsersFile: cfg.Auth.UsersFile, SessionTTL: cfg.Auth.SessionTTL})
	server.auth = authMgr
	if useAuth {
		log.Info("Authentication enabled", map[string]interface{}{"users_file": cfg.Auth.UsersFile})
	}

	policyMgr, err := policy.NewManager(policy.Config{
		Enabled: cfg.Policy.Enabled, PolicyFile: cfg.Policy.PolicyFile,
		AuditFile: cfg.Policy.AuditFile, MaxAuditLog: cfg.Policy.MaxAuditLog,
	})
	if err != nil {
		log.Errorf("Failed to initialize policy manager: %v", err)
	} else {
		server.policy = policyMgr
		if cfg.Policy.Enabled {
			log.Info("Command policy enabled", map[string]interface{}{"policy_file": cfg.Policy.PolicyFile})
		}
	}

	http.HandleFunc("/ws/agent", server.handleAgent)
	http.HandleFunc("/ws/client", server.handleClient)
	http.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("OK")) })
	http.HandleFunc("/metrics", server.metrics.Handler())

	http.HandleFunc("/api/login", authMgr.LoginHandler)
	http.HandleFunc("/api/logout", authMgr.LogoutHandler)
	http.HandleFunc("/api/me", authMgr.Middleware(authMgr.MeHandler))

	http.HandleFunc("/api/agents", authMgr.Middleware(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		agentList := server.agentMgr.List()
		details := make([]map[string]interface{}, 0, len(agentList))
		for _, a := range agentList {
			server.mu.RLock()
			_, online := server.agents[a.ID]
			server.mu.RUnlock()
			status := a.Status
			if online {
				status = "online"
			}
			details = append(details, map[string]interface{}{
				"id": a.ID, "name": a.Name, "group": a.Group, "tags": a.Tags,
				"hostname": a.Hostname, "os": a.OS, "status": status,
				"connected_at": a.ConnectedAt, "last_seen_at": a.LastSeenAt,
			})
		}
		json.NewEncoder(w).Encode(map[string]interface{}{"agents": details})
	}))

	http.HandleFunc("/api/history", authMgr.Middleware(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		limit := 50
		if l := r.URL.Query().Get("limit"); l != "" {
			fmt.Sscanf(l, "%d", &limit)
		}
		cmds := server.history.GetCommands(limit)
		json.NewEncoder(w).Encode(map[string]interface{}{"history": cmds})
	}))

	http.HandleFunc("/api/tools", authMgr.Middleware(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		minioCfg := cfg.MinIO
		if minioCfg.Endpoint == "" {
			json.NewEncoder(w).Encode(map[string]interface{}{"error": "MinIO not configured"})
			return
		}
		minioClient, err := minioutil.NewClient(minioCfg)
		if err != nil {
			json.NewEncoder(w).Encode(map[string]interface{}{"error": err.Error()})
			return
		}
		ctx := context.Background()
		data, err := minioClient.DownloadToMemory(ctx, "tools/tools.json")
		if err != nil {
			json.NewEncoder(w).Encode(map[string]interface{}{"error": "Failed to load tools config: " + err.Error()})
			return
		}
		var toolsConfig map[string]interface{}
		json.Unmarshal(data, &toolsConfig)
		json.NewEncoder(w).Encode(toolsConfig)
	}))

	http.HandleFunc("/api/tools/install", authMgr.Middleware(func(w http.ResponseWriter, r *http.Request) {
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
		server.mu.RLock()
		conn, ok := server.agents[req.AgentID]
		server.mu.RUnlock()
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
	}))

	http.HandleFunc("/api/tools/remove", authMgr.Middleware(func(w http.ResponseWriter, r *http.Request) {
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
		server.mu.RLock()
		conn, ok := server.agents[req.AgentID]
		server.mu.RUnlock()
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
	}))

	http.HandleFunc("/api/tools/status", authMgr.Middleware(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		agentID := r.URL.Query().Get("agent_id")
		if agentID == "" {
			json.NewEncoder(w).Encode(map[string]interface{}{"error": "agent_id required"})
			return
		}
		server.mu.RLock()
		conn, ok := server.agents[agentID]
		server.mu.RUnlock()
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
	}))

	http.HandleFunc("/download/", func(w http.ResponseWriter, r *http.Request) {
		filename := r.URL.Path[len("/download/"):]
		if filename == "" || strings.Contains(filename, "..") {
			http.Error(w, "Invalid filename", http.StatusBadRequest)
			return
		}
		filepath := "downloads/" + filename
		http.ServeFile(w, r, filepath)
	})

	webDir := "web"
	if _, err := os.Stat(webDir); err == nil {
		fs := http.FileServer(http.Dir(webDir))
		http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			path := r.URL.Path
			if path == "/" || !strings.Contains(path, ".") {
				http.ServeFile(w, r, webDir+"/index.html")
				return
			}
			fs.ServeHTTP(w, r)
		})
		log.Info("Web UI enabled", map[string]interface{}{"dir": webDir})
	} else {
		http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			server.mu.RLock()
			agents := make([]string, 0)
			for id := range server.agents {
				agents = append(agents, id)
			}
			server.mu.RUnlock()
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprintf(w, "<html><head><title>Relay Server</title></head><body>")
			fmt.Fprintf(w, "<h1>Relay Server</h1><p>Online Agents: %d</p><ul>", len(agents))
			for _, id := range agents {
				fmt.Fprintf(w, "<li>%s</li>", id)
			}
			fmt.Fprintf(w, "</ul></body></html>")
		})
	}

	addr := fmt.Sprintf(":%d", *port)
	useTLS := *tlsEnabled || cfg.TLS.Enabled
	certFile := *tlsCert
	keyFile := *tlsKey
	if certFile == "" {
		certFile = cfg.TLS.CertFile
	}
	if keyFile == "" {
		keyFile = cfg.TLS.KeyFile
	}

	if useTLS {
		if certFile == "" || keyFile == "" {
			log.Errorf("TLS enabled but certificate or key file not specified")
			os.Exit(1)
		}
		log.Info("Relay Server starting with TLS", map[string]interface{}{"port": *port, "api_key": *apiKey, "cert": certFile})
		if err := http.ListenAndServeTLS(addr, certFile, keyFile, nil); err != nil {
			log.Errorf("Server failed: %v", err)
			os.Exit(1)
		}
	} else {
		log.Info("Relay Server starting", map[string]interface{}{"port": *port, "api_key": *apiKey})
		if err := http.ListenAndServe(addr, nil); err != nil {
			log.Errorf("Server failed: %v", err)
			os.Exit(1)
		}
	}
}
