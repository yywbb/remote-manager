// Remote Manager Web UI
const API_BASE = '';
let ws = null;
let selectedTargets = new Set();
let agents = [];
let authEnabled = false;
let currentUser = null;
let agentFilter = 'online'; // 默认显示在线

// Authentication
async function checkAuth() {
    try {
        const res = await fetch(API_BASE + '/api/me');
        if (res.status === 401) {
            showLogin();
            return false;
        }
        const data = await res.json();
        authEnabled = data.auth_enabled;
        if (authEnabled && data.username) {
            currentUser = data.username;
            hideLogin();
            document.getElementById('userInfo').classList.remove('hidden');
            document.getElementById('currentUser').textContent = data.username;
            return true;
        } else if (!authEnabled) {
            hideLogin();
            return true;
        }
        showLogin();
        return false;
    } catch (e) {
        // 网络错误，可能服务器未启动
        hideLogin();
        return true;
    }
}

function showLogin() {
    document.getElementById('loginPage').classList.remove('hidden');
    document.getElementById('loginPage').classList.add('flex');
    document.getElementById('mainContent').classList.add('hidden');
    document.querySelector('nav').classList.add('hidden');
}

function hideLogin() {
    document.getElementById('loginPage').classList.add('hidden');
    document.getElementById('loginPage').classList.remove('flex');
    document.getElementById('mainContent').classList.remove('hidden');
    document.querySelector('nav').classList.remove('hidden');
}

async function login(event) {
    event.preventDefault();
    const username = document.getElementById('loginUsername').value;
    const password = document.getElementById('loginPassword').value;
    const errorEl = document.getElementById('loginError');
    
    try {
        const res = await fetch(API_BASE + '/api/login', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ username, password })
        });
        
        if (res.ok) {
            const data = await res.json();
            currentUser = data.username;
            hideLogin();
            document.getElementById('userInfo').classList.remove('hidden');
            document.getElementById('currentUser').textContent = data.username;
            connectWS();
            refreshAgents();
            errorEl.classList.add('hidden');
        } else {
            errorEl.textContent = '用户名或密码错误';
            errorEl.classList.remove('hidden');
        }
    } catch (e) {
        errorEl.textContent = '登录失败，请重试';
        errorEl.classList.remove('hidden');
    }
}

async function logout() {
    try {
        await fetch(API_BASE + '/api/logout', { method: 'POST' });
    } catch (e) {}
    location.reload();
}

// Change Password Functions
function showChangePasswordModal() {
    document.getElementById('changePasswordModal').classList.remove('hidden');
    document.getElementById('changePasswordModal').classList.add('flex');
    document.getElementById('oldPassword').value = '';
    document.getElementById('newPassword').value = '';
    document.getElementById('confirmPassword').value = '';
    document.getElementById('passwordError').classList.add('hidden');
}

function closeChangePasswordModal() {
    document.getElementById('changePasswordModal').classList.add('hidden');
    document.getElementById('changePasswordModal').classList.remove('flex');
}

async function changePassword() {
    const oldPassword = document.getElementById('oldPassword').value;
    const newPassword = document.getElementById('newPassword').value;
    const confirmPassword = document.getElementById('confirmPassword').value;
    const errorDiv = document.getElementById('passwordError');
    
    errorDiv.classList.add('hidden');
    
    if (!oldPassword || !newPassword || !confirmPassword) {
        errorDiv.textContent = '请填写所有字段';
        errorDiv.classList.remove('hidden');
        return;
    }
    
    if (newPassword !== confirmPassword) {
        errorDiv.textContent = '两次输入的新密码不一致';
        errorDiv.classList.remove('hidden');
        return;
    }
    
    if (newPassword.length < 6) {
        errorDiv.textContent = '新密码至少需要6位';
        errorDiv.classList.remove('hidden');
        return;
    }
    
    try {
        const res = await fetch(API_BASE + '/api/change-password', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ old_password: oldPassword, new_password: newPassword })
        });
        const data = await res.json();
        
        if (data.error) {
            errorDiv.textContent = data.error;
            errorDiv.classList.remove('hidden');
        } else {
            alert('密码修改成功');
            closeChangePasswordModal();
        }
    } catch (err) {
        errorDiv.textContent = '请求失败: ' + err.message;
        errorDiv.classList.remove('hidden');
    }
}

