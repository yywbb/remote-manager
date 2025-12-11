// Package command 提供跨平台命令处理
// 统一命令接口，自动适配 Windows/Linux
package command

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

// FileInfo 文件信息（统一格式）
type FileInfo struct {
	Name    string    `json:"name"`
	Size    int64     `json:"size"`
	IsDir   bool      `json:"is_dir"`
	ModTime time.Time `json:"mod_time"`
	Mode    string    `json:"mode"`
}

// Result 命令执行结果
type Result struct {
	Success    bool   `json:"success"`
	Stdout     string `json:"stdout"`
	Stderr     string `json:"stderr"`
	ReturnCode int    `json:"returncode"`
}

// Handler 命令处理器接口
type Handler struct {
	cwd string
}

// NewHandler 创建命令处理器
func NewHandler(cwd string) *Handler {
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	return &Handler{cwd: cwd}
}

// SetCwd 设置当前工作目录
func (h *Handler) SetCwd(cwd string) {
	h.cwd = cwd
}

// GetCwd 获取当前工作目录
func (h *Handler) GetCwd() string {
	return h.cwd
}

// ResolvePath 解析路径（相对路径转绝对路径）
func (h *Handler) ResolvePath(path string) string {
	if path == "" {
		return h.cwd
	}
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Clean(filepath.Join(h.cwd, path))
}

// IsBuiltinCommand 检查是否为内置命令
func IsBuiltinCommand(cmd string) bool {
	cmdLower := strings.ToLower(strings.TrimSpace(cmd))
	builtins := []string{
		"ls", "dir", "ll",
		"pwd",
		"cat", "type",
		"mkdir",
		"rm", "del", "rmdir", "rd",
		"cp", "copy",
		"mv", "move", "ren", "rename",
		"touch",
		"head", "tail",
		"wc",
		"file",
		"stat",
		"df",
		"du",
		"whoami",
		"hostname",
		"uname",
		"env",
		"echo",
	}

	for _, b := range builtins {
		if cmdLower == b || strings.HasPrefix(cmdLower, b+" ") {
			return true
		}
	}
	return false
}

// Execute 执行内置命令
func (h *Handler) Execute(cmd string) *Result {
	parts := strings.Fields(cmd)
	if len(parts) == 0 {
		return &Result{Stderr: "Empty command", ReturnCode: 1}
	}

	cmdName := strings.ToLower(parts[0])
	args := parts[1:]

	switch cmdName {
	// 目录列表
	case "ls", "dir", "ll":
		return h.listDir(args, cmdName == "ll")

	// 当前目录
	case "pwd":
		return &Result{Success: true, Stdout: h.cwd + "\n", ReturnCode: 0}

	// 查看文件
	case "cat", "type":
		return h.catFile(args)

	// 创建目录
	case "mkdir":
		return h.makeDir(args)

	// 删除文件/目录
	case "rm", "del":
		return h.removeFile(args)
	case "rmdir", "rd":
		return h.removeDir(args)

	// 复制文件
	case "cp", "copy":
		return h.copyFile(args)

	// 移动/重命名
	case "mv", "move", "ren", "rename":
		return h.moveFile(args)

	// 创建空文件
	case "touch":
		return h.touchFile(args)

	// 查看文件头部/尾部
	case "head":
		return h.headFile(args)
	case "tail":
		return h.tailFile(args)

	// 统计
	case "wc":
		return h.wordCount(args)

	// 文件信息
	case "file", "stat":
		return h.fileStat(args)

	// 磁盘空间
	case "df":
		return h.diskFree()
	case "du":
		return h.diskUsage(args)

	// 系统信息
	case "whoami":
		return h.whoami()
	case "hostname":
		return h.hostname()
	case "uname":
		return h.uname(args)
	case "env":
		return h.env(args)

	// Echo
	case "echo":
		return &Result{Success: true, Stdout: strings.Join(args, " ") + "\n", ReturnCode: 0}

	default:
		return &Result{Stderr: fmt.Sprintf("Unknown builtin command: %s\n", cmdName), ReturnCode: 1}
	}
}

