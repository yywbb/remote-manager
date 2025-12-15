// Package auth 提供用户认证和会话管理
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"sync"
	"time"
)

// User 用户信息
type User struct {
	Username  string    `json:"username"`
	Password  string    `json:"password"` // SHA256 hash
	Role      string    `json:"role"`     // admin, user
	CreatedAt time.Time `json:"created_at"`
	LastLogin time.Time `json:"last_login,omitempty"`
}

// Session 会话信息
type Session struct {
	Token     string    `json:"token"`
	Username  string    `json:"username"`
	Role      string    `json:"role"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

// Manager 认证管理器
type Manager struct {
	mu         sync.RWMutex
	users      map[string]*User
	sessions   map[string]*Session
	usersFile  string
	sessionTTL time.Duration
	cookieName string
	enabled    bool
}

// Config 认证配置
type Config struct {
	Enabled    bool   `json:"enabled"`
	UsersFile  string `json:"users_file"`
	SessionTTL int    `json:"session_ttl_hours"` // 小时
	CookieName string `json:"cookie_name"`
}

// DefaultConfig 默认配置
func DefaultConfig() *Config {
	return &Config{
		Enabled:    false,
		UsersFile:  "users.json",
		SessionTTL: 24,
		CookieName: "rm_session",
	}
}

// NewManager 创建认证管理器
func NewManager(cfg *Config) *Manager {
	if cfg == nil {
		cfg = DefaultConfig()
	}
	m := &Manager{
		users:      make(map[string]*User),
		sessions:   make(map[string]*Session),
		usersFile:  cfg.UsersFile,
		sessionTTL: time.Duration(cfg.SessionTTL) * time.Hour,
		cookieName: cfg.CookieName,
		enabled:    cfg.Enabled,
	}
	if m.cookieName == "" {
		m.cookieName = "rm_session"
	}
	if m.sessionTTL == 0 {
		m.sessionTTL = 24 * time.Hour
	}
	m.loadUsers()
	// 如果没有用户，创建默认管理员（生成随机密码）
	if len(m.users) == 0 && m.enabled {
		randomPass := generateRandomPassword(16)
		m.CreateUser("admin", randomPass, "admin")
		fmt.Printf("\n========================================\n")
		fmt.Printf("  首次启动，已创建管理员账号\n")
		fmt.Printf("  用户名: admin\n")
		fmt.Printf("  密码: %s\n", randomPass)
		fmt.Printf("  请立即登录并修改密码！\n")
		fmt.Printf("========================================\n\n")
	}
	// 启动会话清理
	go m.cleanupSessions()
	return m
}

// IsEnabled 检查认证是否启用
func (m *Manager) IsEnabled() bool {
	return m.enabled
}

// loadUsers 加载用户数据
func (m *Manager) loadUsers() {
	if m.usersFile == "" {
		return
	}
	data, err := os.ReadFile(m.usersFile)
	if err != nil {
		return
	}
	var users map[string]*User
	if err := json.Unmarshal(data, &users); err != nil {
		return
	}
	m.users = users
}

// saveUsers 保存用户数据
func (m *Manager) saveUsers() {
	if m.usersFile == "" {
		return
	}
	data, _ := json.MarshalIndent(m.users, "", "  ")
	os.WriteFile(m.usersFile, data, 0600)
}

// generateRandomPassword 生成随机密码
func generateRandomPassword(length int) string {
	const chars = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789!@#$%^&*"
	bytes := make([]byte, length)
	rand.Read(bytes)
	for i := range bytes {
		bytes[i] = chars[int(bytes[i])%len(chars)]
	}
	return string(bytes)
}

// HashPassword 密码哈希
func HashPassword(password string) string {
	hash := sha256.Sum256([]byte(password))
	return hex.EncodeToString(hash[:])
}

// GenerateToken 生成会话令牌
func GenerateToken() (string, error) {
	bytes := make([]byte, 32)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return hex.EncodeToString(bytes), nil
}

// CreateUser 创建用户
func (m *Manager) CreateUser(username, password, role string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, exists := m.users[username]; exists {
		return fmt.Errorf("user already exists")
	}

	m.users[username] = &User{
		Username:  username,
		Password:  HashPassword(password),
		Role:      role,
		CreatedAt: time.Now(),
	}
	m.saveUsers()
	return nil
}

// UpdatePassword 更新密码
func (m *Manager) UpdatePassword(username, newPassword string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	user, exists := m.users[username]
	if !exists {
		return fmt.Errorf("user not found")
	}

	user.Password = HashPassword(newPassword)
	m.saveUsers()
	return nil
}

// DeleteUser 删除用户
func (m *Manager) DeleteUser(username string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, exists := m.users[username]; !exists {
		return fmt.Errorf("user not found")
	}

	delete(m.users, username)
	m.saveUsers()
	return nil
}

// Authenticate 验证用户
func (m *Manager) Authenticate(username, password string) (*Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	user, exists := m.users[username]
	if !exists {
		return nil, fmt.Errorf("invalid credentials")
	}

	if user.Password != HashPassword(password) {
		return nil, fmt.Errorf("invalid credentials")
	}

	// 更新最后登录时间
	user.LastLogin = time.Now()
	m.saveUsers()

	// 创建会话
	token, err := GenerateToken()
	if err != nil {
		return nil, err
	}

	session := &Session{
		Token:     token,
		Username:  username,
		Role:      user.Role,
		CreatedAt: time.Now(),
		ExpiresAt: time.Now().Add(m.sessionTTL),
	}
	m.sessions[token] = session

	return session, nil
}

// ValidateSession 验证会话
func (m *Manager) ValidateSession(token string) (*Session, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	session, exists := m.sessions[token]
	if !exists {
		return nil, false
	}

	if time.Now().After(session.ExpiresAt) {
		return nil, false
	}

	return session, true
}

// Logout 登出
func (m *Manager) Logout(token string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.sessions, token)
}

// cleanupSessions 清理过期会话
func (m *Manager) cleanupSessions() {
	ticker := time.NewTicker(10 * time.Minute)
	for range ticker.C {
		m.mu.Lock()
		now := time.Now()
		for token, session := range m.sessions {
			if now.After(session.ExpiresAt) {
				delete(m.sessions, token)
			}
		}
		m.mu.Unlock()
	}
}

// GetUsers 获取用户列表（不含密码）
func (m *Manager) GetUsers() []map[string]interface{} {
	m.mu.RLock()
	defer m.mu.RUnlock()

	users := make([]map[string]interface{}, 0, len(m.users))
	for _, u := range m.users {
		users = append(users, map[string]interface{}{
			"username":   u.Username,
			"role":       u.Role,
			"created_at": u.CreatedAt,
			"last_login": u.LastLogin,
		})
	}
	return users
}

// Middleware HTTP 认证中间件
func (m *Manager) Middleware(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !m.enabled {
			next(w, r)
			return
		}

		// 检查 Cookie
		cookie, err := r.Cookie(m.cookieName)
		if err == nil {
			if session, valid := m.ValidateSession(cookie.Value); valid {
				// 将用户信息添加到请求上下文
				r.Header.Set("X-User", session.Username)
				r.Header.Set("X-Role", session.Role)
				next(w, r)
				return
			}
		}

		// 检查 Authorization header
		if auth := r.Header.Get("Authorization"); auth != "" {
			if len(auth) > 7 && auth[:7] == "Bearer " {
				token := auth[7:]
				if session, valid := m.ValidateSession(token); valid {
					r.Header.Set("X-User", session.Username)
					r.Header.Set("X-Role", session.Role)
					next(w, r)
					return
				}
			}
		}

		http.Error(w, "Unauthorized", http.StatusUnauthorized)
	}
}

// LoginHandler 登录处理
func (m *Manager) LoginHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid request", http.StatusBadRequest)
		return
	}

	session, err := m.Authenticate(req.Username, req.Password)
	if err != nil {
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(map[string]string{"error": "Invalid credentials"})
		return
	}

	// 设置 Cookie
	http.SetCookie(w, &http.Cookie{
		Name:     m.cookieName,
		Value:    session.Token,
		Path:     "/",
		Expires:  session.ExpiresAt,
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"token":    session.Token,
		"username": session.Username,
		"role":     session.Role,
		"expires":  session.ExpiresAt,
	})
}

// LogoutHandler 登出处理
func (m *Manager) LogoutHandler(w http.ResponseWriter, r *http.Request) {
	cookie, err := r.Cookie(m.cookieName)
	if err == nil {
		m.Logout(cookie.Value)
	}

	// 清除 Cookie
	http.SetCookie(w, &http.Cookie{
		Name:     m.cookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
	})

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
}

// MeHandler 获取当前用户信息
func (m *Manager) MeHandler(w http.ResponseWriter, r *http.Request) {
	if !m.enabled {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"auth_enabled": false,
		})
		return
	}

	username := r.Header.Get("X-User")
	role := r.Header.Get("X-Role")

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"auth_enabled": true,
		"username":     username,
		"role":         role,
	})
}