// Tab switching
function showTab(tabName) {
    document.querySelectorAll('.tab-content').forEach(el => el.classList.add('hidden'));
    document.querySelectorAll('.tab-btn').forEach(el => {
        el.classList.remove('tab-active');
        el.classList.add('text-gray-400');
    });
    
    const tab = document.getElementById('tab-' + tabName);
    const btn = document.querySelector(`[data-tab="${tabName}"]`);
    if (tab) {
        tab.classList.remove('hidden');
        tab.classList.add('fade-in');
    }
    if (btn) {
        btn.classList.add('tab-active');
        btn.classList.remove('text-gray-400');
    }

    // Refresh data based on tab
    if (tabName === 'dashboard') refreshAgents();
    if (tabName === 'history') refreshHistory();
    if (tabName === 'metrics') refreshMetrics();
    if (tabName === 'tools') refreshTools();
}

// WebSocket connection
function connectWS() {
    const protocol = location.protocol === 'https:' ? 'wss:' : 'ws:';
    ws = new WebSocket(`${protocol}//${location.host}/ws/client`);
    
    ws.onopen = () => {
        // Send auth (for demo, no key)
        ws.send(JSON.stringify({ client_key: 'web-ui-' + Date.now() }));
        updateConnectionStatus(true);
    };
    
    ws.onmessage = (event) => {
        const msg = JSON.parse(event.data);
        handleWSMessage(msg);
    };
    
    ws.onclose = () => {
        updateConnectionStatus(false);
        setTimeout(connectWS, 3000);
    };
    
    ws.onerror = () => {
        updateConnectionStatus(false);
    };
}

function updateConnectionStatus(connected) {
    const el = document.getElementById('connectionStatus');
    if (connected) {
        el.innerHTML = '<span class="w-2 h-2 bg-green-500 rounded-full mr-2"></span><span>已连接</span>';
    } else {
        el.innerHTML = '<span class="w-2 h-2 bg-red-500 rounded-full mr-2"></span><span>未连接</span>';
    }
}

function handleWSMessage(msg) {
    switch (msg.type) {
        case 'connected':
            console.log('WebSocket authenticated');
            refreshAgents();
            break;
        case 'agents':
            updateAgentsList(msg.agents || []);
            break;
        case 'agents_detail':
            if (msg.results && msg.results.agents) {
                updateAgentsDetail(msg.results.agents);
            }
            break;
        case 'result':
            displayResult(msg);
            break;
        case 'batch_result':
            displayBatchResult(msg);
            break;
        case 'history':
            updateHistoryList(msg.history || []);
            break;
        case 'error':
            showError(msg.error);
            break;
    }
}

// Agents
function refreshAgents() {
    if (ws && ws.readyState === WebSocket.OPEN) {
        ws.send(JSON.stringify({ type: 'agents_detail' }));
    }
    // Also fetch via API as fallback
    fetch(API_BASE + '/api/agents')
        .then(r => r.json())
        .then(data => {
            if (data.agents) updateAgentsDetail(data.agents);
        })
        .catch(() => {});
}

function updateAgentsList(agentIds) {
    agents = agentIds.map(id => ({ id, status: 'online' }));
    renderAgents();
    renderTargetList();
}

function updateAgentsDetail(agentList) {
    agents = agentList;
    renderAgents();
    renderTargetList();
    
    // Update stats
    const online = agents.filter(a => a.status === 'online').length;
    document.getElementById('statOnlineAgents').textContent = online;
}

