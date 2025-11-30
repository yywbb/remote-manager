# Remote Manager

远程命令管理系统，通过云端中转实现本地电脑操作部署电脑。

## 架构

```
┌─────────────┐      ┌─────────────┐      ┌─────────────┐
│  本地电脑    │ WS   │   云服务器   │ WS   │  部署电脑   │
│   (cli)     │ ═══> │   (relay)   │ <═══ │   (agent)   │
└─────────────┘      └─────────────┘      └─────────────┘
```

## 目录结构

- `relay/` - 云端中转服务器
- `agent/` - 部署电脑 Agent
- `cli/` - 本地命令行客户端

## 使用

### 1. 云端部署 relay

```bash
cd relay
go run main.go
# 记下生成的 API Key
```

### 2. 部署电脑运行 agent

首次（注册公钥）:
```cmd
remote-agent.exe -key API_KEY
```

之后:
```cmd
remote-agent.exe
```

### 3. 本地运行 cli

首次（注册公钥）:
```cmd
remote-cli.exe -key API_KEY
```

之后:
```cmd
remote-cli.exe
```

## 配置文件

各组件都支持 `config.json` 配置文件，避免每次输入参数。

## 公钥认证

首次使用需要 API Key 注册公钥，之后自动使用公钥认证，无需再输入 Key。
