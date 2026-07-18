#!/usr/bin/env bash

set -Eeuo pipefail

DOMAIN="relay.svc.lanchihub.com"
SITE_ROOT="${REMOTE_MANAGER_NGINX_SITE_ROOT:-/etc/nginx/sites-available/remote-manager-relay}"
ENABLED_SITE="${REMOTE_MANAGER_NGINX_ENABLED_SITE:-/etc/nginx/sites-enabled/remote-manager-relay.conf}"
NGINX_SERVICE="${REMOTE_MANAGER_NGINX_SERVICE:-nginx}"
CERTBOT_DEPLOY_HOOK="${REMOTE_MANAGER_CERTBOT_DEPLOY_HOOK:-/etc/letsencrypt/renewal-hooks/deploy/remote-manager-nginx-reload}"
TARGET_RELEASE=""
TO_ORIGINAL="false"

usage() {
    cat <<'EOF'
Usage: rollback.sh [--to RELEASE_ID | --original]

Without arguments, restores PREVIOUS_RELEASE from the active release. If the
active release was the first managed release, it restores the original
sites-enabled entry.
EOF
}

fail() {
    printf 'ERROR: %s\n' "$*" >&2
    exit 1
}

while (($# > 0)); do
    case "$1" in
        --to)
            (($# >= 2)) || fail "--to requires a value"
            TARGET_RELEASE="$2"
            shift 2
            ;;
        --original)
            TO_ORIGINAL="true"
            shift
            ;;
        -h|--help)
            usage
            exit 0
            ;;
        *)
            fail "unknown argument: $1"
            ;;
    esac
done

[[ "${EUID:-$(id -u)}" == "0" ]] || fail "run this script as root"
[[ ! ( -n "$TARGET_RELEASE" && "$TO_ORIGINAL" == "true" ) ]] \
    || fail "choose either --to or --original"

for command_name in nginx systemctl readlink cmp; do
    command -v "$command_name" >/dev/null 2>&1 || fail "$command_name is required"
done

current_link="$SITE_ROOT/current"
original_dir="$SITE_ROOT/original"
[[ -L "$current_link" ]] || fail "no active managed release"

current_target="$(readlink "$current_link")"
case "$current_target" in
    "$SITE_ROOT"/releases/*)
        current_release="${current_target##*/}"
        ;;
    *)
        fail "active current link is unmanaged: $current_target"
        ;;
esac

if [[ -z "$TARGET_RELEASE" && "$TO_ORIGINAL" == "false" ]]; then
    if [[ -f "$SITE_ROOT/releases/$current_release/PREVIOUS_RELEASE" ]]; then
        TARGET_RELEASE="$(<"$SITE_ROOT/releases/$current_release/PREVIOUS_RELEASE")"
    else
        TO_ORIGINAL="true"
    fi
fi

switch_current() {
    local target_release="$1"
    local temp_link="$SITE_ROOT/.current.$$"
    ln -s "$SITE_ROOT/releases/$target_release" "$temp_link"
    mv -Tf -- "$temp_link" "$current_link"
}

restore_original() {
    local original_kind
    [[ -f "$original_dir/KIND" ]] || fail "original enabled-site state is unavailable"
    original_kind="$(<"$original_dir/KIND")"
    case "$original_kind" in
        missing)
            rm -f -- "$ENABLED_SITE"
            ;;
        symlink)
            local temp_link="$ENABLED_SITE.restore.$$"
            ln -s "$(<"$original_dir/TARGET")" "$temp_link"
            mv -Tf -- "$temp_link" "$ENABLED_SITE"
            ;;
        file)
            local temp_file="$ENABLED_SITE.restore.$$"
            install -m 0644 "$original_dir/FILE" "$temp_file"
            mv -Tf -- "$temp_file" "$ENABLED_SITE"
            ;;
        *)
            fail "unknown original enabled-site state: $original_kind"
            ;;
    esac
    rm -f -- "$current_link"
}

rollback_failed_activation() {
    printf 'Rollback target failed; restoring release %s ...\n' "$current_release" >&2
    switch_current "$current_release"
    temp_enabled="$ENABLED_SITE.restore-current.$$"
    ln -s "$SITE_ROOT/current/relay.conf" "$temp_enabled"
    mv -Tf -- "$temp_enabled" "$ENABLED_SITE"
    nginx -t >/dev/null 2>&1 && systemctl reload "$NGINX_SERVICE" || true
}

if [[ "$TO_ORIGINAL" == "true" ]]; then
    restore_original
    if ! nginx -t || ! systemctl reload "$NGINX_SERVICE"; then
        rollback_failed_activation
        fail "original Nginx configuration could not be activated"
    fi
    managed_hook="$SITE_ROOT/releases/$current_release/certbot-deploy-hook.sh"
    if [[ -f "$CERTBOT_DEPLOY_HOOK" && -f "$managed_hook" ]]; then
        if cmp -s "$CERTBOT_DEPLOY_HOOK" "$managed_hook"; then
            rm -f -- "$CERTBOT_DEPLOY_HOOK"
        else
            printf 'WARNING: Certbot deploy hook changed outside this deployment; leaving it in place.\n' >&2
        fi
    fi
    printf 'Restored the original sites-enabled state.\n'
    exit 0
fi

[[ "$TARGET_RELEASE" =~ ^[A-Za-z0-9][A-Za-z0-9._-]*$ ]] || fail "invalid release ID"
target_dir="$SITE_ROOT/releases/$TARGET_RELEASE"
[[ -f "$target_dir/relay.conf" ]] || fail "release does not exist: $TARGET_RELEASE"
[[ -f "$target_dir/MODE" ]] || fail "release mode metadata is missing: $TARGET_RELEASE"

switch_current "$TARGET_RELEASE"
if ! nginx -t || ! systemctl reload "$NGINX_SERVICE"; then
    rollback_failed_activation
    fail "Nginx rejected rollback target $TARGET_RELEASE"
fi

target_mode="$(<"$target_dir/MODE")"
if ! "$target_dir/verify.sh" --mode "$target_mode" --domain "$DOMAIN"; then
    rollback_failed_activation
    fail "rollback target $TARGET_RELEASE failed verification"
fi

printf 'Rolled back Nginx from %s to %s.\n' "$current_release" "$TARGET_RELEASE"
