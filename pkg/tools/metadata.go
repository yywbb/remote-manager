package tools

import (
	"path/filepath"
	"strings"
)

// ToolMeta 用于上传工具时的自动补全信息
type ToolMeta struct {
	Name        string
	DisplayName string
	Description string
	Category    string
}

// BuildToolMeta 根据文件名和用户输入补全工具信息
func BuildToolMeta(filename, name, description, category string) ToolMeta {
	base := strings.TrimSuffix(filepath.Base(filename), filepath.Ext(filename))

	name = strings.TrimSpace(name)
	if name == "" {
		name = base
	}

	displayName := prettifyName(name)
	description = strings.TrimSpace(description)
	if description == "" {
		description = displayName
	}

	category = strings.TrimSpace(category)
	if category == "" {
		category = guessCategory(base)
	}

	return ToolMeta{
		Name:        name,
		DisplayName: displayName,
		Description: description,
		Category:    category,
	}
}

func prettifyName(name string) string {
	display := strings.TrimSpace(name)
	display = strings.ReplaceAll(display, "_", " ")
	display = strings.ReplaceAll(display, "-", " ")
	display = strings.Join(strings.Fields(display), " ")
	if display == "" {
		return name
	}
	return display
}

func guessCategory(name string) string {
	lower := strings.ToLower(name)
	for _, group := range categoryMatchers {
		for _, keyword := range group.keywords {
			if strings.Contains(lower, keyword) {
				return group.category
			}
		}
	}
	return ""
}

var categoryMatchers = []struct {
	category string
	keywords []string
}{
	{
		category: "环境",
		keywords: []string{
			"jdk", "jre", "java", "node", "nodejs", "python", "pip", "conda",
			"anaconda", "dotnet", "netcore", "runtime", "golang", "go",
		},
	},
	{
		category: "服务",
		keywords: []string{
			"nginx", "mysql", "mariadb", "postgres", "postgresql", "redis",
			"mongo", "mongodb", "kafka", "zookeeper", "rabbitmq", "etcd",
			"consul", "nacos", "minio", "prometheus", "grafana",
			"elasticsearch", "elastic",
		},
	},
	{
		category: "部署",
		keywords: []string{
			"winsw", "nssm", "docker", "compose", "kubectl", "helm",
			"ansible", "terraform", "packer", "7z", "7za", "zip", "unzip",
			"tar", "git", "curl", "wget", "rsync",
		},
	},
}
