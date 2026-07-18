#!/usr/bin/env bash

set -Eeuo pipefail

PORT="${PORT:-8851}"
SERVICE_NAME="${SERVICE_NAME:-remote-manager-v2.service}"
RELEASE_ID="${RELEASE_ID:-$(date -u +%Y%m%dT%H%M%SZ)}"
BACKUP_ROOT="/var/backups/remote-manager-relay-firewall"
DROPIN_DIR="/etc/systemd/system/${SERVICE_NAME}.d"
DROPIN_PATH="${DROPIN_DIR}/firewall-${PORT}.conf"
BACKUP_DIR="${BACKUP_ROOT}/${RELEASE_ID}"
RULE_COMMENT="remote-manager-public-${PORT}"
DROPIN_PRESENT=0
DROPIN_TMP=""
LATEST_TMP=""

if [[ "${EUID}" -ne 0 ]]; then
  echo "error: run as root" >&2
  exit 1
fi

if ! [[ "${PORT}" =~ ^[0-9]+$ ]] || (( PORT < 1 || PORT > 65535 )); then
  echo "error: invalid PORT: ${PORT}" >&2
  exit 1
fi
if ! [[ "${SERVICE_NAME}" =~ ^[A-Za-z0-9_.@-]+\.service$ ]]; then
  echo "error: invalid SERVICE_NAME: ${SERVICE_NAME}" >&2
  exit 1
fi
if ! [[ "${RELEASE_ID}" =~ ^[A-Za-z0-9._-]+$ ]] || [[ "${RELEASE_ID}" == "." || "${RELEASE_ID}" == ".." ]]; then
  echo "error: invalid RELEASE_ID: ${RELEASE_ID}" >&2
  exit 1
fi

for command_name in iptables ip6tables iptables-save ip6tables-save systemctl curl install mktemp stat; do
  if ! command -v "${command_name}" >/dev/null 2>&1; then
    echo "error: required command not found: ${command_name}" >&2
    exit 1
  fi
done

if ! systemctl cat "${SERVICE_NAME}" >/dev/null 2>&1; then
  echo "error: service not found: ${SERVICE_NAME}" >&2
  exit 1
fi
if [[ -e "${BACKUP_DIR}" || -L "${BACKUP_DIR}" ]]; then
  echo "error: backup already exists: ${BACKUP_DIR}" >&2
  exit 1
fi
if [[ -L "${DROPIN_PATH}" ]]; then
  echo "error: refusing to replace symlink drop-in: ${DROPIN_PATH}" >&2
  exit 1
fi
if [[ -e "${DROPIN_PATH}" && ! -f "${DROPIN_PATH}" ]]; then
  echo "error: drop-in is not a regular file: ${DROPIN_PATH}" >&2
  exit 1
fi

rule_exists() {
  local command_name=$1
  "${command_name}" -w 5 -C INPUT ! -i lo -p tcp --dport "${PORT}" \
    -m comment --comment "${RULE_COMMENT}" -j DROP 2>/dev/null
}

remove_managed_rules() {
  local command_name=$1
  while rule_exists "${command_name}"; do
    "${command_name}" -w 5 -D INPUT ! -i lo -p tcp --dport "${PORT}" \
      -m comment --comment "${RULE_COMMENT}" -j DROP
  done
}

ensure_managed_rule_first() {
  local command_name=$1
  remove_managed_rules "${command_name}"
  "${command_name}" -w 5 -I INPUT 1 ! -i lo -p tcp --dport "${PORT}" \
    -m comment --comment "${RULE_COMMENT}" -j DROP
}

rule_is_first() {
  local command_name=$1
  local first_rule
  first_rule="$("${command_name}" -S INPUT 1)"
  [[ "${first_rule}" == *"--dport ${PORT}"* \
    && "${first_rule}" == *"--comment ${RULE_COMMENT}"* \
    && "${first_rule}" == *"-j DROP"* ]]
}

restore_rule_state() {
  local command_name=$1
  local marker_path=$2
  if [[ "$(<"${marker_path}")" == "1" ]]; then
    ensure_managed_rule_first "${command_name}"
  else
    remove_managed_rules "${command_name}"
  fi
}

install -d -m 0700 "${BACKUP_DIR}"
iptables-save >"${BACKUP_DIR}/iptables.before"
ip6tables-save >"${BACKUP_DIR}/ip6tables.before"
printf '%s\n' "${PORT}" >"${BACKUP_DIR}/port"
printf '%s\n' "${SERVICE_NAME}" >"${BACKUP_DIR}/service-name"
printf '%s\n' "${RULE_COMMENT}" >"${BACKUP_DIR}/rule-comment"