function renderAgents() {
    const tbody = document.getElementById('agentsList');
    
    // 应用筛选
    let filteredAgents = agents;
    if (agentFilter === 'online') {
        filteredAgents = agents.filter(a => a.status === 'online');
    } else if (agentFilter === 'offline') {
        filteredAgents = agents.filter(a => a.status !== 'online');
    }
    
    if (filteredAgents.length === 0) {
        const msg = agentFilter === 'online' ? '暂无在线 Agent' : 
                    agentFilter === 'offline' ? '暂无离线 Agent' : '暂无 Agent';
        tbody.innerHTML = `<tr><td colspan="8" class="px-4 py-8 text-center text-gray-500">${msg}</td></tr>`;
        return;
    }
    
    tbody.innerHTML = filteredAgents.map(agent => `
        <tr class="hover:bg-gray-750 group">
            <td class="px-4 py-3 w-12">
                <span class="w-2 h-2 inline-block rounded-full ${agent.status === 'online' ? 'bg-green-500' : 'bg-red-500'}"></span>
            </td>
            <td class="px-4 py-3 w-28 font-mono text-sm">
                <div class="flex items-center gap-1">
                    <span class="truncate" title="${escapeHtml(agent.id)}">${escapeHtml(agent.id)}</span>
                    <button onclick="copyToClipboard('${escapeHtml(agent.id)}', 'ID')" class="copy-btn text-gray-500 hover:text-primary cursor-pointer" title="复制 ID">
                        <svg class="w-3.5 h-3.5" fill="none" stroke="currentColor" viewBox="0 0 24 24"><rect x="9" y="9" width="13" height="13" rx="2" stroke-width="2"/><path d="M5 15H4a2 2 0 01-2-2V4a2 2 0 012-2h9a2 2 0 012 2v1" stroke-width="2"/></svg>
                    </button>
                </div>
            </td>
            <td class="px-4 py-3 w-36">
                <div class="flex items-center gap-1">
                    <span class="truncate" title="${escapeHtml(agent.hostname || '-')}">${escapeHtml(agent.hostname || '-')}</span>
                    ${agent.hostname ? `<button onclick="copyToClipboard('${escapeHtml(agent.hostname)}', '主机名')" class="copy-btn text-gray-500 hover:text-primary cursor-pointer" title="复制主机名">
                        <svg class="w-3.5 h-3.5" fill="none" stroke="currentColor" viewBox="0 0 24 24"><rect x="9" y="9" width="13" height="13" rx="2" stroke-width="2"/><path d="M5 15H4a2 2 0 01-2-2V4a2 2 0 012-2h9a2 2 0 012 2v1" stroke-width="2"/></svg>
                    </button>` : ''}
                </div>
            </td>
            <td class="px-4 py-3 w-16">
                <span class="bg-gray-700 px-2 py-0.5 rounded text-xs">${escapeHtml(agent.group || 'default')}</span>
            </td>
            <td class="px-4 py-3 w-16 truncate text-xs text-gray-300" title="${escapeHtml(agent.tag || '-')}">${escapeHtml(agent.tag || '-')}</td>
            <td class="px-4 py-3 w-16 truncate text-xs">${(agent.tags || []).length > 0 ? (agent.tags || []).map(t => `<span class="bg-blue-900/50 text-blue-300 px-1.5 py-0.5 rounded text-xs">${escapeHtml(t)}</span>`).join('') : '-'}</td>
            <td class="px-4 py-3 w-44 text-sm text-gray-400">${formatTime(agent.last_seen_at)}</td>
            <td class="px-4 py-3 w-24">
                <button onclick="openTerminal('${escapeHtml(agent.id)}')" class="text-blue-400 hover:text-blue-300 text-sm mr-2 cursor-pointer">终端</button>
                <button onclick="showAgentMenu('${escapeHtml(agent.id)}')" class="text-gray-400 hover:text-gray-300 text-sm cursor-pointer">管理</button>
            </td>
        </tr>
    `).join('');
}

function renderTargetList() {
    const container = document.getElementById('targetList');
    if (agents.length === 0) {
        container.innerHTML = '<div class="text-gray-500 text-sm">暂无可用 Agent</div>';
        return;
    }
    
    container.innerHTML = agents.map(agent => `
        <label class="flex items-center p-2 rounded hover:bg-gray-700 cursor-pointer ${agent.status !== 'online' ? 'opacity-50' : ''}">
            <input type="checkbox" class="target-checkbox mr-2 rounded" value="${agent.id}" 
                ${agent.status !== 'online' ? 'disabled' : ''}
                ${selectedTargets.has(agent.id) ? 'checked' : ''}
                onchange="toggleTarget('${agent.id}', this.checked)">
            <span class="w-2 h-2 rounded-full ${agent.status === 'online' ? 'bg-green-500' : 'bg-red-500'} mr-2"></span>
            <span class="text-sm truncate">${escapeHtml(agent.id)}</span>
        </label>
    `).join('');
}

function toggleTarget(id, checked) {
    if (checked) {
        selectedTargets.add(id);
    } else {
        selectedTargets.delete(id);
    }
}

function openTerminal(agentId) {
    selectedTargets.clear();
    selectedTargets.add(agentId);
    showTab('terminal');
    renderTargetList();
}