// listDir 列出目录内容
func (h *Handler) listDir(args []string, longFormat bool) *Result {
	path := h.cwd
	showHidden := false

	for _, arg := range args {
		if arg == "-a" || arg == "-la" || arg == "-al" {
			showHidden = true
			if arg == "-la" || arg == "-al" {
				longFormat = true
			}
		} else if arg == "-l" {
			longFormat = true
		} else if !strings.HasPrefix(arg, "-") {
			path = h.ResolvePath(arg)
		}
	}

	entries, err := os.ReadDir(path)
	if err != nil {
		return &Result{Stderr: fmt.Sprintf("ls: %v\n", err), ReturnCode: 1}
	}

	var sb strings.Builder
	if longFormat {
		sb.WriteString(fmt.Sprintf("Directory: %s\n\n", path))
	}

	// 排序：目录在前，文件在后
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir() != entries[j].IsDir() {
			return entries[i].IsDir()
		}
		return entries[i].Name() < entries[j].Name()
	})

	for _, entry := range entries {
		name := entry.Name()
		if !showHidden && strings.HasPrefix(name, ".") {
			continue
		}

		if longFormat {
			info, err := entry.Info()
			if err != nil {
				continue
			}

			typeStr := "[FILE]"
			if entry.IsDir() {
				typeStr = "[DIR ]"
			}

			modTime := info.ModTime().Format("2006-01-02 15:04")

			if entry.IsDir() {
				sb.WriteString(fmt.Sprintf("%s %s %10s  %s\n", typeStr, modTime, "<DIR>", name))
			} else {
				sb.WriteString(fmt.Sprintf("%s %s %10d  %s\n", typeStr, modTime, info.Size(), name))
			}
		} else {
			if entry.IsDir() {
				sb.WriteString(name + "/\n")
			} else {
				sb.WriteString(name + "\n")
			}
		}
	}

	return &Result{Success: true, Stdout: sb.String(), ReturnCode: 0}
}

// catFile 查看文件内容
func (h *Handler) catFile(args []string) *Result {
	if len(args) == 0 {
		return &Result{Stderr: "cat: missing file operand\n", ReturnCode: 1}
	}

	var sb strings.Builder
	for _, arg := range args {
		if strings.HasPrefix(arg, "-") {
			continue
		}
		path := h.ResolvePath(arg)
		data, err := os.ReadFile(path)
		if err != nil {
			return &Result{Stderr: fmt.Sprintf("cat: %v\n", err), ReturnCode: 1}
		}
		sb.Write(data)
	}

	return &Result{Success: true, Stdout: sb.String(), ReturnCode: 0}
}

// makeDir 创建目录
func (h *Handler) makeDir(args []string) *Result {
	recursive := false
	var dirs []string

	for _, arg := range args {
		if arg == "-p" {
			recursive = true
		} else if !strings.HasPrefix(arg, "-") {
			dirs = append(dirs, arg)
		}
	}

	if len(dirs) == 0 {
		return &Result{Stderr: "mkdir: missing operand\n", ReturnCode: 1}
	}

	for _, dir := range dirs {
		path := h.ResolvePath(dir)
		var err error
		if recursive {
			err = os.MkdirAll(path, 0755)
		} else {
			err = os.Mkdir(path, 0755)
		}
		if err != nil {
			return &Result{Stderr: fmt.Sprintf("mkdir: %v\n", err), ReturnCode: 1}
		}
	}

	return &Result{Success: true, Stdout: "Directory created\n", ReturnCode: 0}
}

