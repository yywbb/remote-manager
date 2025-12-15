# Remote Manager 跨平台命令手册

本文档列出了 Remote Manager 支持的所有内置命令。这些命令在 Windows/Linux/Mac 上均可使用，无需关心系统差异。

## 使用方式

```bash
# 通过 CLI 远程执行
.\cli.exe -exec "<命令>"

# Agent 交互模式中直接输入命令
```

---

## 文件操作命令

### cp / copy - 复制文件或目录

```bash
cp [-r] [-f] <源路径> <目标路径>
copy [-r] [-f] <源路径> <目标路径>
```

**参数：**
- `-r` / `-R` - 递归复制目录
- `-f` - 强制覆盖已存在的文件

**示例：**
```bash
# 复制单个文件
cp file.txt backup/

# 复制文件并强制覆盖
cp -f app.jar D:\server\lib\

# 递归复制整个目录
cp -r myproject/ backup/myproject/

# 递归复制并强制覆盖
cp -rf src/ dest/
```

---

### mv / move / ren / rename - 移动或重命名

```bash
mv [-f] <源路径> <目标路径>
move [-f] <源路径> <目标路径>
ren <源路径> <目标路径>
rename <源路径> <目标路径>
```

**参数：**
- `-f` - 强制覆盖已存在的文件

**示例：**
```bash
# 重命名文件
mv old.txt new.txt

# 移动文件到目录
mv app.jar D:\server\lib\

# 强制覆盖移动
mv -f update.jar D:\server\lib\app.jar

# 移动目录
mv mydir/ /backup/
```

---

### rm / del - 删除文件或目录

```bash
rm [-r] [-f] <路径>...
del [-r] [-f] <路径>...
```

**参数：**
- `-r` / `-R` - 递归删除目录及其内容
- `-f` - 强制删除，忽略不存在的文件

**示例：**
```bash
# 删除文件
rm file.txt

# 删除多个文件
rm file1.txt file2.txt

# 递归删除目录
rm -r mydir/

# 强制递归删除
rm -rf temp/
```

---

### rmdir / rd - 删除空目录

```bash
rmdir <目录路径>
rd <目录路径>
```

**示例：**
```bash
rmdir empty_folder/
```

---

### mkdir - 创建目录

```bash
mkdir [-p] <目录路径>...
```

**参数：**
- `-p` - 递归创建父目录

**示例：**
```bash
# 创建单个目录
mkdir newdir

# 递归创建多级目录
mkdir -p path/to/deep/dir
```

---

### touch - 创建空文件或更新时间戳

```bash
touch <文件路径>...
```

**示例：**
```bash
# 创建空文件
touch newfile.txt

# 更新文件时间戳
touch existing.txt
```

---

## 文件查看命令

### cat / type - 查看文件内容

```bash
cat <文件路径>...
type <文件路径>...
```

**示例：**
```bash
cat config.json
cat file1.txt file2.txt
```

---

### head - 查看文件头部

```bash
head [-n 行数] <文件路径>
```

**参数：**
- `-n <行数>` - 显示前 N 行（默认 10 行）

**示例：**
```bash
head log.txt
head -n 20 log.txt
```

---

### tail - 查看文件尾部

```bash
tail [-n 行数] <文件路径>
```

**参数：**
- `-n <行数>` - 显示后 N 行（默认 10 行）

**示例：**
```bash
tail log.txt
tail -n 50 error.log
```

---

## 目录浏览命令

### ls / dir / ll - 列出目录内容

```bash
ls [-l] [-a] [目录路径]
dir [-l] [-a] [目录路径]
ll [-a] [目录路径]
```

**参数：**
- `-l` - 详细格式（显示大小、时间等）
- `-a` - 显示隐藏文件（以 `.` 开头的文件）

**示例：**
```bash
# 简单列表
ls

# 详细列表
ls -l
ll

# 显示隐藏文件
ls -a
ls -la

# 指定目录
ls -l /var/log/
```

---

### pwd - 显示当前目录

```bash
pwd
```

---

### cd - 切换目录

```bash
cd <目录路径>
```

**示例：**
```bash
cd /var/log
cd ..
cd D:\projects
```

---

## 文件信息命令

### stat / file - 显示文件详细信息

```bash
stat <文件路径>
file <文件路径>
```

**示例：**
```bash
stat app.jar
```

**输出：**
```
  File: D:\server\app.jar
  Size: 52428800 bytes
  Type: regular file
  Mode: -rw-r--r--
Modify: 2024-01-15 10:30:45
```

---

### wc - 统计文件

```bash
wc [-l] [-w] [-c] <文件路径>
```

**参数：**
- `-l` - 统计行数
- `-w` - 统计单词数
- `-c` - 统计字节数

**示例：**
```bash
wc file.txt        # 显示全部统计
wc -l file.txt     # 只显示行数
```

---

## 系统信息命令

### whoami - 显示当前用户

```bash
whoami
```

---

### hostname - 显示主机名

