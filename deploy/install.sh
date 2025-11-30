#!/bin/bash
# Remote Manager v2 部署脚本
# 使用端口 8851（避免与旧版 8850 冲突）

set -e

INSTALL_DIR="/opt/remote-manager-v2"
SERVICE_NAME="remote-manager-v2"

echo "=== Remote Manager v2 部署 ==="

# 创建目录
mkdir -p $INSTALL_DIR/logs
mkdir -p $INSTALL_DIR/web

# 复制文件
cp relay-server $INSTALL_DIR/
cp -r web/* $INSTALL_DIR/web/ 2>/dev/null || true
chmod +x $INSTALL_DIR/relay-server

# 创建默认配置
if [ ! -f "$INSTALL_DIR/config.json" ]; then
    cat > $INSTALL_DIR/config.json << 'EOF'
{
  "port": 8851,
  "keys_file": "trusted_keys.json",
  "auth": {
    "enabled": true,
    "users_file": "users.json",
    "session_ttl_hours": 24
  }
}
EOF
    echo "已创建默认配置文件"
fi

# 安装服务
cp remote-manager.service /etc/systemd/system/${SERVICE_NAME}.service
systemctl daemon-reload

echo ""
echo "=== 部署完成 ==="
echo "安装目录: $INSTALL_DIR"
echo "服务端口: 8851"
echo ""
echo "管理命令:"
echo "  启动服务: systemctl start $SERVICE_NAME"
echo "  停止服务: systemctl stop $SERVICE_NAME"
echo "  查看状态: systemctl status $SERVICE_NAME"
echo "  开机自启: systemctl enable $SERVICE_NAME"
echo "  查看日志: tail -f $INSTALL_DIR/logs/relay.log"
echo ""
echo "首次启动后请查看日志获取 API Key"
