# 多层代理操作手册

## 架构概述

```
┌─────────┐     ┌─────────────┐     ┌─────────────┐     ┌─────────────┐     ┌─────────────┐
│  本地   │     │   云端      │     │   跳板机    │     │   内网      │     │   内网      │
│  CLI    │────▶│   Relay     │────▶│   Agent-A   │────▶│   Relay     │────▶│   Agent-B   │
│         │     │  (公网)     │     │  (有外网)   │     │  (内网)     │     │  (无外网)   │
└─────────┘     └─────────────┘     └─────────────┘     └─────────────┘     └─────────────┘
```

**适用场景**：通过有外网的跳板机访问没有外网的内网服务器。

---

## 所需文件

### 1. 云端 Relay 服务器

| 文件 | 说明 |
|------|------|
| `relay-server` | Relay 服务端程序 |
| `relay-config.json` | 配置文件 |

### 2. 跳板机 (Agent-A)

| 文件 | 说明 |
|------|------|
| `agent.exe` / `agent` | Agent 程序 |
| `config.json` | 配置文件（含代理目标） |

### 3. 内网 Relay 服务器

| 文件 | 说明 |
|------|------|
| `relay-server` | Relay 服务端程序 |
| `relay-config.json` | 配置文件 |

### 4. 内网机器 (Agent-B)

| 文件 | 说明 |
|------|------|
| `agent.exe` / `agent` | Agent 程序 |
| `config.json` | 配置文件 |

### 5. 本地 CLI

| 文件 | 说明 |
|------|------|
| `cli.exe` / `cli` | CLI 客户端程序 |
| `config.json` | 配置文件 |

---

## 配置文件示例

### 云端 Relay (`relay-config.json`)

```json
{
  "port": 8851,
  "api_key": "your-cloud-api-key-here",
  "log_level": "info"
}
```

### 跳板机 Agent-A (`config.json`)

```json
{
  "server": "http://云端Relay地址:8851",
  "key": "your-cloud-api-key-here",
  "agent_id": "jump-agent-A",
  "minio": {
    "endpoint": "minio地址:9000",
    "access_key": "your-access-key",
    "secret_key": "your-secret-key",
    "bucket": "remote-manager",
    "use_ssl": false
  },
  "proxy_targets": {
    "internal": {
      "server": "http://内网Relay地址:8852",
      "key": "internal-api-key"
    }
  }
}
```

### 内网 Relay (`relay-config.json`)

```json
{
  "port": 8852,
  "api_key": "internal-api-key",
  "log_level": "info"
}
```

### 内网 Agent-B (`config.json`)

```json
{
  "server": "http://内网Relay地址:8852",
  "key": "internal-api-key",
  "agent_id": "target-agent-B"
}
```

### 本地 CLI (`config.json`)

```json
{
  "server": "http://云端Relay地址:8851",
  "key": "your-cloud-api-key-here",
  "target": "jump-agent-A",
  "minio": {
    "endpoint": "minio地址:9000",
    "access_key": "your-access-key",
    "secret_key": "your-secret-key",
    "bucket": "remote-manager",
    "use_ssl": false
  }
}
```

---

## 部署步骤

### 第一步：部署云端 Relay

```bash
# 1. 上传文件
scp relay-server relay-config.json user@云端服务器:/opt/remote-manager/

# 2. 启动服务
ssh user@云端服务器
cd /opt/remote-manager
./relay-server -config relay-config.json

# 或使用 systemd 服务
sudo systemctl start remote-manager
```

### 第二步：部署内网 Relay

```bash
# 在内网服务器上
./relay-server -port 8852 -key internal-api-key
```

### 第三步：部署 Agent-B（内网机器）

```bash
# 在内网机器上
./agent -config config.json
```

### 第四步：部署 Agent-A（跳板机）

```bash
# 在跳板机上
./agent -config config.json
```

### 第五步：本地 CLI 连接

```bash
./cli -config config.json
```

---

## 使用方法