// removeFile 删除文件
func (h *Handler) removeFile(args []string) *Result {
	recursive := false
	force := false
	var files []string

	for _, arg := range args {
		switch arg {
		case "-r", "-R", "-rf", "-fr":
			recursive = true
			force = true
		case "-f":
			force = true
		default:
			if !strings.HasPrefix(arg, "-") {
				files = append(files, arg)
			}
		}
	}

	if len(files) == 0 {
		return &Result{Stderr: "rm: missing operand\n", ReturnCode: 1}
	}

	for _, file := range files {
		path := h.ResolvePath(file)
		info, err := os.Stat(path)
		if err != nil {
			if force {
				continue
			}
			return &Result{Stderr: fmt.Sprintf("rm: %v\n", err), ReturnCode: 1}
		}

		if info.IsDir() {
			if !recursive {
				return &Result{Stderr: fmt.Sprintf("rm: '%s' is a directory\n", file), ReturnCode: 1}
			}
			err = os.RemoveAll(path)
		} else {
			err = os.Remove(path)
		}
		if err != nil && !force {
			return &Result{Stderr: fmt.Sprintf("rm: %v\n", err), ReturnCode: 1}
		}
	}

	return &Result{Success: true, Stdout: "Removed\n", ReturnCode: 0}
}

// removeDir 删除空目录
func (h *Handler) removeDir(args []string) *Result {
	for _, arg := range args {
		if strings.HasPrefix(arg, "-") {
			continue
		}
		path := h.ResolvePath(arg)
		if err := os.Remove(path); err != nil {
			return &Result{Stderr: fmt.Sprintf("rmdir: %v\n", err), ReturnCode: 1}
		}
	}
	return &Result{Success: true, Stdout: "Directory removed\n", ReturnCode: 0}
}

// copyFile 复制文件或目录
// 支持参数: -r/-R (递归), -f (强制覆盖)
func (h *Handler) copyFile(args []string) *Result {
	recursive := false
	force := false
	var paths []string

	for _, arg := range args {
		switch arg {
		case "-r", "-R":
			recursive = true
		case "-f":
			force = true
		case "-rf", "-fr", "-Rf", "-fR":
			recursive = true
			force = true
		default:
			if !strings.HasPrefix(arg, "-") {
				paths = append(paths, arg)
			}
		}
	}

	if len(paths) < 2 {
		return &Result{Stderr: "cp: missing operand\nUsage: cp [-r] [-f] <source> <dest>\n", ReturnCode: 1}
	}

	src := h.ResolvePath(paths[0])
	dst := h.ResolvePath(paths[1])

	srcInfo, err := os.Stat(src)
	if err != nil {
		return &Result{Stderr: fmt.Sprintf("cp: %v\n", err), ReturnCode: 1}
	}

	// 源是目录
	if srcInfo.IsDir() {
		if !recursive {
			return &Result{Stderr: fmt.Sprintf("cp: '%s' is a directory (use -r to copy recursively)\n", src), ReturnCode: 1}
		}
		return h.copyDir(src, dst, force)
	}

	// 源是文件
	return h.copySingleFile(src, dst, force)
}

// copySingleFile 复制单个文件
func (h *Handler) copySingleFile(src, dst string, force bool) *Result {
	srcInfo, err := os.Stat(src)
	if err != nil {
		return &Result{Stderr: fmt.Sprintf("cp: %v\n", err), ReturnCode: 1}
	}

	// 如果目标是目录，复制到目录下
	if info, err := os.Stat(dst); err == nil && info.IsDir() {
		dst = filepath.Join(dst, filepath.Base(src))
	}

	// 检查目标文件是否存在
	if _, err := os.Stat(dst); err == nil && !force {
		return &Result{Stderr: fmt.Sprintf("cp: '%s' already exists (use -f to overwrite)\n", dst), ReturnCode: 1}
	}

	// 确保目标目录存在
	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		return &Result{Stderr: fmt.Sprintf("cp: %v\n", err), ReturnCode: 1}
	}

	data, err := os.ReadFile(src)
	if err != nil {
		return &Result{Stderr: fmt.Sprintf("cp: %v\n", err), ReturnCode: 1}
	}

	if err := os.WriteFile(dst, data, srcInfo.Mode()); err != nil {
		return &Result{Stderr: fmt.Sprintf("cp: %v\n", err), ReturnCode: 1}
	}

	return &Result{Success: true, Stdout: fmt.Sprintf("Copied: %s -> %s\n", src, dst), ReturnCode: 0}
}

