#!/usr/bin/env bash

set -Eeuo pipefail

BACKUP_ROOT="/var/backups/remote-manager-relay-firewall"
BACKUP_DIR="${1:-${BACKUP_ROOT}/latest}"
REQUESTED_PORT="${PORT:-}"
REQUESTED_SERVICE_NAME="${SERVICE_NAME:-}"

if [[ "${EUID}" -ne 0 ]]; then
  echo "error: run as root" >&2
  exit 1
fi

for command_name in iptables ip6tables systemctl install mktemp stat cmp; do
  if ! command -v "${command_name}" >/dev/null 2>&1; then
    echo "error: required command not found: ${command_name}" >&2
    exit 1
  fi
done

BACKUP_DIR="$(readlink -f -- "${BACKUP_DIR}")"
case "${BACKUP_DIR}" in
  "${BACKUP_ROOT}"/*) ;;
  *)
    echo "error: backup must be under ${BACKUP_ROOT}" >&2
    exit 1
    ;;
esac

for marker in port service-name rule-comment v4.preexisting v6.preexisting; do
  if [[ ! -f "${BACKUP_DIR}/${marker}" ]]; then
    echo "error: invalid backup, missing ${marker}" >&2
    exit 1
  fi
done
for marker in v4.preexisting v6.preexisting; do
  if [[ "$(<"${BACKUP_DIR}/${marker}")" != "0" && "$(<"${BACKUP_DIR}/${marker}")" != "1" ]]; then
    echo "error: invalid backup marker: ${marker}" >&2
    exit 1
  fi
done

PORT="$(<"${BACKUP_DIR}/port")"
SERVICE_NAME="$(<"${BACKUP_DIR}/service-name")"
RULE_COMMENT="$(<"${BACKUP_DIR}/rule-comment")"
if ! [[ "${PORT}" =~ ^[0-9]+$ ]] || (( PORT < 1 || PORT > 65535 )); then
  echo "error: invalid backup PORT: ${PORT}" >&2
  exit 1
fi
if ! [[ "${SERVICE_NAME}" =~ ^[A-Za-z0-9_.@-]+\.service$ ]]; then
  echo "error: invalid backup SERVICE_NAME: ${SERVICE_NAME}" >&2
  exit 1
fi
if [[ "${RULE_COMMENT}" != "remote-manager-public-${PORT}" ]]; then
  echo "error: invalid backup rule comment" >&2
  exit 1
fi
if [[ -n "${REQUESTED_PORT}" && "${REQUESTED_PORT}" != "${PORT}" ]]; then
  echo "error: requested PORT does not match backup" >&2
  exit 1
fi
if [[ -n "${REQUESTED_SERVICE_NAME}" && "${REQUESTED_SERVICE_NAME}" != "${SERVICE_NAME}" ]]; then
  echo "error: requested SERVICE_NAME does not match backup" >&2
  exit 1
fi

DROPIN_PATH="/etc/systemd/system/${SERVICE_NAME}.d/firewall-${PORT}.conf"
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

set_rule_state() {
  local command_name=$1
  local wanted=$2
  if [[ "${wanted}" == "1" ]]; then
    ensure_managed_rule_first "${command_name}"
  else
    remove_managed_rules "${command_name}"
  fi
}

CURRENT_V4=0
CURRENT_V6=0
if rule_exists iptables; then CURRENT_V4=1; fi
if rule_exists ip6tables; then CURRENT_V6=1; fi

ROLLBACK_TMP="$(mktemp -d /tmp/remote-manager-firewall-rollback.XXXXXX)"
CURRENT_DROPIN=0
if [[ -f "${DROPIN_PATH}" ]]; then
  CURRENT_DROPIN=1
  install -m 0600 "${DROPIN_PATH}" "${ROLLBACK_TMP}/dropin.current"
  stat -c '%a' "${DROPIN_PATH}" >"${ROLLBACK_TMP}/dropin.mode"
  stat -c '%u' "${DROPIN_PATH}" >"${ROLLBACK_TMP}/dropin.uid"
  stat -c '%g' "${DROPIN_PATH}" >"${ROLLBACK_TMP}/dropin.gid"
fi

restore_current_dropin() {
  if (( CURRENT_DROPIN == 1 )); then
    install -d -m 0755 "$(dirname "${DROPIN_PATH}")"
    install \
      -m "$(<"${ROLLBACK_TMP}/dropin.mode")" \
      -o "$(<"${ROLLBACK_TMP}/dropin.uid")" \
      -g "$(<"${ROLLBACK_TMP}/dropin.gid")" \
      "${ROLLBACK_TMP}/dropin.current" "${DROPIN_PATH}"
  else
    rm -f -- "${DROPIN_PATH}"
  fi
}

rollback_failed() {
  local exit_code=$?
  trap - ERR
  restore_current_dropin || true
  set_rule_state ip6tables "${CURRENT_V6}" || true
  set_rule_state iptables "${CURRENT_V4}" || true
  systemctl daemon-reload || true
  echo "error: rollback failed; deployment state restored" >&2
  exit "${exit_code}"
}
cleanup() {
  rm -rf -- "${ROLLBACK_TMP}"
}
trap rollback_failed ERR
trap cleanup EXIT

if [[ -f "${BACKUP_DIR}/dropin.before" ]]; then
  for metadata in dropin.mode dropin.uid dropin.gid; do
    if [[ ! -f "${BACKUP_DIR}/${metadata}" ]]; then
      echo "error: invalid backup, missing ${metadata}" >&2
      false
    fi
  done
  install -d -m 0755 "$(dirname "${DROPIN_PATH}")"
  install \
    -m "$(<"${BACKUP_DIR}/dropin.mode")" \
    -o "$(<"${BACKUP_DIR}/dropin.uid")" \
    -g "$(<"${BACKUP_DIR}/dropin.gid")" \
    "${BACKUP_DIR}/dropin.before" "${DROPIN_PATH}"
else
  rm -f -- "${DROPIN_PATH}"
fi

set_rule_state ip6tables "$(<"${BACKUP_DIR}/v6.preexisting")"
set_rule_state iptables "$(<"${BACKUP_DIR}/v4.preexisting")"
systemctl daemon-reload

if [[ "$(<"${BACKUP_DIR}/v4.preexisting")" == "1" ]]; then
  rule_exists iptables && rule_is_first iptables
else
  ! rule_exists iptables
fi
if [[ "$(<"${BACKUP_DIR}/v6.preexisting")" == "1" ]]; then
  rule_exists ip6tables && rule_is_first ip6tables
else
  ! rule_exists ip6tables
fi
if [[ -f "${BACKUP_DIR}/dropin.before" ]]; then
  cmp -s "${BACKUP_DIR}/dropin.before" "${DROPIN_PATH}"
else
  [[ ! -e "${DROPIN_PATH}" ]]
fi
systemctl is-active --quiet "${SERVICE_NAME}"
trap - ERR

echo "rolled back firewall deployment from: ${BACKUP_DIR}"
echo "warning: public TCP ${PORT} may now be reachable"
