# Remote Manager

远程命令管理系统，通过云端中转实现跨网络的远程命令执行和文件传输。

## 特性

- **安全通信** - WebSocket 加密传输，公钥认证机制
- **多 Agent 管理** - 分组、标签、批量命令执行
- **Web 管理界面** - 现代化深色主题 UI
- **监控指标** - Prometheus 格式指标输出
- **命令历史** - 完整的执行记录和审计日志
- **文件传输** - 双向文件上传/下载（通过预签名 URL，Agent 无需 MinIO 配置）
- **压缩解压** - 集成 7-Zip，支持多种压缩格式，兼容所有 Windows 版本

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
    ├── history/    # 历史记录
    ├── minio/      # MinIO 文件传输
    └── archive/    # 压缩解压工具（7-Zip）
```

## 快速开始

### 1. 编译

```bash
# 一键编译所有组件（输出到 build/ 目录）
.\build.bat          # Windows
./build.sh           # Linux

# 输出文件
build/agent.exe      # Windows Agent
build/cli.exe        # Windows CLI  
build/relay.exe      # Windows Relay
build/relay          # Linux Relay
```

### 2. 部署 Relay 服务器

```bash
cd build
./relay -listen-address 127.0.0.1 -port 8851 -key YOUR_API_KEY -config ../relay/config.json
```

本机开发时可访问 `http://localhost:8851`。生产环境必须配置明确的 API Key，
并通过 HTTPS/WSS 入口访问；不要直接暴露明文 8851。

### 3. 运行 Agent

```bash
# 首次运行（注册公钥）
./build/agent.exe -server https://relay.example.com -key YOUR_API_KEY

# 之后运行（自动使用公钥认证）
./build/agent.exe -server https://relay.example.com
```

### 4. 使用 CLI

```bash
# 首次运行（注册公钥）
./build/cli.exe -server https://relay.example.com -key YOUR_API_KEY

# 之后运行
./build/cli.exe -server https://relay.example.com
```

## 命令行参数

### Relay

| 参数 | 说明 | 默认值 |
|------|------|--------|
| `-listen-address` | 监听地址；Nginx 反代时使用 127.0.0.1 | 所有地址 |
| `-port` | 监听端口 | 8851 |
| `-key` | API Key | 必须通过配置、参数或环境变量提供 |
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

### Agent config.json 示例

```json
{
  "server": "https://relay.example.com",
  "key": "your-api-key",
  "tag": "生产环境"
}
```

> **注意**: Agent 使用机器唯一标识进行认证，无需配置 MinIO。文件传输通过 Relay 生成的预签名 URL 完成。

### CLI config.json 示例

```json
{
  "server": "https://relay.example.com",
  "key": "your-api-key",
  "minio": {
    "endpoint": "minio-server:9000",
    "access_key": "your-access-key",
    "secret_key": "your-secret-key",
    "bucket": "remote-manager",
    "use_ssl": false
  }
}
```

> **注意**: CLI 需要 MinIO 配置用于上传文件。

### Relay config.json 示例（含 TLS、认证和工具管理）

```json
{
  "listen_address": "127.0.0.1",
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
  },
  "minio": {
    "endpoint": "minio-server:9000",
    "access_key": "your-access-key",
    "secret_key": "your-secret-key",
    "bucket": "remote-manager",
    "use_ssl": false
  }
}
```

> **注意**: `minio` 配置用于 Web 界面的工具管理功能，工具配置文件需上传到 MinIO 的 `tools/tools.json`。

## 环境变量

| 变量 | 说明 |
|------|------|
| `RELAY_LISTEN_ADDRESS` | Relay 监听地址 |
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
- **工具管理** - 部署工具的安装和删除

启用认证后需要登录才能访问 Web UI。

## API 端点

| 路径 | 方法 | 说明 |
|------|------|------|
| `/api/login` | POST | 用户登录 |
| `/api/logout` | POST | 用户登出 |
| `/api/me` | GET | 获取当前用户 |
| `/api/agents` | GET | 获取 Agent 列表 |
| `/api/history` | GET | 获取命令历史 |
| `/api/tools` | GET | 获取可用工具列表 |
| `/api/tools/install` | POST | 安装工具到指定 Agent |
| `/api/tools/remove` | POST | 从指定 Agent 删除工具 |
| `/api/tools/status` | GET | 获取 Agent 已安装工具 |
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

### 压缩解压命令

| 命令 | 说明 |
|------|------|
| `extract <archive> [dest]` | 解压文件 |
| `extract <archive> [dest] --password=xxx` | 解压加密文件 |
| `compress <src> <dest>` | 压缩文件/目录（默认 zip 格式） |
| `compress <src> <dest> --format=7z` | 指定压缩格式 |
| `compress <src> <dest> --password=xxx` | 创建加密压缩包 |
| `compress <src> <dest> --level=9` | 指定压缩级别（0-9） |
| `7z --init` | 初始化解压工具（下载 7za.exe） |
| `7z --version` | 检查解压工具状态 |

**支持的压缩格式**: zip, 7z, tar, gzip, bzip2, xz

### 部署工具管理命令

| 命令 | 说明 |
|------|------|
| `tools` / `tools list` | 列出可用的部署工具 |
| `tools status` | 查看已安装工具状态 |
| `tools install <name>` | 安装工具（nginx/jdk/python/mysql/winsw） |
| `tools remove <name>` | 删除已安装的工具 |

**可用工具**: nginx, winsw, jdk, python, mysql

### 代理链路命令（多跳转发）

