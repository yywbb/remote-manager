# Remote Agent (Go)

远程命令代理，运行在部署电脑上，通过云服务器中转接收并执行命令。

## 特性

- **轻量级** - 单二进制文件，无外部依赖
- **无需 MinIO 配置** - 文件传输通过预签名 URL 完成
- **自动重连** - 断线后自动重连
- **跨平台命令** - 内置跨平台文件操作命令
- **压缩解压** - 集成 7-Zip 支持

## 构建

```bash
# 在项目根目录执行一键编译
.\build.bat          # Windows
./build.sh           # Linux

# 输出: build/agent.exe
```

## 使用

```bash
# 基本用法
agent.exe -server https://relay.example.com -key YOUR_API_KEY

# 指定 Agent ID
agent.exe -server https://relay.example.com -key YOUR_API_KEY -id deploy-server
```

## 配置文件

**config.json 示例：**

```json
{
  "server": "https://relay.example.com",
  "key": "your-api-key",
  "agent_id": "my-agent"
}
```

| 字段 | 说明 | 必填 |
|------|------|------|
| `server` | Relay 服务器地址 | ✅ |
| `key` | API Key（首次注册用） | 首次需要 |
| `agent_id` | Agent ID | 可选 |
| `proxy_targets` | 代理目标配置 | 可选 |

> **注意**: Agent 无需 MinIO 配置。文件传输和工具下载通过 Relay 生成的预签名 URL 完成。
> 生产环境必须使用 `https://`（Agent 会转换为 WSS）；明文 HTTP 仅限本机或隔离测试网络。

## 命令行参数

| 参数 | 说明 | 默认值 |
|------|------|--------|
| `-server` | Relay 服务器地址 | http://localhost:8851 |
| `-key` | API Key（首次注册） | - |
| `-id` | Agent ID | 主机名 |
| `-reconnect` | 重连间隔（秒） | 5 |
| `-config` | 配置文件路径 | config.json |

## 架构

```
本地 CLI ──> 云端 Relay ──> 部署电脑
              (中转)       (运行 Agent)
```

## 文件传输

Agent 通过预签名 URL 进行文件传输，无需直接访问 MinIO：

1. **下载**：CLI 上传文件到 MinIO，生成预签名 URL 发送给 Agent
2. **上传**：CLI 生成预签名上传 URL，Agent 直接通过 HTTP PUT 上传
3. **工具下载**：Agent 向 Relay 请求预签名 URL，直接 HTTP 下载

## 安全说明

- Agent 首次使用 API Key 连接时会自动注册密钥，类型为 `agent`
- 注册后无需再提供 API Key，自动使用公钥认证
- Agent 密钥只能用于 Agent 连接，无法作为 CLI 使用
- 密钥基于机器唯一标识生成，同一台电脑始终使用相同密钥
