// Package metrics 提供简单的监控指标收集
package metrics

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

// Counter 计数器
type Counter struct {
	value uint64
}

// Inc 增加计数
func (c *Counter) Inc() {
	atomic.AddUint64(&c.value, 1)
}

// Add 增加指定值
func (c *Counter) Add(n uint64) {
	atomic.AddUint64(&c.value, n)
}

// Value 获取当前值
func (c *Counter) Value() uint64 {
	return atomic.LoadUint64(&c.value)
}

// Gauge 仪表盘（可增可减）
type Gauge struct {
	value int64
}

// Set 设置值
func (g *Gauge) Set(n int64) {
	atomic.StoreInt64(&g.value, n)
}

// Inc 增加
func (g *Gauge) Inc() {
	atomic.AddInt64(&g.value, 1)
}

// Dec 减少
func (g *Gauge) Dec() {
	atomic.AddInt64(&g.value, -1)
}

// Value 获取当前值
func (g *Gauge) Value() int64 {
	return atomic.LoadInt64(&g.value)
}

// Histogram 直方图（简化版，只记录总数、总和、最大最小）
type Histogram struct {
	mu    sync.RWMutex
	count uint64
	sum   float64
	min   float64
	max   float64
}

// Observe 记录观测值
func (h *Histogram) Observe(v float64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.count++
	h.sum += v
	if h.count == 1 || v < h.min {
		h.min = v
	}
	if v > h.max {
		h.max = v
	}
}

// Stats 获取统计信息
func (h *Histogram) Stats() (count uint64, sum, min, max, avg float64) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	count = h.count
	sum = h.sum
	min = h.min
	max = h.max
	if count > 0 {
		avg = sum / float64(count)
	}
	return
}

// RelayMetrics Relay 服务器指标
type RelayMetrics struct {
	// 连接相关
	AgentsOnline    Gauge
	ClientsOnline   Gauge
	TotalAgentConn  Counter
	TotalClientConn Counter

	// 命令相关
	CommandsTotal   Counter
	CommandsSuccess Counter
	CommandsFailed  Counter
	CommandLatency  Histogram

	// 文件传输
	FilesUploaded   Counter
	FilesDownloaded Counter
	BytesUploaded   Counter
	BytesDownloaded Counter

	// 错误
	AuthFailures Counter
	Errors       Counter

	// 启动时间
	StartTime time.Time
}

// NewRelayMetrics 创建 Relay 指标
func NewRelayMetrics() *RelayMetrics {
	return &RelayMetrics{
		StartTime: time.Now(),
	}
}

// Snapshot 获取指标快照
func (m *RelayMetrics) Snapshot() map[string]interface{} {
	cmdCount, cmdSum, cmdMin, cmdMax, cmdAvg := m.CommandLatency.Stats()
	return map[string]interface{}{
		"uptime_seconds":    time.Since(m.StartTime).Seconds(),
		"agents_online":     m.AgentsOnline.Value(),
		"clients_online":    m.ClientsOnline.Value(),
		"total_agent_conn":  m.TotalAgentConn.Value(),
		"total_client_conn": m.TotalClientConn.Value(),
		"commands_total":    m.CommandsTotal.Value(),
		"commands_success":  m.CommandsSuccess.Value(),
		"commands_failed":   m.CommandsFailed.Value(),
		"command_latency_ms": map[string]interface{}{
			"count": cmdCount,
			"sum":   cmdSum,
			"min":   cmdMin,
			"max":   cmdMax,
			"avg":   cmdAvg,
		},
		"files_uploaded":   m.FilesUploaded.Value(),
		"files_downloaded": m.FilesDownloaded.Value(),
		"bytes_uploaded":   m.BytesUploaded.Value(),
		"bytes_downloaded": m.BytesDownloaded.Value(),
		"auth_failures":    m.AuthFailures.Value(),
		"errors":           m.Errors.Value(),
	}
}

// PrometheusFormat 输出 Prometheus 格式
func (m *RelayMetrics) PrometheusFormat() string {
	cmdCount, cmdSum, cmdMin, cmdMax, _ := m.CommandLatency.Stats()
	return fmt.Sprintf(`# HELP relay_uptime_seconds Uptime in seconds
# TYPE relay_uptime_seconds gauge
relay_uptime_seconds %.2f

# HELP relay_agents_online Current online agents
# TYPE relay_agents_online gauge
relay_agents_online %d

# HELP relay_clients_online Current online clients
# TYPE relay_clients_online gauge
relay_clients_online %d

# HELP relay_connections_total Total connections
# TYPE relay_connections_total counter
relay_connections_total{type="agent"} %d
relay_connections_total{type="client"} %d

# HELP relay_commands_total Total commands
# TYPE relay_commands_total counter
relay_commands_total{status="success"} %d
relay_commands_total{status="failed"} %d

# HELP relay_command_latency_ms Command latency in milliseconds
# TYPE relay_command_latency_ms summary
relay_command_latency_ms_count %d
relay_command_latency_ms_sum %.2f
relay_command_latency_ms_min %.2f
relay_command_latency_ms_max %.2f

# HELP relay_files_total Files transferred
# TYPE relay_files_total counter
relay_files_total{direction="upload"} %d
relay_files_total{direction="download"} %d

# HELP relay_bytes_total Bytes transferred
# TYPE relay_bytes_total counter
relay_bytes_total{direction="upload"} %d
relay_bytes_total{direction="download"} %d

# HELP relay_auth_failures_total Authentication failures
# TYPE relay_auth_failures_total counter
relay_auth_failures_total %d

# HELP relay_errors_total Total errors
# TYPE relay_errors_total counter
relay_errors_total %d
`,
		time.Since(m.StartTime).Seconds(),
		m.AgentsOnline.Value(),
		m.ClientsOnline.Value(),
		m.TotalAgentConn.Value(),
		m.TotalClientConn.Value(),
		m.CommandsSuccess.Value(),
		m.CommandsFailed.Value(),
		cmdCount, cmdSum, cmdMin, cmdMax,
		m.FilesUploaded.Value(),
		m.FilesDownloaded.Value(),
		m.BytesUploaded.Value(),
		m.BytesDownloaded.Value(),
		m.AuthFailures.Value(),
		m.Errors.Value(),
	)
}

// Handler 返回 HTTP 处理器
func (m *RelayMetrics) Handler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		accept := r.Header.Get("Accept")
		if accept == "application/json" || r.URL.Query().Get("format") == "json" {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(m.Snapshot())
		} else {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.Write([]byte(m.PrometheusFormat()))
		}
	}
}