// copyDir 递归复制目录
func (h *Handler) copyDir(src, dst string, force bool) *Result {
	srcInfo, err := os.Stat(src)
	if err != nil {
		return &Result{Stderr: fmt.Sprintf("cp: %v\n", err), ReturnCode: 1}
	}

	// 创建目标目录
	if err := os.MkdirAll(dst, srcInfo.Mode()); err != nil {
		return &Result{Stderr: fmt.Sprintf("cp: %v\n", err), ReturnCode: 1}
	}

	var copied int
	err = filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		// 计算相对路径
		relPath, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		dstPath := filepath.Join(dst, relPath)

		if d.IsDir() {
			info, _ := d.Info()
			mode := fs.FileMode(0755)
			if info != nil {
				mode = info.Mode()
			}
			return os.MkdirAll(dstPath, mode)
		}

		// 复制文件
		info, err := d.Info()
		if err != nil {
			return err
		}

		// 检查目标是否存在
		if _, err := os.Stat(dstPath); err == nil && !force {
			return fmt.Errorf("'%s' already exists", dstPath)
		}

		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if err := os.WriteFile(dstPath, data, info.Mode()); err != nil {
			return err
		}
		copied++
		return nil
	})

	if err != nil {
		return &Result{Stderr: fmt.Sprintf("cp: %v\n", err), ReturnCode: 1}
	}

	return &Result{Success: true, Stdout: fmt.Sprintf("Copied %d files: %s -> %s\n", copied, src, dst), ReturnCode: 0}
}

// moveFile 移动/重命名文件或目录
// 支持参数: -f (强制覆盖)
func (h *Handler) moveFile(args []string) *Result {
	force := false
	var paths []string

	for _, arg := range args {
		switch arg {
		case "-f":
			force = true
		default:
			if !strings.HasPrefix(arg, "-") {
				paths = append(paths, arg)
			}
		}
	}

	if len(paths) < 2 {
		return &Result{Stderr: "mv: missing operand\nUsage: mv [-f] <source> <dest>\n", ReturnCode: 1}
	}

	src := h.ResolvePath(paths[0])
	dst := h.ResolvePath(paths[1])

	// 检查源文件是否存在
	if _, err := os.Stat(src); err != nil {
		return &Result{Stderr: fmt.Sprintf("mv: %v\n", err), ReturnCode: 1}
	}

	// 如果目标是目录，移动到目录下
	if info, err := os.Stat(dst); err == nil && info.IsDir() {
		dst = filepath.Join(dst, filepath.Base(src))
	}

	// 检查目标是否存在
	if _, err := os.Stat(dst); err == nil {
		if !force {
			return &Result{Stderr: fmt.Sprintf("mv: '%s' already exists (use -f to overwrite)\n", dst), ReturnCode: 1}
		}
		// 强制模式下先删除目标
		os.RemoveAll(dst)
	}

	// 确保目标目录存在
	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		return &Result{Stderr: fmt.Sprintf("mv: %v\n", err), ReturnCode: 1}
	}

	if err := os.Rename(src, dst); err != nil {
		// 如果 rename 失败（跨磁盘），尝试复制后删除
		srcInfo, _ := os.Stat(src)
		if srcInfo != nil && srcInfo.IsDir() {
			result := h.copyDir(src, dst, true)
			if !result.Success {
				return result
			}
			os.RemoveAll(src)
		} else {
			data, err := os.ReadFile(src)
			if err != nil {
				return &Result{Stderr: fmt.Sprintf("mv: %v\n", err), ReturnCode: 1}
			}
			if err := os.WriteFile(dst, data, 0644); err != nil {
				return &Result{Stderr: fmt.Sprintf("mv: %v\n", err), ReturnCode: 1}
			}
			os.Remove(src)
		}
	}

	return &Result{Success: true, Stdout: fmt.Sprintf("Moved: %s -> %s\n", src, dst), ReturnCode: 0}
}

