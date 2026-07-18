#!/usr/bin/env bash

set -Eeuo pipefail

RELAY_ROOT="${REMOTE_MANAGER_RELAY_ROOT:-/opt/remote-manager-v2}"
RELAY_SERVICE="${REMOTE_MANAGER_RELAY_SERVICE:-remote-manager-v2}"

usage() {
    cat <<'EOF'
Usage: deploy_relay_remote.sh STAGING_DIR EXPECTED_VERSION [ALLOW_REPLACE]

Promotes a fully uploaded Relay release only after validating its version. By
default EXPECTED_VERSION must be newer than the running version. Set
ALLOW_REPLACE to 1 only for an explicitly approved same-version or downgrade
deployment. The current release is preserved and restored automatically if
the service or health check fails.
EOF
}

fail() {
    printf 'ERROR: %s\n' "$*" >&2
    exit 1
}

[[ "${1:-}" != "-h" && "${1:-}" != "--help" ]] || {
    usage
    exit 0
}
[[ $# -ge 2 && $# -le 3 ]] || fail "expected STAGING_DIR EXPECTED_VERSION [ALLOW_REPLACE]"
[[ "${EUID:-$(id -u)}" == "0" ]] || fail "run this script as root"

staging_input="$1"
expected_version="$2"
allow_replace="${3:-0}"

[[ "$expected_version" =~ ^[0-9]+([.][0-9]+){2}$ ]] \
    || fail "invalid expected version: $expected_version"
[[ "$allow_replace" == "0" || "$allow_replace" == "1" ]] \
    || fail "ALLOW_REPLACE must be 0 or 1"

for command_name in chmod curl date flock install mv realpath sed sleep sort systemctl; do
    command -v "$command_name" >/dev/null 2>&1 || fail "$command_name is required"
done

[[ -d "$RELAY_ROOT" ]] || fail "Relay root does not exist: $RELAY_ROOT"
exec 9>"$RELAY_ROOT/.deploy.lock"
flock -n 9 || fail "another Relay deployment is already running"

staging_dir="$(realpath -e -- "$staging_input")"
case "$staging_dir/" in
    "$RELAY_ROOT"/releases/*/) ;;
    *) fail "staging directory must be inside $RELAY_ROOT/releases" ;;
esac

for artifact in relay-server versions.json web deploy_relay_remote.sh; do
    [[ -e "$staging_dir/$artifact" ]] || fail "missing staged artifact: $artifact"
done
[[ -f "$staging_dir/relay-server" ]] || fail "staged Relay binary is not a regular file"
[[ -d "$staging_dir/web" ]] || fail "staged Web UI is not a directory"
chmod 0755 "$staging_dir/relay-server" "$staging_dir/deploy_relay_remote.sh"

read_version() {
    "$1" -version | sed -n 's/^Relay Server v//p' | sed -n '1p'
}

staged_version="$(read_version "$staging_dir/relay-server")"
[[ "$staged_version" == "$expected_version" ]] \
    || fail "staged binary version $staged_version does not match expected $expected_version"

current_binary="$RELAY_ROOT/relay-server"
[[ -x "$current_binary" ]] || fail "current Relay binary is missing or not executable"
current_version="$(read_version "$current_binary")"
[[ -n "$current_version" ]] || fail "could not read current Relay version"

version_is_newer() {
    local candidate="$1"
    local current="$2"
    [[ "$candidate" != "$current" ]] \
        && [[ "$(printf '%s\n%s\n' "$candidate" "$current" | sort -V | sed -n '$p')" == "$candidate" ]]
}

if [[ "$allow_replace" != "1" ]] && ! version_is_newer "$staged_version" "$current_version"; then
    fail "refusing version $staged_version over current $current_version; set ALLOW_RELAY_DOWNGRADE=1 only after explicit approval"
fi

systemctl is-active --quiet "$RELAY_SERVICE" \
    || fail "Relay service is not active before deployment: $RELAY_SERVICE"

backup_id="$(date -u +%Y%m%dT%H%M%SZ)-v$current_version"
backup_dir="$RELAY_ROOT/backups/$backup_id"
failed_dir="$backup_dir/failed-release"
[[ ! -e "$backup_dir" ]] || fail "backup already exists: $backup_dir"
install -d -m 0750 "$backup_dir"

switched="false"
declare -A backed_up=()
declare -A promoted=()
rollback_failed_release() {
    local exit_code=$?
    trap - ERR
    if [[ "$switched" == "true" ]]; then
        set +e
        systemctl stop "$RELAY_SERVICE"
        install -d -m 0750 "$failed_dir"
        for artifact in relay-server versions.json web; do
            if [[ "${promoted[$artifact]:-false}" == "true" && -e "$RELAY_ROOT/$artifact" ]]; then
                mv -T -- "$RELAY_ROOT/$artifact" "$failed_dir/$artifact"
            fi
            if [[ "${backed_up[$artifact]:-false}" == "true" && -e "$backup_dir/$artifact" ]]; then
                mv -T -- "$backup_dir/$artifact" "$RELAY_ROOT/$artifact"
            fi
        done
        chmod 0755 "$RELAY_ROOT/relay-server"
        systemctl start "$RELAY_SERVICE"
        restored_healthy="false"
        for _ in {1..20}; do
            if [[ "$(curl --fail --silent --show-error --noproxy '*' http://127.0.0.1:8851/health 2>/dev/null || true)" == "OK" ]]; then
                restored_healthy="true"
                break
            fi
            sleep 1
        done
        if [[ "$restored_healthy" != "true" ]]; then
            printf 'WARNING: previous Relay files were restored, but health verification failed.\n' >&2
        fi
        set -e
    fi
    printf 'Deployment failed; previous Relay release restored from %s.\n' "$backup_dir" >&2
    exit "$exit_code"
}
trap rollback_failed_release ERR

systemctl stop "$RELAY_SERVICE"
switched="true"

for artifact in relay-server versions.json web; do
    if [[ -e "$RELAY_ROOT/$artifact" ]]; then
        mv -T -- "$RELAY_ROOT/$artifact" "$backup_dir/$artifact"
        backed_up[$artifact]="true"
    fi
    mv -T -- "$staging_dir/$artifact" "$RELAY_ROOT/$artifact"
    promoted[$artifact]="true"
done
chmod 0755 "$RELAY_ROOT/relay-server"

systemctl start "$RELAY_SERVICE"
healthy="false"
for _ in {1..20}; do
    if [[ "$(curl --fail --silent --show-error --noproxy '*' http://127.0.0.1:8851/health 2>/dev/null || true)" == "OK" ]]; then
        healthy="true"
        break
    fi
    sleep 1
done
[[ "$healthy" == "true" ]] || false

switched="false"
trap - ERR
printf 'Relay upgraded from %s to %s. Backup: %s\n' "$current_version" "$staged_version" "$backup_dir"
