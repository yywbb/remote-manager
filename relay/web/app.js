// Remote Manager Web UI
const API_BASE = '';
let ws = null;
let selectedTargets = new Set();
let agents = [];
let authEnabled = false;
let currentUser = null;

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
    currentUser = null;
    document.getElementById('userInfo').classList.add('hidden');
    if (ws) ws.close();
    showLogin();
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
    if (agents.length === 0) {
        tbody.innerHTML = '<tr><td colspan="7" class="px-4 py-8 text-center text-gray-500">暂无 Agent</td></tr>';
        return;
    }
    
    tbody.innerHTML = agents.map(agent => `
        <tr class="hover:bg-gray-750">
            <td class="px-4 py-3">
                <span class="w-2 h-2 inline-block rounded-full ${agent.status === 'online' ? 'bg-green-500' : 'bg-red-500'}"></span>
            </td>
            <td class="px-4 py-3 font-mono text-sm">${escapeHtml(agent.id)}</td>
            <td class="px-4 py-3">${escapeHtml(agent.hostname || '-')}</td>
            <td class="px-4 py-3">
                <span class="bg-gray-700 px-2 py-1 rounded text-xs">${escapeHtml(agent.group || 'default')}</span>
            </td>
            <td class="px-4 py-3">
                ${(agent.tags || []).map(t => `<span class="bg-blue-900 text-blue-300 px-2 py-1 rounded text-xs mr-1">${escapeHtml(t)}</span>`).join('') || '-'}
            </td>
            <td class="px-4 py-3 text-sm text-gray-400">${formatTime(agent.last_seen_at)}</td>
            <td class="px-4 py-3">
                <button onclick="openTerminal('${agent.id}')" class="text-blue-400 hover:text-blue-300 text-sm mr-2">终端</button>
                <button onclick="showAgentMenu('${agent.id}')" class="text-gray-400 hover:text-gray-300 text-sm">管理</button>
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

function showAgentMenu(agentId) {
    const group = prompt('设置分组 (留空取消):');
    if (group !== null) {
        ws.send(JSON.stringify({
            type: 'set_group',
            target_id: agentId,
            group: group
        }));
        setTimeout(refreshAgents, 500);
    }
}

// Update time
function updateServerTime() {
    document.getElementById('serverTime').textContent = new Date().toLocaleTimeString('zh-CN');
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