if [[ -f "${DROPIN_PATH}" ]]; then
  DROPIN_PRESENT=1
  install -m 0600 "${DROPIN_PATH}" "${BACKUP_DIR}/dropin.before"
  stat -c '%a' "${DROPIN_PATH}" >"${BACKUP_DIR}/dropin.mode"
  stat -c '%u' "${DROPIN_PATH}" >"${BACKUP_DIR}/dropin.uid"
  stat -c '%g' "${DROPIN_PATH}" >"${BACKUP_DIR}/dropin.gid"
fi

if rule_exists iptables; then printf '1\n'; else printf '0\n'; fi >"${BACKUP_DIR}/v4.preexisting"
if rule_exists ip6tables; then printf '1\n'; else printf '0\n'; fi >"${BACKUP_DIR}/v6.preexisting"

restore_dropin() {
  if (( DROPIN_PRESENT == 1 )); then
    install \
      -m "$(<"${BACKUP_DIR}/dropin.mode")" \
      -o "$(<"${BACKUP_DIR}/dropin.uid")" \
      -g "$(<"${BACKUP_DIR}/dropin.gid")" \
      "${BACKUP_DIR}/dropin.before" "${DROPIN_PATH}"
  else
    rm -f -- "${DROPIN_PATH}"
  fi
}

rollback_on_error() {
  local exit_code=$?
  trap - ERR
  [[ -z "${DROPIN_TMP}" ]] || rm -f -- "${DROPIN_TMP}"
  [[ -z "${LATEST_TMP}" ]] || rm -f -- "${LATEST_TMP}"
  restore_rule_state ip6tables "${BACKUP_DIR}/v6.preexisting" || true
  restore_rule_state iptables "${BACKUP_DIR}/v4.preexisting" || true
  restore_dropin || true
  systemctl daemon-reload || true
  echo "error: install failed; previous firewall state restored" >&2
  exit "${exit_code}"
}
trap rollback_on_error ERR

install -d -m 0755 "${DROPIN_DIR}"
DROPIN_TMP="$(mktemp "${DROPIN_DIR}/.firewall-${PORT}.XXXXXX")"
printf '%s\n' \
  '[Service]' \
  "ExecStartPre=/bin/sh -c 'while /usr/sbin/iptables -w 5 -C INPUT ! -i lo -p tcp --dport ${PORT} -m comment --comment ${RULE_COMMENT} -j DROP 2>/dev/null; do /usr/sbin/iptables -w 5 -D INPUT ! -i lo -p tcp --dport ${PORT} -m comment --comment ${RULE_COMMENT} -j DROP || exit 1; done; /usr/sbin/iptables -w 5 -I INPUT 1 ! -i lo -p tcp --dport ${PORT} -m comment --comment ${RULE_COMMENT} -j DROP'" \
  "ExecStartPre=/bin/sh -c 'while /usr/sbin/ip6tables -w 5 -C INPUT ! -i lo -p tcp --dport ${PORT} -m comment --comment ${RULE_COMMENT} -j DROP 2>/dev/null; do /usr/sbin/ip6tables -w 5 -D INPUT ! -i lo -p tcp --dport ${PORT} -m comment --comment ${RULE_COMMENT} -j DROP || exit 1; done; /usr/sbin/ip6tables -w 5 -I INPUT 1 ! -i lo -p tcp --dport ${PORT} -m comment --comment ${RULE_COMMENT} -j DROP'" \
  >"${DROPIN_TMP}"
chmod 0644 "${DROPIN_TMP}"
chown root:root "${DROPIN_TMP}"
mv -f -- "${DROPIN_TMP}" "${DROPIN_PATH}"
DROPIN_TMP=""

ensure_managed_rule_first iptables
ensure_managed_rule_first ip6tables
rule_is_first iptables
rule_is_first ip6tables
systemctl daemon-reload
systemctl is-active --quiet "${SERVICE_NAME}"
curl --fail --silent --show-error --max-time 5 "http://127.0.0.1:${PORT}/health" >/dev/null

LATEST_TMP="${BACKUP_ROOT}/.latest.${RELEASE_ID}.$$"
ln -s -- "${BACKUP_DIR}" "${LATEST_TMP}"
mv -Tf -- "${LATEST_TMP}" "${BACKUP_ROOT}/latest"
LATEST_TMP=""
trap - ERR

echo "installed: drop non-loopback TCP ${PORT}"
echo "service: ${SERVICE_NAME} (not restarted)"
echo "drop-in: ${DROPIN_PATH}"
echo "backup: ${BACKUP_DIR}"