// Command execution
function executeCommand() {
    const input = document.getElementById('commandInput');
    const cmd = input.value.trim();
    if (!cmd) return;
    
    const batchMode = document.getElementById('batchMode').checked;
    const targets = Array.from(selectedTargets);
    
    if (targets.length === 0) {
        showError('请先选择目标 Agent');
        return;
    }
    
    appendOutput(`\n$ ${cmd}`, 'text-blue-400');
    
    if (batchMode && targets.length > 1) {
        // Batch execution
        ws.send(JSON.stringify({
            type: 'batch_exec',
            cmd_id: 'web-' + Date.now(),
            cmd: cmd,
            target_ids: targets,
            timeout: 60
        }));
    } else {
        // Single target
        ws.send(JSON.stringify({
            type: 'exec',
            cmd_id: 'web-' + Date.now(),
            cmd: cmd,
            target_id: targets[0],
            timeout: 60
        }));
    }
    
    input.value = '';
}

function displayResult(msg) {
    if (msg.error) {
        appendOutput(`Error: ${msg.error}`, 'text-red-400');
        return;
    }
    if (msg.result) {
        if (msg.result.stdout) appendOutput(msg.result.stdout);
        if (msg.result.stderr) appendOutput(msg.result.stderr, 'text-yellow-400');
        if (msg.result.returncode !== 0) {
            appendOutput(`[Exit code: ${msg.result.returncode}]`, 'text-gray-500');
        }
    }
}

function displayBatchResult(msg) {
    if (msg.error) {
        appendOutput(`Error: ${msg.error}`, 'text-red-400');
        return;
    }
    if (msg.results) {
        for (const [agentId, result] of Object.entries(msg.results)) {
            appendOutput(`\n--- ${agentId} ---`, 'text-cyan-400');
            if (result.error) {
                appendOutput(`Error: ${result.error}`, 'text-red-400');
            } else {
                if (result.stdout) appendOutput(result.stdout);
                if (result.stderr) appendOutput(result.stderr, 'text-yellow-400');
            }
        }
    }
}

function appendOutput(text, className = '') {
    const output = document.getElementById('commandOutput');
    const firstChild = output.firstElementChild;
    if (firstChild && firstChild.textContent === '等待执行命令...') {
        output.innerHTML = '';
    }
    
    const pre = document.createElement('pre');
    pre.className = className + ' whitespace-pre-wrap';
    pre.textContent = text;
    output.appendChild(pre);
    output.scrollTop = output.scrollHeight;
}

function clearOutput() {
    document.getElementById('commandOutput').innerHTML = '<div class="text-gray-500">等待执行命令...</div>';
}

// History
function refreshHistory() {
    if (ws && ws.readyState === WebSocket.OPEN) {
        ws.send(JSON.stringify({ type: 'get_history', limit: 100 }));
    }
    // Also fetch via API
    fetch(API_BASE + '/api/history?limit=100')
        .then(r => r.json())
        .then(data => {
            if (data.history) updateHistoryList(data.history);
        })
        .catch(() => {});
}

function updateHistoryList(history) {
    const tbody = document.getElementById('historyList');
    if (!history || history.length === 0) {
        tbody.innerHTML = '<tr><td colspan="6" class="px-4 py-8 text-center text-gray-500">暂无历史记录</td></tr>';
        return;
    }
    
    // 存储历史数据供详情查看
    window._historyData = history;
    
    tbody.innerHTML = history.map((item, index) => `
        <tr class="hover:bg-gray-750">
            <td class="px-4 py-3 text-sm text-gray-400">${formatTime(item.start_time)}</td>
            <td class="px-4 py-3 font-mono text-sm">${escapeHtml(item.agent_id)}</td>
            <td class="px-4 py-3 font-mono text-sm truncate max-w-xs" title="${escapeHtml(item.command)}">${escapeHtml(item.command)}</td>
            <td class="px-4 py-3">
                <span class="px-2 py-1 rounded text-xs ${item.success ? 'bg-green-900 text-green-300' : 'bg-red-900 text-red-300'}">
                    ${item.success ? '成功' : '失败'}
                </span>
            </td>
            <td class="px-4 py-3 text-sm">${item.duration_ms}ms</td>
            <td class="px-4 py-3">
                <button onclick="showDetail(${index})" class="text-blue-400 hover:text-blue-300 text-sm">详情</button>
            </td>
        </tr>
    `).join('');
    
    // Update stats
    const total = history.length;
    const success = history.filter(h => h.success).length;
    document.getElementById('statTotalCommands').textContent = total;
    document.getElementById('statSuccessRate').textContent = total > 0 ? Math.round(success / total * 100) + '%' : '0%';
}

