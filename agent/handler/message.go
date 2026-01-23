// Package handler 提供消息处理功能
package handler

import (
	"fmt"
	"os"
	"os/exec"
	"time"

	"remote-manager/agent/core"
)

// HandleMessage 处理 WebSocket 消息
func HandleMessage(a *core.Agent, msg core.Message) {
	switch msg.Type {
	case "exec":
		go func(m core.Message) {
			fmt.Printf("[Command] %s\n", m.Cmd)
			os.Stdout.Sync()
			result := HandleCommand(a, &m)
			resp := core.Message{Type: "result", CmdID: m.CmdID, Result: result}
			a.WriteJSON(resp)
			if stdout, ok := result["stdout"].(string); ok && stdout != "" {
				fmt.Print(stdout)
			}
			if stderr, ok := result["stderr"].(string); ok && stderr != "" {
				fmt.Printf("[stderr] %s", stderr)
			}
			os.Stdout.Sync()
		}(msg)
	case "pong":
	case "save_file":
		go func(m core.Message) {
			fmt.Printf("[Save File] %s -> %s\n", m.Filename, m.Cmd)
			os.Stdout.Sync()
			result := SaveFile(a, &m)
			resp := core.Message{Type: "file_result", TransferID: m.TransferID, Result: result}
			if errMsg, ok := result["error"].(string); ok && errMsg != "" {
				resp.Error = errMsg
			}
			a.WriteJSON(resp)
			os.Stdout.Sync()
		}(msg)
	case "save_chunk":
		go func(m core.Message) {
			fmt.Printf("[Chunk] %s chunk %d/%d\n", m.Filename, m.ChunkIndex+1, m.TotalChunks)
			os.Stdout.Sync()
			result, completed := SaveChunk(a, &m)
			chunkID := fmt.Sprintf("%s-%d", m.TransferID, m.ChunkIndex)
			resp := core.Message{Type: "chunk_result", TransferID: chunkID, Result: result}
			if errMsg, ok := result["error"].(string); ok && errMsg != "" {
				resp.Error = errMsg
			}
			if completed {
				if stdout, ok := result["stdout"].(string); ok {
					fmt.Print(stdout)
				}
			}
			a.WriteJSON(resp)
			os.Stdout.Sync()
		}(msg)
	case "minio_download":
		go func(m core.Message) {
			fmt.Printf("[MinIO Download] %s -> %s\n", m.MinioKey, m.DestPath)
			os.Stdout.Sync()
			result := DownloadFromMinIO(a, &m)
			resp := core.Message{Type: "file_result", TransferID: m.TransferID, Result: result}
			if errMsg, ok := result["error"].(string); ok && errMsg != "" {
				resp.Error = errMsg
			}
			a.WriteJSON(resp)
			os.Stdout.Sync()
		}(msg)
	case "minio_upload":
		go func(m core.Message) {
			fmt.Printf("[MinIO Upload] %s -> %s\n", m.Cmd, m.MinioKey)
			os.Stdout.Sync()
			result := UploadToMinIO(a, &m)
			resp := core.Message{Type: "file_result", TransferID: m.TransferID, Result: result}
			if errMsg, ok := result["error"].(string); ok && errMsg != "" {
				resp.Error = errMsg
			}
			a.WriteJSON(resp)
			os.Stdout.Sync()
		}(msg)
	case "agent_update":
		go func(m core.Message) {
			fmt.Printf("[Agent Update] Downloading new version...\n")
			os.Stdout.Sync()
			result := UpdateAgent(a, &m)
			resp := core.Message{Type: "file_result", TransferID: m.TransferID, Result: result}
			if errMsg, ok := result["error"].(string); ok && errMsg != "" {
				resp.Error = errMsg
			}
			a.WriteJSON(resp)
			os.Stdout.Sync()

			// 如果更新成功，重启 Agent
			if result["success"] == true {
				exePath, _ := os.Executable()
				cmd := exec.Command(exePath, os.Args[1:]...)
				cmd.Start()
				os.Exit(0)
			}
		}(msg)
	case "check_update":
		go func(m core.Message) {
			fmt.Printf("[Update Check] Manual check requested\n")
			os.Stdout.Sync()
			result := HandleCheckUpdate(a, &m)

			// Send response BEFORE restarting
			resp := core.Message{Type: "result", CmdID: m.CmdID, Result: result}
			a.WriteJSON(resp)
			os.Stdout.Sync()

			// If restart flag is set, restart agent
			if val, ok := result["restarting"].(bool); ok && val {
				time.Sleep(1 * time.Second) // Give time for message to send
				exePath, _ := os.Executable()
				cmd := exec.Command(exePath, os.Args[1:]...)
				cmd.Start()
				os.Exit(0)
			}
		}(msg)
	case "proxy_exec":
		go func(m core.Message) {
			fmt.Printf("[Proxy] %s -> %s: %s\n", m.ProxyServer, m.ProxyTarget, m.Cmd)
			os.Stdout.Sync()
			result := HandleProxyExec(a, &m)
			resp := core.Message{Type: "result", CmdID: m.CmdID, Result: result}
			a.WriteJSON(resp)
			os.Stdout.Sync()
		}(msg)
	case "proxy_list":
		go func(m core.Message) {
			targets := ListProxyTargets(a)
			resp := core.Message{Type: "result", CmdID: m.CmdID, Result: map[string]interface{}{
				"success": true,
				"stdout":  targets,
			}}
			a.WriteJSON(resp)
		}(msg)
	case "proxy_upload":
		go func(m core.Message) {
			fmt.Printf("[Proxy Upload] %s -> %s: %s\n", m.ProxyServer, m.ProxyTarget, m.Filename)
			os.Stdout.Sync()
			result := HandleProxyUpload(a, &m)
			resp := core.Message{Type: "file_result", TransferID: m.TransferID, Result: result}
			if errMsg, ok := result["error"].(string); ok && errMsg != "" {
				resp.Error = errMsg
			}
			a.WriteJSON(resp)
			os.Stdout.Sync()
		}(msg)
	case "proxy_download":
		go func(m core.Message) {
			fmt.Printf("[Proxy Download] %s <- %s: %s\n", m.ProxyServer, m.ProxyTarget, m.Filename)
			os.Stdout.Sync()
			result := HandleProxyDownload(a, &m)
			resp := core.Message{Type: "file_result", TransferID: m.TransferID, Result: result}
			if errMsg, ok := result["error"].(string); ok && errMsg != "" {
				resp.Error = errMsg
			}
			a.WriteJSON(resp)
			os.Stdout.Sync()
		}(msg)
	case "resource_response":
		// 资源响应，转发给等待的请求
		a.HandleResourceResponse(&msg)
	}
}
