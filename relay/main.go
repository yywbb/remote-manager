// Remote Relay Server
// 远程命令中转服务器

package main

import (
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"

	"remote-manager/pkg/auth"
	"remote-manager/pkg/config"
	"remote-manager/pkg/logger"
	"remote-manager/pkg/policy"
	"remote-manager/pkg/version"
)

func main() {
	showVersion := flag.Bool("version", false, "Show version")
	configFile := flag.String("config", "config.json", "Config file")
	listenAddress := flag.String("listen-address", "", "Listen address (for example 127.0.0.1)")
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

	if *showVersion {
		info := version.GetInfo()
		fmt.Printf("Relay Server v%s\n", info.Version)
		fmt.Printf("Commit: %s\n", info.GitCommit)
		fmt.Printf("Build Date: %s\n", info.BuildDate)
		fmt.Printf("OS/Arch: %s/%s\n", info.OS, info.Arch)
		return
	}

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
	if *listenAddress == "" {
		*listenAddress = cfg.ListenAddress
	}
	*apiKey, err = requireAPIKey(*apiKey)
	if err != nil {
		log.Errorf("Invalid Relay authentication configuration: %v", err)
		os.Exit(1)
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
	http.HandleFunc("/api/version/check", server.handleVersionCheck)
	http.HandleFunc("/api/version/reload", server.handleVersionReload)
	http.HandleFunc("/api/version/update", server.handleVersionUpdate)

	// 注册 API 路由
	apiHandler := NewAPIHandler(server, authMgr, log)
	apiHandler.RegisterRoutes()

	// 注册工具管理 API 路由
	toolsHandler := NewToolsAPIHandler(server, authMgr, cfg.MinIO, log)
	toolsHandler.RegisterRoutes()

	// 注册部署资源管理 API 路由
	deployHandler := NewDeployAPIHandler(server, authMgr, cfg.MinIO, log)
	deployHandler.RegisterRoutes()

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

	addr := buildListenAddress(*listenAddress, *port)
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
		logRelayStartup(log, addr, true, certFile)
		if err := http.ListenAndServeTLS(addr, certFile, keyFile, nil); err != nil {
			log.Errorf("Server failed: %v", err)
			os.Exit(1)
		}
	} else {
		logRelayStartup(log, addr, false, "")
		if err := http.ListenAndServe(addr, nil); err != nil {
			log.Errorf("Server failed: %v", err)
			os.Exit(1)
		}
	}
}

func requireAPIKey(apiKey string) (string, error) {
	if apiKey == "" {
		return "", fmt.Errorf("API key is required; set config key, -key, or RELAY_API_KEY")
	}
	return apiKey, nil
}

func buildListenAddress(listenAddress string, port int) string {
	host := strings.TrimSpace(listenAddress)
	if host == "" {
		return ":" + strconv.Itoa(port)
	}
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	}
	return net.JoinHostPort(host, strconv.Itoa(port))
}

func logRelayStartup(log *logger.Logger, addr string, useTLS bool, certFile string) {
	fields := map[string]interface{}{"listen_address": addr}
	if useTLS {
		fields["cert"] = certFile
		log.Info("Relay Server starting with TLS", fields)
		return
	}
	log.Info("Relay Server starting", fields)
}