function showDetail(index) {
    const item = window._historyData[index];
    if (!item) return;
    
    const modal = document.getElementById('detailModal');
    const content = document.getElementById('modalContent');
    
    content.innerHTML = `
        <div class="space-y-4">
            <div class="grid grid-cols-2 gap-4 text-sm">
                <div><span class="text-gray-400">Agent:</span> ${escapeHtml(item.agent_id)}</div>
                <div><span class="text-gray-400">状态:</span> ${item.success ? '<span class="text-green-400">成功</span>' : '<span class="text-red-400">失败</span>'}</div>
                <div><span class="text-gray-400">开始时间:</span> ${formatTime(item.start_time)}</div>
                <div><span class="text-gray-400">耗时:</span> ${item.duration_ms}ms</div>
            </div>
            <div>
                <div class="text-gray-400 text-sm mb-1">命令:</div>
                <pre class="terminal bg-gray-900 p-2 rounded text-sm">${escapeHtml(item.command)}</pre>
            </div>
            ${item.stdout ? `
            <div>
                <div class="text-gray-400 text-sm mb-1">标准输出:</div>
                <pre class="terminal bg-gray-900 p-2 rounded text-sm max-h-40 overflow-y-auto">${escapeHtml(item.stdout)}</pre>
            </div>` : ''}
            ${item.stderr ? `
            <div>
                <div class="text-gray-400 text-sm mb-1">标准错误:</div>
                <pre class="terminal bg-gray-900 p-2 rounded text-sm text-yellow-400 max-h-40 overflow-y-auto">${escapeHtml(item.stderr)}</pre>
            </div>` : ''}
            ${item.error ? `
            <div>
                <div class="text-gray-400 text-sm mb-1">错误:</div>
                <pre class="terminal bg-gray-900 p-2 rounded text-sm text-red-400">${escapeHtml(item.error)}</pre>
            </div>` : ''}
        </div>
    `;
    
    modal.classList.remove('hidden');
    modal.classList.add('flex');
}

function closeModal() {
    const modal = document.getElementById('detailModal');
    modal.classList.add('hidden');
    modal.classList.remove('flex');
}

// Metrics
function refreshMetrics() {
    fetch(API_BASE + '/metrics?format=json')
        .then(r => r.json())
        .then(data => {
            document.getElementById('metricAgentConn').textContent = data.total_agent_conn || 0;
            document.getElementById('metricClientConn').textContent = data.total_client_conn || 0;
            document.getElementById('metricAuthFail').textContent = data.auth_failures || 0;
            document.getElementById('metricCmdSuccess').textContent = data.commands_success || 0;
            document.getElementById('metricCmdFailed').textContent = data.commands_failed || 0;
            
            const latency = data.command_latency_ms;
            if (latency && latency.count > 0) {
                document.getElementById('metricCmdLatency').textContent = Math.round(latency.avg) + 'ms';
            }
            
            document.getElementById('statUptime').textContent = formatUptime(data.uptime_seconds || 0);
        })
        .catch(() => {});
    
    // Raw metrics
    fetch(API_BASE + '/metrics')
        .then(r => r.text())
        .then(text => {
            document.getElementById('rawMetrics').textContent = text;
        })
        .catch(() => {});
}

// Utilities
function escapeHtml(text) {
    if (!text) return '';
    const div = document.createElement('div');
    div.textContent = text;
    return div.innerHTML;
}

function formatTime(timeStr) {
    if (!timeStr) return '-';
    try {
        const date = new Date(timeStr);
        return date.toLocaleString('zh-CN');
    } catch {
        return timeStr;
    }
}

function formatUptime(seconds) {
    if (seconds < 60) return Math.round(seconds) + 's';
    if (seconds < 3600) return Math.round(seconds / 60) + 'm';
    if (seconds < 86400) return Math.round(seconds / 3600) + 'h';
    return Math.round(seconds / 86400) + 'd';
}

function showError(msg) {
    appendOutput('Error: ' + msg, 'text-red-400');
}