// touchFile 创建空文件或更新时间戳
func (h *Handler) touchFile(args []string) *Result {
	for _, arg := range args {
		if strings.HasPrefix(arg, "-") {
			continue
		}
		path := h.ResolvePath(arg)

		// 如果文件存在，更新时间戳
		if _, err := os.Stat(path); err == nil {
			now := time.Now()
			os.Chtimes(path, now, now)
		} else {
			// 创建空文件
			f, err := os.Create(path)
			if err != nil {
				return &Result{Stderr: fmt.Sprintf("touch: %v\n", err), ReturnCode: 1}
			}
			f.Close()
		}
	}
	return &Result{Success: true, ReturnCode: 0}
}

// headFile 查看文件头部
func (h *Handler) headFile(args []string) *Result {
	lines := 10
	var files []string

	for i := 0; i < len(args); i++ {
		if args[i] == "-n" && i+1 < len(args) {
			fmt.Sscanf(args[i+1], "%d", &lines)
			i++
		} else if !strings.HasPrefix(args[i], "-") {
			files = append(files, args[i])
		}
	}

	if len(files) == 0 {
		return &Result{Stderr: "head: missing file operand\n", ReturnCode: 1}
	}

	var sb strings.Builder
	for _, file := range files {
		path := h.ResolvePath(file)
		data, err := os.ReadFile(path)
		if err != nil {
			return &Result{Stderr: fmt.Sprintf("head: %v\n", err), ReturnCode: 1}
		}

		lineList := strings.Split(string(data), "\n")
		if len(lineList) > lines {
			lineList = lineList[:lines]
		}
		sb.WriteString(strings.Join(lineList, "\n"))
		if !strings.HasSuffix(sb.String(), "\n") {
			sb.WriteString("\n")
		}
	}

	return &Result{Success: true, Stdout: sb.String(), ReturnCode: 0}
}

// tailFile 查看文件尾部
func (h *Handler) tailFile(args []string) *Result {
	lines := 10
	var files []string

	for i := 0; i < len(args); i++ {
		if args[i] == "-n" && i+1 < len(args) {
			fmt.Sscanf(args[i+1], "%d", &lines)
			i++
		} else if !strings.HasPrefix(args[i], "-") {
			files = append(files, args[i])
		}
	}

	if len(files) == 0 {
		return &Result{Stderr: "tail: missing file operand\n", ReturnCode: 1}
	}

	var sb strings.Builder
	for _, file := range files {
		path := h.ResolvePath(file)
		data, err := os.ReadFile(path)
		if err != nil {
			return &Result{Stderr: fmt.Sprintf("tail: %v\n", err), ReturnCode: 1}
		}

		lineList := strings.Split(string(data), "\n")
		if len(lineList) > lines {
			lineList = lineList[len(lineList)-lines:]
		}
		sb.WriteString(strings.Join(lineList, "\n"))
		if !strings.HasSuffix(sb.String(), "\n") {
			sb.WriteString("\n")
		}
	}

	return &Result{Success: true, Stdout: sb.String(), ReturnCode: 0}
}

// wordCount 统计文件
func (h *Handler) wordCount(args []string) *Result {
	countLines := false
	countWords := false
	countBytes := false
	var files []string

	for _, arg := range args {
		switch arg {
		case "-l":
			countLines = true
		case "-w":
			countWords = true
		case "-c":
			countBytes = true
		default:
			if !strings.HasPrefix(arg, "-") {
				files = append(files, arg)
			}
		}
	}

	// 默认显示全部
	if !countLines && !countWords && !countBytes {
		countLines, countWords, countBytes = true, true, true
	}

	if len(files) == 0 {
		return &Result{Stderr: "wc: missing file operand\n", ReturnCode: 1}
	}

	var sb strings.Builder
	for _, file := range files {
		path := h.ResolvePath(file)
		data, err := os.ReadFile(path)
		if err != nil {
			return &Result{Stderr: fmt.Sprintf("wc: %v\n", err), ReturnCode: 1}
		}

		content := string(data)
		lines := strings.Count(content, "\n")
		words := len(strings.Fields(content))
		bytes := len(data)

		var parts []string
		if countLines {
			parts = append(parts, fmt.Sprintf("%d", lines))
		}
		if countWords {
			parts = append(parts, fmt.Sprintf("%d", words))
		}
		if countBytes {
			parts = append(parts, fmt.Sprintf("%d", bytes))
		}
		parts = append(parts, file)
		sb.WriteString(strings.Join(parts, "\t") + "\n")
	}

	return &Result{Success: true, Stdout: sb.String(), ReturnCode: 0}
}

