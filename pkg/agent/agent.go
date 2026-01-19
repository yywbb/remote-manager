// Package agent 提供 Agent 管理功能
package agent

import (
	"encoding/json"
	"os"
	"sync"
	"time"
)

// Info Agent 信息
type Info struct {
	ID          string            `json:"id"`
	Name        string            `json:"name,omitempty"`
	Group       string            `json:"group,omitempty"`
	Tag         string            `json:"tag,omitempty"`
	Tags        []string          `json:"tags,omitempty"`
	Hostname    string            `json:"hostname,omitempty"`
	OS          string            `json:"os,omitempty"`
	Arch        string            `json:"arch,omitempty"`
	Version     string            `json:"version,omitempty"`
	IP          string            `json:"ip,omitempty"`
	ConnectedAt time.Time         `json:"connected_at"`
	LastSeenAt  time.Time         `json:"last_seen_at"`
	Status      string            `json:"status"` // online, offline
	Metadata    map[string]string `json:"metadata,omitempty"`
}

// Manager Agent 管理器
type Manager struct {
	mu       sync.RWMutex
	agents   map[string]*Info
	groups   map[string][]string // group -> agent IDs
	tags     map[string][]string // tag -> agent IDs
	dataFile string
}

// NewManager 创建 Agent 管理器
func NewManager(dataFile string) *Manager {
	m := &Manager{
		agents:   make(map[string]*Info),
		groups:   make(map[string][]string),
		tags:     make(map[string][]string),
		dataFile: dataFile,
	}
	m.load()
	return m
}

// load 从文件加载 Agent 数据
func (m *Manager) load() {
	if m.dataFile == "" {
		return
	}
	data, err := os.ReadFile(m.dataFile)
	if err != nil {
		return
	}
	var agents map[string]*Info
	if err := json.Unmarshal(data, &agents); err != nil {
		return
	}
	m.agents = agents
	// 重建索引
	for id, info := range m.agents {
		info.Status = "offline" // 启动时所有 Agent 都是离线状态
		if info.Group != "" {
			m.groups[info.Group] = append(m.groups[info.Group], id)
		}
		for _, tag := range info.Tags {
			m.tags[tag] = append(m.tags[tag], id)
		}
	}
}

// save 保存 Agent 数据到文件
func (m *Manager) save() {
	if m.dataFile == "" {
		return
	}
	data, _ := json.MarshalIndent(m.agents, "", "  ")
	os.WriteFile(m.dataFile, data, 0644)
}

// Register 注册或更新 Agent
func (m *Manager) Register(info *Info) {
	m.mu.Lock()
	defer m.mu.Unlock()

	existing, exists := m.agents[info.ID]
	if exists {
		// 更新现有 Agent
		if info.Name != "" {
			existing.Name = info.Name
		}
		if info.Hostname != "" {
			existing.Hostname = info.Hostname
		}
		if info.OS != "" {
			existing.OS = info.OS
		}
		if info.Arch != "" {
			existing.Arch = info.Arch
		}
		if info.Version != "" {
			existing.Version = info.Version
		}
		if info.IP != "" {
			existing.IP = info.IP
		}
		if info.Group != "" {
			existing.Group = info.Group
		}
		// 更新 tag（需要处理索引变化）
		if info.Tag != "" && info.Tag != existing.Tag {
			// 从旧 tag 索引中移除
			if existing.Tag != "" {
				oldTags := m.tags[existing.Tag]
				for i, id := range oldTags {
					if id == existing.ID {
						oldTags = append(oldTags[:i], oldTags[i+1:]...)
						break
					}
				}
				m.tags[existing.Tag] = oldTags
			}
			// 添加到新 tag 索引
			existing.Tag = info.Tag
			m.tags[info.Tag] = append(m.tags[info.Tag], info.ID)
		}
		if len(info.Tags) > 0 {
			existing.Tags = info.Tags
		}
		existing.ConnectedAt = time.Now()
		existing.LastSeenAt = time.Now()
		existing.Status = "online"
	} else {
		// 新 Agent
		info.ConnectedAt = time.Now()
		info.LastSeenAt = time.Now()
		info.Status = "online"
		m.agents[info.ID] = info
		// 添加到分组索引
		if info.Group != "" {
			m.groups[info.Group] = append(m.groups[info.Group], info.ID)
		}
		// 添加到 tag 索引（单个 tag）
		if info.Tag != "" {
			m.tags[info.Tag] = append(m.tags[info.Tag], info.ID)
		}
		// 添加到标签索引（tags 数组）
		for _, tag := range info.Tags {
			m.tags[tag] = append(m.tags[tag], info.ID)
		}
	}
	m.save()
}

// SetOnline 设置 Agent 在线
func (m *Manager) SetOnline(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if info, ok := m.agents[id]; ok {
		info.Status = "online"
		info.LastSeenAt = time.Now()
	}
}