| 命令 | 说明 |
|------|------|
| `proxy <jump> <server> <target> <cmd>` | 通过跳板机代理执行命令 |
| `proxy-set <jump> <server> <target>` | 设置默认代理链路 |
| `proxy-clear` | 清除代理设置 |

## 代理链路功能

支持通过多跳代理访问内网服务器，适用于以下场景：

```
本机 CLI → 中转服务器 → A跳板机(有外网) → B内网服务器(无外网)
```

### 架构说明

```
┌─────────────┐      ┌─────────────┐      ┌─────────────┐      ┌─────────────┐
│  本机 CLI   │ ───> │  云端 Relay │ ───> │  A 跳板机   │ ───> │  B 内网机   │
│             │ WSS  │   (公网)    │ WSS  │   (Agent)   │  WS  │   (Agent)   │
└─────────────┘      └─────────────┘      └─────────────┘      └─────────────┘
                                                ↓
                                          内网 Relay 服务器
```

### 配置跳板机 Agent

在跳板机 A 的 `config.json` 中配置代理目标：

```json
{
  "server": "https://relay.svc.lanchihub.com",
  "proxy_targets": [
    {
      "id": "内网机B",
      "server": "http://内网relay:8851",
      "api_key": "内网relay的APIKey"
    }
  ]
}
```

### 使用方法

#### 方法1：单次代理命令

```bash
# 格式: proxy <跳板机ID> <目标服务器> <目标AgentID> <命令>
proxy agent-A http://192.168.1.100:8851 agent-B ls
proxy agent-A http://内网relay:8851 内网机B "dir C:\\"
```

#### 方法2：设置默认代理链路

```bash
# 设置代理链路后，所有命令自动通过代理执行
proxy-set agent-A http://192.168.1.100:8851 agent-B

# 之后的命令会自动通过代理执行
ls
cat /etc/hostname
pwd

# 清除代理设置，恢复直连模式
proxy-clear
```

### 工作流程

1. CLI 发送 `proxy_exec` 消息到云端 Relay
2. Relay 转发给跳板机 Agent A
3. Agent A 连接到内网 Relay 服务器
4. Agent A 将命令转发给目标 Agent B
5. 结果原路返回

### 代理文件传输

支持通过代理链上传/下载文件（最大 100MB）：

```bash
# 代理上传：本地文件 -> 跳板机 -> 内网机
proxy-upload jump-agent-A http://192.168.1.100:8851 agent-B local.txt /tmp/remote.txt

# 代理下载：内网机 -> 跳板机 -> 本地
proxy-download jump-agent-A http://192.168.1.100:8851 agent-B /tmp/remote.txt local.txt
```

**传输流程（上传）**：
1. CLI 上传文件到 MinIO，生成预签名 URL
2. 跳板机通过预签名 URL 下载
3. 跳板机通过内网转发到目标机

**传输流程（下载）**：
1. CLI 生成预签名上传 URL
2. 跳板机从目标机获取文件，通过预签名 URL 上传
3. CLI 从 MinIO 下载

## 压缩解压功能

集成 7-Zip 命令行工具 (7za.exe)，解决不同 Windows 版本的兼容性问题。

### 初始化

首次使用压缩解压功能时，需要初始化工具：

```bash
# 在 CLI 中执行
7z --init
```

这会通过 Relay 获取预签名 URL，下载 7za.exe 到 Agent 的 `tools/` 目录。

也可以手动将 7za.exe 放到 Agent 可执行文件所在目录的 `tools/` 子目录中。

### 使用示例

```bash
# 解压 zip 文件到当前目录
extract archive.zip

# 解压到指定目录
extract archive.zip D:\target\dir

# 解压加密的压缩包
extract secret.7z --password=mypassword

# 压缩目录为 zip
compress D:\mydir backup.zip

# 压缩为 7z 格式，最高压缩率
compress D:\mydir backup --format=7z --level=9

# 创建加密压缩包
compress D:\mydir secret.zip --password=mypassword
```

### 工具存储位置

- **路径**: `<Agent目录>/tools/7za.exe`
- **来源**: 通过 Relay 预签名 URL 自动下载，或手动放置
- **MinIO Key**: `tools/7za/7za.exe`

### 优势

- 兼容所有 Windows 版本（包括 XP）
- 支持多种压缩格式
- 无需系统安装 7-Zip
- 单文件便携版，约 1MB

## 安全说明

1. **API Key** - 首次连接时使用，用于注册公钥
2. **公钥认证** - 注册后自动使用公钥认证
3. **密钥生成** - 使用 `crypto/rand` 密码学安全随机数
4. **文件限制** - 单文件最大 500MB（通过 MinIO 传输）
5. **授权分离** - Agent 和 CLI 使用独立的密钥类型，互不通用

### 授权分离机制

Agent 和 CLI 的密钥分开管理，防止 Agent 被利用来执行 CLI 操作：

- **Agent 密钥** - 类型为 `agent`，只能用于 Agent 连接
- **CLI 密钥** - 类型为 `cli`，只能用于 CLI 连接

即使攻击者获取了 Agent 的密钥，也无法使用该密钥作为 CLI 连接服务器操作其他 Agent。

`trusted_keys.json` 示例：
```json
{
  "keys": [
    {"key": "abc123...", "name": "agent-001", "type": "agent", "ip": "192.168.1.100", "created_at": "2024-01-15 10:00:00"},
    {"key": "def456...", "name": "cli-local", "type": "cli", "ip": "10.0.0.50", "created_at": "2024-01-15 10:05:00"}
  ]
}
```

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