function copyToClipboard(text, label) {
    // 优先使用 Clipboard API，fallback 到 execCommand
    if (navigator.clipboard && navigator.clipboard.writeText) {
        navigator.clipboard.writeText(text).then(() => {
            showToast(`已复制 ${label}: ${text}`);
        }).catch(() => {
            fallbackCopy(text, label);
        });
    } else {
        fallbackCopy(text, label);
    }
}

function fallbackCopy(text, label) {
    const textarea = document.createElement('textarea');
    textarea.value = text;
    textarea.style.position = 'fixed';
    textarea.style.opacity = '0';
    document.body.appendChild(textarea);
    textarea.select();
    try {
        document.execCommand('copy');
        showToast(`已复制 ${label}: ${text}`);
    } catch (err) {
        showToast('复制失败', true);
    }
    document.body.removeChild(textarea);
}

function setAgentFilter(filter) {
    agentFilter = filter;
    
    // 更新按钮样式
    const filters = ['online', 'offline', 'all'];
    const colors = { online: 'green', offline: 'red', all: 'blue' };
    
    filters.forEach(f => {
        const btn = document.getElementById('filter' + f.charAt(0).toUpperCase() + f.slice(1));
        if (f === filter) {
            btn.className = `px-3 py-1 rounded-lg bg-${colors[f]}-500/20 text-${colors[f]}-400 transition-all duration-150 cursor-pointer`;
        } else {
            btn.className = 'px-3 py-1 rounded-lg text-gray-400 hover:bg-gray-700/50 transition-all duration-150 cursor-pointer';
        }
    });
    
    renderAgents();
}

function showToast(message, isError = false) {
    const existing = document.querySelector('.toast');
    if (existing) existing.remove();
    
    const toast = document.createElement('div');
    toast.className = 'toast';
    if (isError) toast.style.background = 'rgba(239, 68, 68, 0.9)';
    toast.textContent = message;
    document.body.appendChild(toast);
    
    setTimeout(() => toast.remove(), 2000);
}

function showAgentMenu(agentId) {
    const group = prompt('设置分组 (留空取消):');
    if (group !== null) {
        ws.send(JSON.stringify({
            type: 'set_group',
            target_id: agentId,
            group: group
        }));
    }
    const tag = prompt('设置标签/来源标识 (留空取消):');
    if (tag !== null) {
        ws.send(JSON.stringify({
            type: 'set_tag',
            target_id: agentId,
            tag: tag
        }));
    }
    setTimeout(refreshAgents, 500);
}

// Update time
function updateServerTime() {
    document.getElementById('serverTime').textContent = new Date().toLocaleTimeString('zh-CN');
}

// Tools Management
let availableTools = [];

function refreshTools() {
    fetch(API_BASE + '/api/tools')
        .then(r => r.json())
        .then(data => {
            if (data.error) {
                document.getElementById('availableToolsList').innerHTML = 
                    `<div class="text-red-400 text-sm">${escapeHtml(data.error)}</div>`;
                return;
            }
            availableTools = data.tools || [];
            renderAvailableTools();
        })
        .catch(err => {
            document.getElementById('availableToolsList').innerHTML = 
                `<div class="text-red-400 text-sm">加载失败</div>`;
        });
    
    // Update agent select
    updateToolsAgentSelect();
}

function updateToolsAgentSelect() {
    const select = document.getElementById('toolsAgentSelect');
    const currentValue = select.value;
    
    select.innerHTML = '<option value="">-- 选择 Agent --</option>' +
        agents.filter(a => a.status === 'online').map(a => 
            `<option value="${a.id}" ${a.id === currentValue ? 'selected' : ''}>${escapeHtml(a.id)}</option>`
        ).join('');
}

function formatFileSize(bytes) {
    if (!bytes) return '';
    if (bytes < 1024) return bytes + ' B';
    if (bytes < 1024 * 1024) return (bytes / 1024).toFixed(1) + ' KB';
    return (bytes / 1024 / 1024).toFixed(2) + ' MB';
}

function normalizeCategory(value) {
    const cleaned = (value || '').trim();
    return cleaned || '未分类';
}

function groupToolsByCategory(tools) {
    const groups = {};
    tools.forEach(tool => {
        const category = normalizeCategory(tool.category);
        if (!groups[category]) groups[category] = [];
        groups[category].push(tool);
    });
    return Object.entries(groups).sort((a, b) => {
        if (a[0] === '未分类') return 1;
        if (b[0] === '未分类') return -1;
        return a[0].localeCompare(b[0], 'zh-CN');
    });
}