// SetOffline 设置 Agent 离线
func (m *Manager) SetOffline(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if info, ok := m.agents[id]; ok {
		info.Status = "offline"
	}
}

// UpdateLastSeen 更新最后活跃时间
func (m *Manager) UpdateLastSeen(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if info, ok := m.agents[id]; ok {
		info.LastSeenAt = time.Now()
	}
}

// Get 获取 Agent 信息
func (m *Manager) Get(id string) *Info {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if info, ok := m.agents[id]; ok {
		copy := *info
		return &copy
	}
	return nil
}

// List 列出所有 Agent
func (m *Manager) List() []*Info {
	m.mu.RLock()
	defer m.mu.RUnlock()
	result := make([]*Info, 0, len(m.agents))
	for _, info := range m.agents {
		copy := *info
		result = append(result, &copy)
	}
	return result
}

// ListOnline 列出在线 Agent
func (m *Manager) ListOnline() []*Info {
	m.mu.RLock()
	defer m.mu.RUnlock()
	result := make([]*Info, 0)
	for _, info := range m.agents {
		if info.Status == "online" {
			copy := *info
			result = append(result, &copy)
		}
	}
	return result
}

// ListByGroup 按分组列出 Agent
func (m *Manager) ListByGroup(group string) []*Info {
	m.mu.RLock()
	defer m.mu.RUnlock()
	ids, ok := m.groups[group]
	if !ok {
		return nil
	}
	result := make([]*Info, 0, len(ids))
	for _, id := range ids {
		if info, ok := m.agents[id]; ok {
			copy := *info
			result = append(result, &copy)
		}
	}
	return result
}

// ListByTag 按标签列出 Agent
func (m *Manager) ListByTag(tag string) []*Info {
	m.mu.RLock()
	defer m.mu.RUnlock()
	ids, ok := m.tags[tag]
	if !ok {
		return nil
	}
	result := make([]*Info, 0, len(ids))
	for _, id := range ids {
		if info, ok := m.agents[id]; ok {
			copy := *info
			result = append(result, &copy)
		}
	}
	return result
}

// SetGroup 设置 Agent 分组
func (m *Manager) SetGroup(id, group string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	info, ok := m.agents[id]
	if !ok {
		return false
	}
	// 从旧分组移除
	if info.Group != "" {
		oldGroup := m.groups[info.Group]
		m.removeFromSlice(&oldGroup, id)
		m.groups[info.Group] = oldGroup
	}
	// 添加到新分组
	info.Group = group
	if group != "" {
		m.groups[group] = append(m.groups[group], id)
	}
	m.save()
	return true
}

// AddTag 添加标签
func (m *Manager) AddTag(id, tag string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	info, ok := m.agents[id]
	if !ok {
		return false
	}
	// 检查是否已有该标签
	for _, t := range info.Tags {
		if t == tag {
			return true
		}
	}
	info.Tags = append(info.Tags, tag)
	m.tags[tag] = append(m.tags[tag], id)
	m.save()
	return true
}

// SetTag 设置单个标签（来源标识）
func (m *Manager) SetTag(id, tag string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	info, ok := m.agents[id]
	if !ok {
		return false
	}
	// 从旧标签索引中移除
	if info.Tag != "" {
		oldTags := m.tags[info.Tag]
		for i, id := range oldTags {
			if id == info.ID {
				oldTags = append(oldTags[:i], oldTags[i+1:]...)
				break
			}
		}
		m.tags[info.Tag] = oldTags
	}
	// 设置新标签
	info.Tag = tag
	if tag != "" {
		m.tags[tag] = append(m.tags[tag], id)
	}
	m.save()
	return true
}

// RemoveTag 移除标签
func (m *Manager) RemoveTag(id, tag string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	info, ok := m.agents[id]
	if !ok {
		return false
	}
	m.removeFromSlice(&info.Tags, tag)
	tagAgents := m.tags[tag]
	m.removeFromSlice(&tagAgents, id)
	m.tags[tag] = tagAgents
	m.save()
	return true
}

// GetGroups 获取所有分组
func (m *Manager) GetGroups() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	groups := make([]string, 0, len(m.groups))
	for g := range m.groups {
		groups = append(groups, g)
	}
	return groups
}

// GetTags 获取所有标签
func (m *Manager) GetTags() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	tags := make([]string, 0, len(m.tags))
	for t := range m.tags {
		tags = append(tags, t)
	}
	return tags
}

// removeFromSlice 从切片中移除元素
func (m *Manager) removeFromSlice(slice *[]string, item string) {
	for i, v := range *slice {
		if v == item {
			*slice = append((*slice)[:i], (*slice)[i+1:]...)
			return
		}
	}
}

// SetMetadata 设置元数据
func (m *Manager) SetMetadata(id, key, value string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	info, ok := m.agents[id]
	if !ok {
		return false
	}
	if info.Metadata == nil {
		info.Metadata = make(map[string]string)
	}
	info.Metadata[key] = value
	m.save()
	return true
}
