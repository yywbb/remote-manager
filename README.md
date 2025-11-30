# Remote Manager

远程命令管理系统，通过云端中转实现跨网络的远程命令执行和文件传输。

## 特性

- **安全通信** - WebSocket 加密传输，公钥认证机制
- **多 Agent 管理** - 分组、标签、批量命令执行
- **Web 管理界面** - 现代化深色主题 UI
- **监控指标** - Prometheus 格式指标输出
- **命令历史** - 完整的执行记录和审计日志
- **文件传输** - 双向文件上传/下载

## 架构

```
┌─────────────┐      ┌─────────────┐      ┌─────────────┐
│  本地电脑    │ WS   │   云服务器   │ WS   │  部署电脑   │
│   (cli)     │ ═══> │   (relay)   │ <═══ │   (agent)   │
│  Web UI     │      │  Web UI     │      │             │
└─────────────┘      └─────────────┘      └─────────────┘
```

## 目录结构

```
remote-manager/
├── relay/          # 云端中转服务器
│   ├── main.go
│   └── web/        # Web 管理界面
├── agent/          # 部署电脑 Agent
├── cli/            # 命令行客户端
└── pkg/            # 公共包
    ├── protocol/   # 通信协议
    ├── crypto/     # 密钥生成
    ├── config/     # 配置管理
    ├── logger/     # 结构化日志
    ├── metrics/    # 监控指标
    ├── agent/      # Agent 管理
    └── history/    # 历史记录
```

## 快速开始

### 1. 编译

```bash
# 编译所有组件
cd relay && go build -o relay-server.exe .
cd ../agent && go build -o remote-agent.exe .
cd ../cli && go build -o remote-cli.exe .
```

### 2. 部署 Relay 服务器

```bash
cd relay
./relay-server.exe -port 8851
# 首次运行会生成 API Key，请保存
```

访问 `http://localhost:8851` 打开 Web 管理界面。

### 3. 运行 Agent

```bash
# 首次运行（注册公钥）
./remote-agent.exe -server http://relay-server:8851 -key YOUR_API_KEY

# 之后运行（自动使用公钥认证）
./remote-agent.exe -server http://relay-server:8851
```

### 4. 使用 CLI

```bash
# 首次运行（注册公钥）
./remote-cli.exe -server http://relay-server:8851 -key YOUR_API_KEY

# 之后运行
./remote-cli.exe -server http://relay-server:8851
```

## 命令行参数

### Relay

| 参数 | 说明 | 默认值 |
|------|------|--------|
| `-port` | 监听端口 | 8851 |
| `-key` | API Key | 自动生成 |
| `-keys` | 受信任公钥文件 | trusted_keys.json |
| `-config` | 配置文件 | config.json |
| `-log` | 日志文件 | - |
| `-json-log` | JSON 日志格式 | false |
| `-tls` | 启用 TLS/HTTPS | false |
| `-tls-cert` | TLS 证书文件 | - |
| `-tls-key` | TLS 私钥文件 | - |
| `-auth` | 启用 Web UI 认证 | false |

### Agent

| 参数 | 说明 | 默认值 |
|------|------|--------|
| `-server` | Relay 服务器地址 | http://localhost:8851 |
| `-key` | API Key（首次注册） | - |
| `-id` | Agent ID | 自动生成 |
| `-reconnect` | 重连间隔（秒） | 5 |

### CLI

| 参数 | 说明 | 默认值 |
|------|------|--------|
| `-server` | Relay 服务器地址 | http://localhost:8851 |
| `-key` | API Key（首次注册） | - |
| `-target` | 目标 Agent ID | default |
| `-exec` | 执行命令后退出 | - |
| `-upload` | 上传文件 (local:remote) | - |
| `-download` | 下载文件 (remote:local) | - |

## 配置文件

### Agent/CLI config.json 示例

```json
{
  "server": "http://relay-server:8851",
  "key": "your-api-key"
}
```

> **注意**: Agent 和 CLI 使用机器唯一标识进行认证，无需配置 keyfile。同一台电脑始终使用相同密钥。

### Relay config.json 示例（含 TLS 和认证）