function renderAvailableTools() {
    const container = document.getElementById('availableToolsList');
    if (availableTools.length === 0) {
        container.innerHTML = '<div class="text-gray-500 text-sm">暂无可用工具</div>';
        return;
    }

    const selectedAgent = document.getElementById('toolsAgentSelect').value;    

    container.innerHTML = groupToolsByCategory(availableTools).map(([category, tools]) => `
        <div class="space-y-2">
            <div class="text-xs uppercase tracking-wider text-gray-400">${escapeHtml(category)}</div>
            ${tools.map(tool => `
                <div class="bg-gray-700 rounded p-3">
                    <div class="flex justify-between items-start">
                        <div>
                            <div class="font-medium">${escapeHtml(tool.display_name || tool.name)}</div>
                            <div class="text-xs text-gray-400">${escapeHtml(tool.description || tool.file || '')}</div>
                            <div class="text-xs text-gray-500 mt-1">
                                ${tool.size ? `大小: ${formatFileSize(tool.size)}` : ''}
                                ${tool.created_at ? ` · ${tool.created_at}` : ''}
                            </div>
                        </div>
                        <div class="flex space-x-2">
                            <button onclick="downloadTool('${tool.file}')"
                                class="bg-gray-600 hover:bg-gray-500 px-3 py-1 rounded text-xs">
                                下载
                            </button>
                            <button onclick="installTool('${tool.name}')"
                                class="bg-blue-600 hover:bg-blue-700 px-3 py-1 rounded text-xs ${!selectedAgent ? 'opacity-50 cursor-not-allowed' : ''}"
                                ${!selectedAgent ? 'disabled' : ''}>
                                安装
                            </button>
                            <button onclick="deleteTool('${tool.name}')"
                                class="bg-red-600 hover:bg-red-700 px-3 py-1 rounded text-xs">
                                删除
                            </button>
                        </div>
                    </div>
                </div>
            `).join('')}
        </div>
    `).join('');
}

function onToolsAgentChange() {
    const agentId = document.getElementById('toolsAgentSelect').value;
    renderAvailableTools();
    
    if (agentId) {
        appendToolsLog(`选择 Agent: ${agentId}`, 'text-blue-400');
        // 查询 Agent 的工具状态
        fetch(API_BASE + `/api/tools/status?agent_id=${encodeURIComponent(agentId)}`)
            .then(r => r.json())
            .then(data => {
                if (data.success) {
                    appendToolsLog('已发送状态查询命令...', 'text-gray-400');
                } else if (data.error) {
                    appendToolsLog(`错误: ${data.error}`, 'text-red-400');
                }
            })
            .catch(() => {});
    }
}

function installTool(toolName) {
    const agentId = document.getElementById('toolsAgentSelect').value;
    if (!agentId) {
        appendToolsLog('请先选择 Agent', 'text-yellow-400');
        return;
    }
    
    appendToolsLog(`正在安装 ${toolName} 到 ${agentId}...`, 'text-blue-400');
    
    fetch(API_BASE + '/api/tools/install', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ agent_id: agentId, tool_name: toolName })
    })
    .then(r => r.json())
    .then(data => {
        if (data.success) {
            appendToolsLog(`安装命令已发送 (${data.cmd_id})`, 'text-green-400');
        } else {
            appendToolsLog(`安装失败: ${data.error}`, 'text-red-400');
        }
    })
    .catch(err => {
        appendToolsLog(`请求失败: ${err}`, 'text-red-400');
    });
}

function removeTool(toolName) {
    const agentId = document.getElementById('toolsAgentSelect').value;
    if (!agentId) {
        appendToolsLog('请先选择 Agent', 'text-yellow-400');
        return;
    }
    
    if (!confirm(`确定要从 ${agentId} 删除 ${toolName}？`)) return;
    
    appendToolsLog(`正在删除 ${toolName}...`, 'text-yellow-400');
    
    fetch(API_BASE + '/api/tools/remove', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ agent_id: agentId, tool_name: toolName })
    })
    .then(r => r.json())
    .then(data => {
        if (data.success) {
            appendToolsLog(`删除命令已发送`, 'text-green-400');
        } else {
            appendToolsLog(`删除失败: ${data.error}`, 'text-red-400');
        }
    })
    .catch(err => {
        appendToolsLog(`请求失败: ${err}`, 'text-red-400');
    });
}

