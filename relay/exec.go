// 命令执行处理

package main

import (
	"fmt"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"remote-manager/pkg/history"
)

// handleExec 处理命令执行请求
func (s *RelayServer) handleExec(clientConn *websocket.Conn, msg *Message) {
	startTime := time.Now()
	s.metrics.CommandsTotal.Inc()

	targetID := msg.TargetID
	if targetID == "" {
		targetID = "default"
	}

	if s.policy != nil && s.policy.IsEnabled() {
		checkResult := s.policy.Check(targetID, msg.Cmd)
		s.policy.Audit(targetID, "", msg.Cmd, checkResult, checkResult.Allowed)

		if !checkResult.Allowed {
			s.metrics.CommandsFailed.Inc()
			s.log.Warn("Command blocked by policy", map[string]interface{}{
				"agent_id": targetID, "command": msg.Cmd, "reason": checkResult.DenyReason,
			})
			clientConn.WriteJSON(Message{
				Type: "result", CmdID: msg.CmdID,
				Error: fmt.Sprintf("命令被安全策略拦截: %s", checkResult.DenyReason),
			})
			return
		}

		if checkResult.AuditRequired {
			s.log.Info("High-risk command executed", map[string]interface{}{
				"agent_id": targetID, "command": msg.Cmd,
			})
		}
	}

	s.mu.RLock()
	agentConn, ok := s.agents[targetID]
	s.mu.RUnlock()

	if !ok {
		s.metrics.CommandsFailed.Inc()
		clientConn.WriteJSON(Message{Type: "result", CmdID: msg.CmdID, Error: fmt.Sprintf("Agent '%s' not connected", targetID)})
		return
	}

	resultCh := make(chan *Message, 1)
	s.mu.Lock()
	s.pending[msg.CmdID] = resultCh
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.pending, msg.CmdID)
		s.mu.Unlock()
	}()

	err := agentConn.WriteJSON(Message{Type: "exec", CmdID: msg.CmdID, Cmd: msg.Cmd, Cwd: msg.Cwd, Timeout: msg.Timeout})
	if err != nil {
		s.metrics.CommandsFailed.Inc()
		clientConn.WriteJSON(Message{Type: "result", CmdID: msg.CmdID, Error: "Send to agent failed"})
		return
	}

	timeout := msg.Timeout
	if timeout <= 0 {
		timeout = 60
	}
	select {
	case result := <-resultCh:
		latency := float64(time.Since(startTime).Milliseconds())
		s.metrics.CommandLatency.Observe(latency)
		success := result.Error == ""
		if !success {
			s.metrics.CommandsFailed.Inc()
		} else {
			s.metrics.CommandsSuccess.Inc()
		}
		record := &history.CommandRecord{
			ID: msg.CmdID, AgentID: targetID, Command: msg.Cmd, Cwd: msg.Cwd,
			StartTime: startTime, EndTime: time.Now(),
			Duration: time.Since(startTime).Milliseconds(), Success: success,
		}
		if result.Result != nil {
			if rc, ok := result.Result["returncode"].(float64); ok {
				record.ReturnCode = int(rc)
			}
			if stdout, ok := result.Result["stdout"].(string); ok {
				record.Stdout = stdout
			}
			if stderr, ok := result.Result["stderr"].(string); ok {
				record.Stderr = stderr
			}
		}
		if result.Error != "" {
			record.Error = result.Error
		}
		s.history.AddCommand(record)
		clientConn.WriteJSON(result)
	case <-time.After(time.Duration(timeout+5) * time.Second):
		s.metrics.CommandsFailed.Inc()
		s.history.AddCommand(&history.CommandRecord{
			ID: msg.CmdID, AgentID: targetID, Command: msg.Cmd,
			StartTime: startTime, EndTime: time.Now(),
			Duration: time.Since(startTime).Milliseconds(), Success: false, Error: "Timeout",
		})
		clientConn.WriteJSON(Message{Type: "result", CmdID: msg.CmdID, Error: "Timeout"})
	}
}