```json
{
  "port": 8851,
  "key": "your-api-key",
  "keys_file": "trusted_keys.json",
  "tls": {
    "enabled": true,
    "cert_file": "server.crt",
    "key_file": "server.key"
  },
  "auth": {
    "enabled": true,
    "users_file": "users.json",
    "session_ttl_hours": 24
  }
}
```

## 环境变量

| 变量 | 说明 |
|------|------|
| `RELAY_PORT` | Relay 端口 |
| `RELAY_API_KEY` | Relay API Key |
| `RELAY_TLS_ENABLED` | 启用 TLS (true/1) |
| `RELAY_TLS_CERT` | TLS 证书文件路径 |
| `RELAY_TLS_KEY` | TLS 私钥文件路径 |
| `AGENT_SERVER` | Agent 服务器地址 |
| `AGENT_API_KEY` | Agent API Key |
| `CLI_SERVER` | CLI 服务器地址 |

## TLS/HTTPS 配置

### 生成自签名证书（测试用）

```bash
openssl req -x509 -newkey rsa:4096 -keyout server.key -out server.crt -days 365 -nodes
```

### 启动 HTTPS 服务

```bash
# 命令行方式
./relay-server.exe -tls -tls-cert server.crt -tls-key server.key

# 或通过配置文件
./relay-server.exe -config config.json

# 或通过环境变量
RELAY_TLS_ENABLED=true RELAY_TLS_CERT=server.crt RELAY_TLS_KEY=server.key ./relay-server.exe
```

### Agent/CLI 连接 HTTPS

```bash
# Agent 使用 https:// 地址
./remote-agent.exe -server https://relay-server:8851

# CLI 使用 https:// 地址
./remote-cli.exe -server https://relay-server:8851
```

## 用户认证

### 启用认证

```bash
# 命令行方式
./relay-server.exe -auth

# 配置文件方式
# 在 config.json 中设置 auth.enabled = true
```

### 默认账号

首次启用认证时会自动创建管理员账号：
- **用户名**: admin
- **密码**: admin123

**请在首次登录后修改默认密码！**

### 用户数据

用户信息存储在 `users.json` 文件中，密码使用 SHA256 哈希存储。

## Web 管理界面

访问 Relay 服务器地址即可使用 Web UI：

- **仪表盘** - Agent 列表、在线状态、分组标签
- **命令执行** - 单目标/批量执行、实时输出
- **历史记录** - 命令历史查看、搜索
- **监控指标** - 连接统计、命令统计

启用认证后需要登录才能访问 Web UI。

## API 端点

| 路径 | 方法 | 说明 |
|------|------|------|
| `/api/login` | POST | 用户登录 |
| `/api/logout` | POST | 用户登出 |
| `/api/me` | GET | 获取当前用户 |
| `/api/agents` | GET | 获取 Agent 列表 |
| `/api/history` | GET | 获取命令历史 |
| `/metrics` | GET | Prometheus 指标 |
| `/health` | GET | 健康检查 |
| `/ws/agent` | WS | Agent 连接 |
| `/ws/client` | WS | 客户端连接 |

## CLI 交互命令

| 命令 | 说明 |
|------|------|
| `ls` / `dir` | 列出目录 |
| `cd <path>` | 切换目录 |
| `cat <file>` | 查看文件 |
| `upload <local> <remote>` | 上传文件 |
| `download <remote> <local>` | 下载文件 |
| `agents` | 列出在线 Agent |
| `target <id>` | 切换目标 Agent |
| `help` | 显示帮助 |
| `exit` | 退出 |

## 安全说明

1. **API Key** - 首次连接时使用，用于注册公钥
2. **公钥认证** - 注册后自动使用公钥认证
3. **密钥生成** - 使用 `crypto/rand` 密码学安全随机数
4. **文件限制** - 单文件最大 100MB

## 数据文件

| 文件 | 说明 |
|------|------|
| `trusted_keys.json` | 受信任的公钥列表 |
| `agents.json` | Agent 信息持久化 |
| `command_history.json` | 命令历史 |
| `audit_log.json` | 审计日志 |
| `.agent_id` | Agent ID 文件（自动生成） |

## License

MIT
