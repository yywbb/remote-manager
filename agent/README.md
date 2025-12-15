# Remote Agent (Go)

远程命令代理，运行在部署电脑上，通过云服务器中转接收并执行命令。

## 构建

```bash
# 需要安装 Go 1.21+
build.bat
```

## 使用

```bash
# 基本用法
remote-agent.exe -server http://115.190.85.224:8831 -key YOUR_API_KEY

# 指定 Agent ID
remote-agent.exe -server http://115.190.85.224:8831 -key YOUR_API_KEY -id deploy-server

# 使用客户端公钥
remote-agent.exe -server http://115.190.85.224:8831 -client-key YOUR_CLIENT_KEY
```

## 参数

| 参数 | 说明 | 默认值 |
|------|------|--------|
| `-server` | 云服务器地址 | http://localhost:8800 |
| `-key` | API Key | 空 |
| `-client-key` | 客户端公钥 | 空 |
| `-id` | Agent ID | 主机名 |
| `-interval` | 轮询间隔 | 1s |

## 架构

```
本地电脑 ──> 云服务器 ──> 部署电脑
            (中转)      (运行 Agent)
```

## 安全说明

- Agent 首次使用 API Key 连接时会自动注册密钥，类型为 `agent`
- 注册后无需再提供 API Key，自动使用公钥认证
- Agent 密钥只能用于 Agent 连接，无法作为 CLI 使用
- 密钥基于机器唯一标识生成，同一台电脑始终使用相同密钥