function appendToolsLog(text, className = '') {
    const log = document.getElementById('toolsLog');
    const firstChild = log.firstElementChild;
    if (firstChild && firstChild.textContent === '等待操作...') {
        log.innerHTML = '';
    }
    
    const time = new Date().toLocaleTimeString('zh-CN');
    const div = document.createElement('div');
    div.className = className;
    div.textContent = `[${time}] ${text}`;
    log.appendChild(div);
    log.scrollTop = log.scrollHeight;
}

function clearToolsLog() {
    document.getElementById('toolsLog').innerHTML = '<div class="text-gray-500">等待操作...</div>';
}

// Tool Upload Functions
function showUploadToolModal() {
    document.getElementById('uploadToolModal').classList.remove('hidden');      
    document.getElementById('uploadToolModal').classList.add('flex');
    document.getElementById('uploadToolName').value = '';
    document.getElementById('uploadToolDesc').value = '';
    document.getElementById('uploadToolCategory').value = '';
    document.getElementById('uploadToolFile').value = '';
}

function closeUploadToolModal() {
    document.getElementById('uploadToolModal').classList.add('hidden');
    document.getElementById('uploadToolModal').classList.remove('flex');
}

function uploadTool() {
    const name = document.getElementById('uploadToolName').value.trim();        
    const desc = document.getElementById('uploadToolDesc').value.trim();        
    const category = document.getElementById('uploadToolCategory').value.trim();
    const fileInput = document.getElementById('uploadToolFile');

    if (!fileInput.files || fileInput.files.length === 0) {
        appendToolsLog('请选择要上传的文件', 'text-red-400');
        return;
    }
    
    const file = fileInput.files[0];
    const formData = new FormData();
    formData.append('file', file);
    formData.append('name', name || file.name);
    formData.append('description', desc);
    formData.append('category', category);
    
    appendToolsLog(`正在上传 ${file.name}...`, 'text-blue-400');
    
    fetch(API_BASE + '/api/tools/upload', {
        method: 'POST',
        body: formData
    })
    .then(r => r.json())
    .then(data => {
        if (data.error) {
            appendToolsLog(`上传失败: ${data.error}`, 'text-red-400');
        } else {
            appendToolsLog(`上传成功: ${data.name}`, 'text-green-400');
            closeUploadToolModal();
            refreshTools();
        }
    })
    .catch(err => {
        appendToolsLog(`上传失败: ${err.message}`, 'text-red-400');
    });
}

function downloadTool(filename) {
    if (!filename) {
        appendToolsLog('文件名为空，无法下载', 'text-red-400');
        return;
    }
    appendToolsLog(`正在获取下载链接: ${filename}...`, 'text-blue-400');
    
    fetch(API_BASE + '/api/tools/download?file=' + encodeURIComponent(filename))
        .then(r => r.json())
        .then(data => {
            if (data.error) {
                appendToolsLog(`下载失败: ${data.error}`, 'text-red-400');
            } else if (data.url) {
                appendToolsLog(`开始下载: ${filename}`, 'text-green-400');
                window.open(data.url, '_blank');
            }
        })
        .catch(err => {
            appendToolsLog(`下载失败: ${err.message}`, 'text-red-400');
        });
}

function deleteTool(toolName) {
    if (!confirm(`确定要删除工具 ${toolName} 吗？`)) return;
    
    appendToolsLog(`正在删除 ${toolName}...`, 'text-yellow-400');
    
    fetch(API_BASE + '/api/tools/delete', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ name: toolName })
    })
    .then(r => r.json())
    .then(data => {
        if (data.error) {
            appendToolsLog(`删除失败: ${data.error}`, 'text-red-400');
        } else {
            appendToolsLog(`删除成功: ${toolName}`, 'text-green-400');
            refreshTools();
        }
    })
    .catch(err => {
        appendToolsLog(`删除失败: ${err.message}`, 'text-red-400');
    });
}

// Initialize
document.addEventListener('DOMContentLoaded', async () => {
    // 先检查认证状态
    const authed = await checkAuth();
    if (authed) {
        connectWS();
        refreshMetrics();
    }
    
    setInterval(updateServerTime, 1000);
    setInterval(refreshMetrics, 30000);
    
    // Close modal on backdrop click
    document.getElementById('detailModal').addEventListener('click', (e) => {
        if (e.target.id === 'detailModal') closeModal();
    });
});
