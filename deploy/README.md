# 多层代理部署包

## 目录结构

```
deploy/
├── agent-A/          # 跳板机（有外网）
│   ├── agent.exe     # Windows 程序（需编译）
│   ├── agent         # Linux 程序（需编译）
│   ├── config.json   # 配置文件
│   ├── start.bat     # Windows 启动脚本
│   └── start.sh      # Linux 启动脚本
│
├── agent-B/          # 内网机器（无外网）
│   ├── agent.exe     # Windows 程序（需编译）
│   ├── agent         # Linux 程序（需编译）
│   ├── config.json   # 配置文件
│   ├── start.bat     # Windows 启动脚本
│   └── start.sh      # Linux 启动脚本
│
├── relay-internal/   # 内网 Relay 服务器
│   ├── relay.exe     # Windows 程序（需编译）
│   ├── relay         # Linux 程序（需编译）
│   ├── config.json   # 配置文件
│   ├── start.bat     # Windows 启动脚本
│   └── start.sh      # Linux 启动脚本
│
└── cli/              # 本地 CLI 客户端
    ├── cli.exe       # Windows 程序（需编译）
    ├── cli           # Linux 程序（需编译）
    └── config.json   # 配置文件
```

## 编译程序

在项目根目录执行：

```bash
# Windows 版本
GOOS=windows GOARCH=amd64 go build -o deploy/agent-A/agent.exe ./agent
GOOS=windows GOARCH=amd64 go build -o deploy/agent-B/agent.exe ./agent
GOOS=windows GOARCH=amd64 go build -o deploy/relay-internal/relay.exe ./relay
GOOS=windows GOARCH=amd64 go build -o deploy/cli/cli.exe ./cli

# Linux 版本
GOOS=linux GOARCH=amd64 go build -o deploy/agent-A/agent ./agent
GOOS=linux GOARCH=amd64 go build -o deploy/agent-B/agent ./agent
GOOS=linux GOARCH=amd64 go build -o deploy/relay-internal/relay ./relay
GOOS=linux GOARCH=amd64 go build -o deploy/cli/cli ./cli
```

## 部署前配置

### 1. 修改 agent-A/config.json

```json
{
  "server": "云端Relay地址",
  "key": "云端API密钥",
  "agent_id": "跳板机ID",
  "proxy_targets": {
    "internal": {
      "server": "http://内网Relay地址:8852",  ← 修改为实际内网Relay地址
      "key": "YOUR_PROXY_AGENT_KEY"
    }
  }
}
```

### 2. 修改 agent-B/config.json

```json
{
  "server": "http://内网Relay地址:8852",  ← 修改为实际内网Relay地址
  "key": "YOUR_PROXY_AGENT_KEY",
  "agent_id": "target-agent-B"
}
```

## 部署顺序

1. **内网 Relay** - 先启动内网中转服务
2. **Agent-B** - 连接内网 Relay
3. **Agent-A** - 连接云端 Relay，配置内网代理
4. **CLI** - 本地连接云端 Relay

## 启动命令

### Windows
```cmd
# 双击 start.bat 或命令行执行
start.bat
```

### Linux
```bash
chmod +x start.sh
./start.sh
```

## 验证部署

```bash
# 1. CLI 连接
./cli -config config.json

# 2. 查看在线 Agent
agents

# 3. 测试代理命令
proxy jump-agent-A http://内网Relay:8852 target-agent-B hostname

# 4. 设置默认代理
proxy-set jump-agent-A http://内网Relay:8852 target-agent-B

# 5. 直接执行命令（自动代理）
ls
pwd
```

## 网络要求

| 组件 | 网络要求 |
|------|----------|
| 云端 Relay | 公网仅开放 80/443；迁移完成后 8851 仅允许本机 Nginx 回环访问 |
| Agent-A | 能通过 HTTPS/443 访问云端 Relay，并能访问内网 Relay |
| 内网 Relay | 内网可访问，开放 8852 端口 |
| Agent-B | 能访问内网 Relay |
| CLI | 能通过 HTTPS/443 访问云端 Relay，并能访问 MinIO |

## 公网 Relay HTTPS

生产环境应通过 HTTPS/WSS 暴露云端 Relay，而不是让 Agent 和 CLI 直接连接
明文的 8851 端口。`nginx-relay/` 提供 `relay.svc.lanchihub.com` 的版本化
Nginx 站点、首次证书引导、验证和回滚脚本。部署步骤见
[`nginx-relay/README.md`](nginx-relay/README.md)。

从明文 Relay 迁移时必须逐台处理：先用不同 Agent ID 启动 HTTPS canary，
验证命令和退出码，再备份并原子更新正式配置，重启后至少观察两个 30 秒心跳
周期。离线 Agent 尚未迁移时可以临时保留 8851，但不得据此宣布切换完成。
最后一台 Agent 和所有 CLI 都改用 HTTPS 后，删除云安全组的公网 TCP 8851
规则，并再次验证 HTTPS 健康检查、WSS 命令通道和回滚入口。如果安全组仍有
覆盖 8851 的宽端口规则，使用 [`relay-firewall/`](relay-firewall/README.md)
在 Relay 主机上精确拒绝非回环 TCP 8851，而不是删除其他业务规则。