// fileStat 文件信息
func (h *Handler) fileStat(args []string) *Result {
	if len(args) == 0 {
		return &Result{Stderr: "stat: missing file operand\n", ReturnCode: 1}
	}

	var sb strings.Builder
	for _, arg := range args {
		if strings.HasPrefix(arg, "-") {
			continue
		}
		path := h.ResolvePath(arg)
		info, err := os.Stat(path)
		if err != nil {
			return &Result{Stderr: fmt.Sprintf("stat: %v\n", err), ReturnCode: 1}
		}

		sb.WriteString(fmt.Sprintf("  File: %s\n", path))
		sb.WriteString(fmt.Sprintf("  Size: %d bytes\n", info.Size()))
		if info.IsDir() {
			sb.WriteString("  Type: directory\n")
		} else {
			sb.WriteString("  Type: regular file\n")
		}
		sb.WriteString(fmt.Sprintf("  Mode: %s\n", info.Mode()))
		sb.WriteString(fmt.Sprintf("Modify: %s\n", info.ModTime().Format("2006-01-02 15:04:05")))
	}

	return &Result{Success: true, Stdout: sb.String(), ReturnCode: 0}
}

// diskFree 磁盘空间（简化版）
func (h *Handler) diskFree() *Result {
	// 简化实现，返回当前目录所在驱动器信息
	return &Result{
		Success:    true,
		Stdout:     fmt.Sprintf("Filesystem at: %s\n(Use native 'df' command for detailed info)\n", h.cwd),
		ReturnCode: 0,
	}
}

// diskUsage 目录大小
func (h *Handler) diskUsage(args []string) *Result {
	path := h.cwd
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		path = h.ResolvePath(args[0])
	}

	var totalSize int64
	filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if !d.IsDir() {
			if info, err := d.Info(); err == nil {
				totalSize += info.Size()
			}
		}
		return nil
	})

	return &Result{
		Success:    true,
		Stdout:     fmt.Sprintf("%d\t%s\n", totalSize, path),
		ReturnCode: 0,
	}
}

// whoami 当前用户
func (h *Handler) whoami() *Result {
	user := os.Getenv("USER")
	if user == "" {
		user = os.Getenv("USERNAME")
	}
	if user == "" {
		user = "unknown"
	}
	return &Result{Success: true, Stdout: user + "\n", ReturnCode: 0}
}

// hostname 主机名
func (h *Handler) hostname() *Result {
	name, err := os.Hostname()
	if err != nil {
		return &Result{Stderr: fmt.Sprintf("hostname: %v\n", err), ReturnCode: 1}
	}
	return &Result{Success: true, Stdout: name + "\n", ReturnCode: 0}
}

// uname 系统信息
func (h *Handler) uname(args []string) *Result {
	showAll := false
	for _, arg := range args {
		if arg == "-a" {
			showAll = true
		}
	}

	if showAll {
		return &Result{
			Success:    true,
			Stdout:     fmt.Sprintf("%s %s %s\n", runtime.GOOS, runtime.GOARCH, runtime.Version()),
			ReturnCode: 0,
		}
	}
	return &Result{Success: true, Stdout: runtime.GOOS + "\n", ReturnCode: 0}
}

// env 环境变量
func (h *Handler) env(args []string) *Result {
	if len(args) > 0 {
		// 获取指定环境变量
		val := os.Getenv(args[0])
		return &Result{Success: true, Stdout: val + "\n", ReturnCode: 0}
	}

	// 列出所有环境变量
	var sb strings.Builder
	for _, env := range os.Environ() {
		sb.WriteString(env + "\n")
	}
	return &Result{Success: true, Stdout: sb.String(), ReturnCode: 0}
}
