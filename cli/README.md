# Remote CLI

远程命令行客户端，通过中转服务器连接并控制远程 Agent 执行命令、传输文件。

## 功能特性

- **远程命令执行** - 在远程 Agent 上执行任意 Shell 命令
- **文件传输** - 双向文件上传/下载（最大 500MB，通过预签名 URL）
- **多 Agent 支持** - 连接多个 Agent，随时切换目标
- **交互式终端** - 类似 SSH 的交互体验
- **机器绑定** - 基于机器唯一标识认证，同一台电脑始终使用相同密钥

## 快速开始

### ⚠️ 重要：创建工作目录

**必须创建独立的工作目录来运行 CLI，避免在代码仓库中生成临时文件！**

```bash
# 创建工作目录
mkdir .workspace
cd .workspace

# 将 cli.exe 和 config.json 复制到工作目录
copy ..\cli\cli.exe .
copy ..\cli\config.json .
```

工作目录已添加到 `.gitignore`，不会纳入版本控制。

### 1. 配置

将 `remote-cli.exe` 和 `config.json` 放在同一目录下。

**config.json 示例：**

```json
{
  "server": "http://relay-server:8851",
  "key": "your-api-key",
  "target": "",
  "minio": {
    "endpoint": "minio-server:9000",
    "access_key": "your-access-key",
    "secret_key": "your-secret-key",
    "bucket": "remote-manager",
    "use_ssl": false
  }
}
```

| 字段 | 说明 | 必填 |
|------|------|------|
| `server` | Relay 服务器地址 | ✅ |
| `key` | API Key（首次注册用） | 首次需要 |
| `target` | 默认目标 Agent ID | 可选 |
| `minio` | MinIO 配置（文件传输用） | 文件传输需要 |

> **注意**: CLI 需要 MinIO 配置用于上传文件。Agent 无需 MinIO 配置，通过预签名 URL 完成传输。

### 2. 首次连接（注册公钥）

```bash
# 使用配置文件中的 key
./remote-cli.exe

# 或通过命令行指定
./remote-cli.exe -server http://115.190.85.224:8851 -key YOUR_API_KEY
```

首次连接成功后，机器标识会自动注册到服务器，后续连接无需再提供 API Key。

### 3. 后续连接

```bash
./remote-cli.exe
```

## 命令行参数

| 参数 | 说明 | 示例 |
|------|------|------|
| `-server` | 中转服务器地址 | `-server http://1.2.3.4:8851` |
| `-key` | API Key（首次注册） | `-key abc123...` |
| `-target` | 目标 Agent ID | `-target AGENT-ABC123` |
| `-config` | 配置文件路径 | `-config /path/to/config.json` |
| `-exec` | 执行单条命令后退出 | `-exec "ls -la"` |
| `-upload` | 上传文件后退出 | `-upload local.txt:remote.txt` |
| `-download` | 下载文件后退出 | `-download remote.txt:local.txt` |

## 使用模式

### 交互模式

默认启动交互式终端：

```bash
./remote-cli.exe
```

```
============================================================
  Remote CLI
  Server: http://115.190.85.224:8851
  Target: AGENT-ABC123
============================================================
  Type 'help' for commands
============================================================

[AGENT-ABC123]> ls
[AGENT-ABC123]> cat /etc/hostname
[AGENT-ABC123]> exit
```

### 单命令模式

执行一条命令后退出，适合脚本调用：

```bash
./remote-cli.exe -exec "hostname"
./remote-cli.exe -exec "cat /etc/os-release"
./remote-cli.exe -target AGENT-XYZ -exec "systemctl status nginx"
```

### 文件传输模式

```bash
# 上传文件
./remote-cli.exe -upload ./local-file.txt:/tmp/remote-file.txt

# 下载文件
./remote-cli.exe -download /var/log/app.log:./app.log
```

## 交互命令

### 远程操作

| 命令 | 说明 | 示例 |
|------|------|------|
| `ls [path]` | 列出远程目录 | `ls /var/log` |
| `cd <path>` | 切换远程目录 | `cd /home/user` |
| `cat <file>` | 查看文件内容 | `cat config.json` |
| `mkdir <path>` | 创建目录 | `mkdir /tmp/test` |
| `rm <path>` | 删除文件/目录 | `rm /tmp/test.txt` |
| `mv <old> <new>` | 移动/重命名 | `mv old.txt new.txt` |
| `upload <local> <remote>` | 上传文件 | `upload ./a.txt /tmp/a.txt` |
| `download <remote> <local>` | 下载文件 | `download /tmp/b.txt ./b.txt` |

### 本地操作

| 命令 | 说明 | 示例 |
|------|------|------|
| `lcd <path>` | 切换本地目录 | `lcd ~/Downloads` |
| `lls` | 列出本地目录 | `lls` |

### 会话管理

| 命令 | 说明 | 示例 |
|------|------|------|
| `agents` | 列出在线 Agent | `agents` |
| `target <id>` | 切换目标 Agent | `target AGENT-XYZ789` |
| `help` | 显示帮助 | `help` |
| `exit` / `quit` / `q` | 退出 | `exit` |

## 脚本集成示例

### Bash 脚本

```bash
#!/bin/bash
CLI="./remote-cli.exe"
TARGET="AGENT-PROD01"

# 执行命令并获取输出
output=$($CLI -target $TARGET -exec "df -h")
echo "$output"

# 上传配置文件
$CLI -target $TARGET -upload ./app.conf:/etc/app/app.conf

# 重启服务
$CLI -target $TARGET -exec "systemctl restart app"
```

### PowerShell 脚本

```powershell
$cli = ".\remote-cli.exe"
$target = "AGENT-PROD01"

# 执行命令
& $cli -target $target -exec "Get-Process | Select -First 5"

# 上传文件
& $cli -target $target -upload ".\config.json:/opt/app/config.json"
```

## 注意事项

1. **文件大小限制** - 单文件最大 500MB
2. **MinIO 配置** - CLI 需要 MinIO 配置用于文件上传，Agent 无需配置
3. **机器绑定** - 密钥基于机器唯一标识生成，更换电脑需重新注册
4. **超时设置** - 命令执行超时 60 秒，文件传输超时 120 秒
5. **网络要求** - 需要能访问 Relay 服务器的 WebSocket 端口和 MinIO 端口
6. **授权分离** - CLI 密钥类型为 `cli`，与 Agent 密钥独立，互不通用

## 故障排查

| 问题 | 可能原因 | 解决方案 |
|------|----------|----------|
| 连接失败 | 服务器地址错误 | 检查 `server` 配置 |
| 认证失败 | API Key 无效或已过期 | 确认 Key 正确，或联系管理员 |
| Agent 离线 | 目标 Agent 未连接 | 使用 `agents` 查看在线列表 |
| 命令超时 | 命令执行时间过长 | 拆分命令或检查远程状态 |

## 文件说明

| 文件 | 说明 |
|------|------|
| `remote-cli.exe` | CLI 主程序 |
| `config.json` | 配置文件 |