```bash
hostname
```

---

### uname - 显示系统信息

```bash
uname [-a]
```

**参数：**
- `-a` - 显示详细信息（系统、架构、Go版本）

---

### env - 显示环境变量

```bash
env [变量名]
```

**示例：**
```bash
env              # 显示所有环境变量
env PATH         # 显示指定变量
```

---

## 磁盘命令

### df - 显示磁盘空间

```bash
df
```

---

### du - 显示目录大小

```bash
du [目录路径]
```

**示例：**
```bash
du              # 当前目录大小
du /var/log     # 指定目录大小
```

---

## 压缩解压命令

### extract - 解压文件

```bash
extract <压缩包> [目标目录] [--password=密码]
```

**示例：**
```bash
# 解压到当前目录
extract archive.zip

# 解压到指定目录
extract archive.zip D:\target

# 解压加密文件
extract secret.7z --password=123456
```

---

### compress - 压缩文件

```bash
compress <源路径> <目标文件> [--format=格式] [--level=级别] [--password=密码]
```

**参数：**
- `--format` - 压缩格式：zip, 7z, tar, gzip, bzip2, xz（默认 zip）
- `--level` - 压缩级别：0-9（0=存储，9=最高压缩，默认 5）
- `--password` - 设置密码

**示例：**
```bash
# 压缩为 zip
compress mydir backup.zip

# 压缩为 7z 格式
compress mydir backup --format=7z

# 最高压缩率
compress mydir backup.zip --level=9

# 加密压缩
compress mydir secret.zip --password=123456
```

---

### 7z --init - 初始化压缩工具

```bash
7z --init
```

首次使用压缩功能前需要执行此命令，通过 Relay 获取预签名 URL 下载 7za.exe。

---

### 7z --version - 检查压缩工具状态

```bash
7z --version
```

---

## 部署工具管理命令

管理常用的部署工具（nginx、winsw、jdk、python、mysql 等），从 MinIO 下载安装到 Agent。

### tools / tools list - 列出可用工具

```bash
tools
tools list
```

显示所有可用的部署工具及其安装状态。

---

### tools status - 查看已安装工具

```bash
tools status
```

显示已安装工具的详细信息（版本、路径、安装时间）。

---

### tools install - 安装工具

```bash
tools install <工具名>
```

**示例：**
```bash
tools install nginx    # 安装 nginx
tools install jdk      # 安装 JDK
tools install winsw    # 安装 WinSW
```

**注意：** 安装压缩包类型的工具需要先初始化 7za.exe（`7z --init`）。

---

### tools remove - 删除已安装工具

```bash
tools remove <工具名>
```

**示例：**
```bash
tools remove nginx
```

---

### 可用工具列表

| 工具名 | 类型 | 描述 |
|--------|------|------|
| `nginx` | 压缩包 | Web服务器/反向代理 |
| `winsw` | 可执行文件 | Windows服务包装器 |
| `jdk` | 压缩包 | Java开发环境 |
| `python` | 压缩包 | Python嵌入式版本 |
| `mysql` | 压缩包 | MySQL数据库 |

---

## 其他命令

### echo - 输出文本

```bash
echo <文本内容>
```

**示例：**
```bash
echo Hello World
```

---

## 命令对照表

| 跨平台命令 | Windows 等价 | Linux 等价 |
|-----------|-------------|-----------|
| `cp -f src dst` | `Copy-Item -Force` | `cp -f` |
| `cp -rf src dst` | `Copy-Item -Recurse -Force` | `cp -rf` |
| `mv -f src dst` | `Move-Item -Force` | `mv -f` |
| `rm -rf path` | `Remove-Item -Recurse -Force` | `rm -rf` |
| `mkdir -p path` | `New-Item -ItemType Directory -Force` | `mkdir -p` |
| `cat file` | `Get-Content` / `type` | `cat` |
| `ls -la` | `Get-ChildItem -Force` | `ls -la` |

---

## 注意事项

1. **路径分隔符**：Windows 和 Linux 的路径分隔符都支持，建议使用 `/`
2. **默认行为**：不带 `-f` 参数时，覆盖已存在文件会提示错误
3. **权限问题**：在 Windows 上运行时，某些操作可能需要管理员权限
4. **编码问题**：命令输出自动处理 GBK/UTF-8 编码转换

---

## 快速参考

```bash
# 常用文件操作
cp -f source.jar dest/           # 复制并覆盖
cp -rf srcdir/ destdir/          # 递归复制目录
mv -f old.jar new.jar            # 移动/重命名
rm -rf tempdir/                  # 删除目录

# 查看文件
cat config.json                  # 查看内容
head -n 20 log.txt               # 查看前20行
tail -n 50 error.log             # 查看后50行

# 目录操作
ls -la                           # 详细列表
mkdir -p path/to/dir             # 创建多级目录

# 压缩解压
extract archive.zip dest/        # 解压
compress srcdir backup.zip       # 压缩
```
