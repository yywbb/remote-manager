# Relay 8851 主机防火墙

当云安全组存在覆盖 `8851` 的宽端口规则时，仅删除显式的 `8851/8851`
规则不能保证明文 Relay 已从公网关闭。本目录提供一层精确、可回滚的主机防火墙：

- IPv4 和 IPv6 均丢弃非回环接口访问 TCP 8851 的报文；
- 保留 `127.0.0.1:8851`，供本机 Nginx 反向代理；
- 使用唯一 comment 管理规则，并固定在 `INPUT` 链首位；
- 通过 `remote-manager-v2.service` 的 systemd drop-in 在每次启动前幂等恢复规则；
- 安装时立即应用规则，不重启 Relay；
- 安装前保存 iptables/ip6tables 和旧 drop-in 状态。

## 安装

先把整个目录上传到版本化 staging 目录，比较本地与远端 SHA-256，然后执行：

```bash
sudo ./install.sh
```

验收必须同时满足：

```bash
# 外部机器：两条命令都应失败
nc -vz -w 5 47.93.156.119 8851
curl --max-time 5 http://47.93.156.119:8851/health

# Relay 主机：仍应成功
curl --fail http://127.0.0.1:8851/health

# 正式入口：仍应成功
curl --fail https://relay.svc.lanchihub.com/health
```

## 回滚

安装脚本会输出精确的备份目录，并维护 `latest` 软链接。回滚不会重启 Relay：

```bash
sudo ./rollback.sh /var/backups/remote-manager-relay-firewall/<release-id>
```

回滚会校验备份中的端口和服务名，事务性恢复旧 drop-in 与 IPv4/IPv6 规则；
任一步失败时会恢复回滚前状态。它只回退最近一次安装所记录的基线，执行后
公网 TCP 8851 可能重新开放，因此仅在明确需要恢复明文直连时使用。