### 1. 代理命令执行

```bash
# 单次代理执行
proxy <跳板机ID> <内网Relay地址> <目标AgentID> <命令>

# 示例
proxy jump-agent-A http://192.168.1.100:8852 target-agent-B hostname
proxy jump-agent-A http://192.168.1.100:8852 target-agent-B ls -la
```

### 2. 设置默认代理链

```bash
# 设置后，所有命令自动走代理
proxy-set jump-agent-A http://192.168.1.100:8852 target-agent-B

# 之后直接输入命令即可
ls
pwd
cat /etc/hostname

# 清除代理设置
proxy-clear
```

### 3. 代理文件传输

```bash
# 代理上传（最大 100MB）
proxy-upload <跳板机ID> <内网Relay地址> <目标AgentID> <本地文件> <远程路径>

# 示例
proxy-upload jump-agent-A http://192.168.1.100:8852 target-agent-B ./app.tar.gz /opt/app.tar.gz

# 代理下载
proxy-download <跳板机ID> <内网Relay地址> <目标AgentID> <远程文件> <本地路径>

# 示例
proxy-download jump-agent-A http://192.168.1.100:8852 target-agent-B /var/log/app.log ./app.log
```

---

## 跨平台命令

以下命令在 Windows 和 Linux 上通用：

| 命令 | 说明 |
|------|------|
| `ls` / `ll` | 目录列表 |
| `pwd` | 当前目录 |
| `cd <path>` | 切换目录 |
| `cat <file>` | 查看文件 |
| `mkdir [-p] <path>` | 创建目录 |
| `rm [-rf] <path>` | 删除文件/目录 |
| `cp <src> <dst>` | 复制文件 |
| `mv <src> <dst>` | 移动/重命名 |
| `touch <file>` | 创建空文件 |
| `head [-n N] <file>` | 查看文件头部 |
| `tail [-n N] <file>` | 查看文件尾部 |
| `wc [-lwc] <file>` | 统计文件 |
| `stat <path>` | 文件信息 |
| `whoami` | 当前用户 |
| `hostname` | 主机名 |
| `uname [-a]` | 系统信息 |
| `env [VAR]` | 环境变量 |

---

## 故障排查

### 1. 检查连接状态

```bash
# 在 CLI 中查看在线 Agent
agents
```

### 2. 检查跳板机日志

跳板机 Agent 会显示代理请求日志：
```
[Proxy] http://192.168.1.100:8852 -> target-agent-B: hostname
```

### 3. 常见问题

| 问题 | 原因 | 解决方案 |
|------|------|----------|
| `Agent not connected` | 目标 Agent 未上线 | 检查 Agent 进程和网络 |
| `Proxy execution timeout` | 内网连接超时 | 检查内网 Relay 和 Agent |
| `File too large` | 文件超过 100MB | 分割文件或使用其他方式 |
| `MinIO upload failed` | MinIO 配置错误 | 检查 MinIO 连接和凭证 |

### 4. 网络要求

- 云端 Relay：需要公网 IP，开放配置端口
- 跳板机：需要能访问云端 Relay 和内网 Relay
- 内网 Relay：只需内网可访问
- 内网机器：只需能访问内网 Relay

---

## 安全建议

1. **API Key**：使用强随机密钥，定期更换
2. **TLS**：生产环境建议配置 HTTPS
3. **防火墙**：仅开放必要端口
4. **审计**：启用命令审计日志
5. **MinIO**：使用独立的访问凭证

---

## 快速测试

```bash
# 1. 连接 CLI
./cli -config config.json

# 2. 检查 Agent 在线
agents

# 3. 测试代理命令
proxy jump-agent-A http://内网Relay:8852 target-agent-B hostname

# 4. 测试代理文件
echo "test" > test.txt
proxy-upload jump-agent-A http://内网Relay:8852 target-agent-B test.txt /tmp/test.txt
proxy jump-agent-A http://内网Relay:8852 target-agent-B cat /tmp/test.txt
```
