#!/bin/bash
# Remote Manager v2 卸载脚本

SERVICE_NAME="remote-manager-v2"
INSTALL_DIR="/opt/remote-manager-v2"

echo "=== 卸载 Remote Manager v2 ==="

# 停止并禁用服务
systemctl stop $SERVICE_NAME 2>/dev/null || true
systemctl disable $SERVICE_NAME 2>/dev/null || true

# 删除服务文件
rm -f /etc/systemd/system/${SERVICE_NAME}.service
systemctl daemon-reload

echo "服务已停止并移除"
echo ""
echo "数据目录保留在: $INSTALL_DIR"
echo "如需完全删除，请手动执行: rm -rf $INSTALL_DIR"