// handleProxyExec 处理代理执行请求
func (s *RelayServer) handleProxyExec(clientConn *websocket.Conn, msg *Message) {
	startTime := time.Now()
	s.metrics.CommandsTotal.Inc()

	jumpAgentID := msg.TargetID
	if jumpAgentID == "" {
		jumpAgentID = "default"
	}

	s.log.Info("Proxy exec request", map[string]interface{}{
		"jump_agent": jumpAgentID, "proxy_target": msg.ProxyTarget,
		"proxy_server": msg.ProxyServer, "command": msg.Cmd,
	})

	s.mu.RLock()
	agentConn, ok := s.agents[jumpAgentID]
	s.mu.RUnlock()

	if !ok {
		s.metrics.CommandsFailed.Inc()
		clientConn.WriteJSON(Message{Type: "result", CmdID: msg.CmdID, Error: fmt.Sprintf("Jump agent '%s' not connected", jumpAgentID)})
		return
	}

	resultCh := make(chan *Message, 1)
	s.mu.Lock()
	s.pending[msg.CmdID] = resultCh
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.pending, msg.CmdID)
		s.mu.Unlock()
	}()

	proxyMsg := Message{
		Type: "proxy_exec", CmdID: msg.CmdID, Cmd: msg.Cmd, Cwd: msg.Cwd, Timeout: msg.Timeout,
		ProxyTarget: msg.ProxyTarget, ProxyServer: msg.ProxyServer, ProxyKey: msg.ProxyKey,
	}

	if err := agentConn.WriteJSON(proxyMsg); err != nil {
		s.metrics.CommandsFailed.Inc()
		clientConn.WriteJSON(Message{Type: "result", CmdID: msg.CmdID, Error: "Send to jump agent failed"})
		return
	}

	timeout := msg.Timeout
	if timeout <= 0 {
		timeout = 60
	}

	select {
	case result := <-resultCh:
		latency := float64(time.Since(startTime).Milliseconds())
		s.metrics.CommandLatency.Observe(latency)
		if result.Error != "" {
			s.metrics.CommandsFailed.Inc()
		} else {
			s.metrics.CommandsSuccess.Inc()
		}
		clientConn.WriteJSON(result)
	case <-time.After(time.Duration(timeout+10) * time.Second):
		s.metrics.CommandsFailed.Inc()
		clientConn.WriteJSON(Message{Type: "result", CmdID: msg.CmdID, Error: "Proxy execution timeout"})
	}
}

// handleBatchExec 批量执行命令
func (s *RelayServer) handleBatchExec(clientConn *websocket.Conn, msg *Message) {
	targetIDs := msg.TargetIDs
	if len(targetIDs) == 0 {
		clientConn.WriteJSON(Message{Type: "batch_result", CmdID: msg.CmdID, Error: "No targets specified"})
		return
	}

	results := make(map[string]interface{})
	var resultsMu sync.Mutex
	var wg sync.WaitGroup

	for _, targetID := range targetIDs {
		wg.Add(1)
		go func(tid string) {
			defer wg.Done()

			s.mu.RLock()
			agentConn, ok := s.agents[tid]
			s.mu.RUnlock()

			if !ok {
				resultsMu.Lock()
				results[tid] = map[string]interface{}{"error": "Agent not connected"}
				resultsMu.Unlock()
				return
			}

			cmdID := msg.CmdID + "-" + tid
			resultCh := make(chan *Message, 1)
			s.mu.Lock()
			s.pending[cmdID] = resultCh
			s.mu.Unlock()
			defer func() {
				s.mu.Lock()
				delete(s.pending, cmdID)
				s.mu.Unlock()
			}()

			err := agentConn.WriteJSON(Message{Type: "exec", CmdID: cmdID, Cmd: msg.Cmd, Cwd: msg.Cwd, Timeout: msg.Timeout})
			if err != nil {
				resultsMu.Lock()
				results[tid] = map[string]interface{}{"error": "Send failed"}
				resultsMu.Unlock()
				return
			}

			timeout := msg.Timeout
			if timeout <= 0 {
				timeout = 60
			}
			select {
			case result := <-resultCh:
				resultsMu.Lock()
				results[tid] = result.Result
				resultsMu.Unlock()
			case <-time.After(time.Duration(timeout+5) * time.Second):
				resultsMu.Lock()
				results[tid] = map[string]interface{}{"error": "Timeout"}
				resultsMu.Unlock()
			}
		}(targetID)
	}

	wg.Wait()
	clientConn.WriteJSON(Message{Type: "batch_result", CmdID: msg.CmdID, Results: results})
}
