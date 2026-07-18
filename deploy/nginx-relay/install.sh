#!/usr/bin/env bash

set -Eeuo pipefail

SCRIPT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
DOMAIN="relay.svc.lanchihub.com"
MODE="tls"
RELEASE_ID=""
SITE_ROOT="${REMOTE_MANAGER_NGINX_SITE_ROOT:-/etc/nginx/sites-available/remote-manager-relay}"
ENABLED_SITE="${REMOTE_MANAGER_NGINX_ENABLED_SITE:-/etc/nginx/sites-enabled/remote-manager-relay.conf}"
NGINX_SERVICE="${REMOTE_MANAGER_NGINX_SERVICE:-nginx}"
CERTBOT_DEPLOY_HOOK="${REMOTE_MANAGER_CERTBOT_DEPLOY_HOOK:-/etc/letsencrypt/renewal-hooks/deploy/remote-manager-nginx-reload}"

usage() {
    cat <<'EOF'
Usage: install.sh --release-id ID [--mode bootstrap|tls] [--domain DOMAIN]

Installs one immutable Nginx site release and atomically enables it. The first
activation preserves any existing file at the managed sites-enabled path.
EOF
}

fail() {
    printf 'ERROR: %s\n' "$*" >&2
    exit 1
}

while (($# > 0)); do
    case "$1" in
        --release-id)
            (($# >= 2)) || fail "--release-id requires a value"
            RELEASE_ID="$2"
            shift 2
            ;;
        --mode)
            (($# >= 2)) || fail "--mode requires a value"
            MODE="$2"
            shift 2
            ;;
        --domain)
            (($# >= 2)) || fail "--domain requires a value"
            DOMAIN="$2"
            shift 2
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

[[ -n "$RELEASE_ID" ]] || fail "--release-id is required"
[[ "$RELEASE_ID" =~ ^[A-Za-z0-9][A-Za-z0-9._-]*$ ]] \
    || fail "release ID may contain only letters, digits, dot, underscore and hyphen"
[[ "$MODE" == "bootstrap" || "$MODE" == "tls" ]] || fail "mode must be bootstrap or tls"
[[ "$DOMAIN" == "relay.svc.lanchihub.com" ]] \
    || fail "the packaged Nginx configs are pinned to relay.svc.lanchihub.com"
[[ "${EUID:-$(id -u)}" == "0" ]] || fail "run this script as root"

for command_name in nginx systemctl curl install readlink cmp; do
    command -v "$command_name" >/dev/null 2>&1 || fail "$command_name is required"
done

source_config="$SCRIPT_DIR/relay.conf"
[[ "$MODE" == "bootstrap" ]] && source_config="$SCRIPT_DIR/bootstrap.conf"
[[ -f "$source_config" ]] || fail "missing source config: $source_config"

if [[ "$MODE" == "tls" ]]; then
    [[ -r "/etc/letsencrypt/live/$DOMAIN/fullchain.pem" ]] \
        || fail "missing TLS certificate for $DOMAIN; deploy bootstrap mode and issue it first"
    [[ -r "/etc/letsencrypt/live/$DOMAIN/privkey.pem" ]] \
        || fail "missing TLS private key for $DOMAIN; deploy bootstrap mode and issue it first"
    [[ -r /etc/letsencrypt/options-ssl-nginx.conf ]] \
        || fail "missing /etc/letsencrypt/options-ssl-nginx.conf"
    [[ -r /etc/letsencrypt/ssl-dhparams.pem ]] \
        || fail "missing /etc/letsencrypt/ssl-dhparams.pem"
    [[ -f "$SCRIPT_DIR/certbot-deploy-hook.sh" ]] \
        || fail "missing Certbot deploy hook: $SCRIPT_DIR/certbot-deploy-hook.sh"
    [[ "$CERTBOT_DEPLOY_HOOK" == /* ]] || fail "Certbot deploy-hook path must be absolute"
fi

printf 'Checking Relay upstream before changing Nginx ...\n'
[[ "$(curl --fail --silent --show-error --noproxy '*' http://127.0.0.1:8851/health)" == "OK" ]] \
    || fail "Relay upstream health check failed"

release_dir="$SITE_ROOT/releases/$RELEASE_ID"
current_link="$SITE_ROOT/current"
original_dir="$SITE_ROOT/original"
managed_marker="$SITE_ROOT/.remote-manager-managed"

[[ ! -e "$release_dir" ]] || fail "release already exists: $release_dir"

if [[ -e "$SITE_ROOT" && ! -f "$managed_marker" ]]; then
    fail "$SITE_ROOT already exists but is not managed by this deployment"
fi

install -d -m 0755 "$SITE_ROOT/releases" "$original_dir" /var/www/letsencrypt/.well-known/acme-challenge
touch "$managed_marker"
install -d -m 0755 "$release_dir"
install -m 0644 "$source_config" "$release_dir/relay.conf"
install -m 0755 "$SCRIPT_DIR/verify.sh" "$release_dir/verify.sh"
install -m 0755 "$SCRIPT_DIR/rollback.sh" "$release_dir/rollback.sh"
if [[ "$MODE" == "tls" ]]; then
    install -m 0755 "$SCRIPT_DIR/certbot-deploy-hook.sh" "$release_dir/certbot-deploy-hook.sh"
fi
printf '%s\n' "$MODE" >"$release_dir/MODE"

previous_release=""
if [[ -L "$current_link" ]]; then
    previous_target="$(readlink "$current_link")"
    case "$previous_target" in
        "$SITE_ROOT"/releases/*)
            previous_release="${previous_target##*/}"
            ;;
        *)
            fail "refusing to replace unmanaged current link: $previous_target"
            ;;
    esac
elif [[ -e "$current_link" ]]; then
    fail "current path exists and is not a symlink: $current_link"
fi

if [[ -n "$previous_release" ]]; then
    printf '%s\n' "$previous_release" >"$release_dir/PREVIOUS_RELEASE"
fi

restore_enabled_site() {
    local original_kind
    original_kind="$(<"$original_dir/KIND")"
    case "$original_kind" in
        missing)
            rm -f -- "$ENABLED_SITE"
            ;;
        symlink)
            local temp_link
            temp_link="$ENABLED_SITE.restore.$$"
            ln -s "$(<"$original_dir/TARGET")" "$temp_link"
            mv -Tf -- "$temp_link" "$ENABLED_SITE"
            ;;
        file)
            local temp_file
            temp_file="$ENABLED_SITE.restore.$$"
            install -m 0644 "$original_dir/FILE" "$temp_file"
            mv -Tf -- "$temp_file" "$ENABLED_SITE"
            ;;
        *)
            fail "unknown original enabled-site state: $original_kind"
            ;;
    esac
}

enabled_site_matches_original() {
    local original_kind
    original_kind="$(<"$original_dir/KIND")"
    case "$original_kind" in
        missing)
            [[ ! -e "$ENABLED_SITE" && ! -L "$ENABLED_SITE" ]]
            ;;
        symlink)
            [[ -L "$ENABLED_SITE" && "$(readlink "$ENABLED_SITE")" == "$(<"$original_dir/TARGET")" ]]
            ;;
        file)
            [[ -f "$ENABLED_SITE" && ! -L "$ENABLED_SITE" ]] \
                && cmp -s "$ENABLED_SITE" "$original_dir/FILE"
            ;;
        *)
            return 1
            ;;
    esac
}

switch_current() {
    local target_release="$1"
    local temp_link="$SITE_ROOT/.current.$$"
    ln -s "$SITE_ROOT/releases/$target_release" "$temp_link"
    mv -Tf -- "$temp_link" "$current_link"
}

restore_previous() {
    printf 'Restoring previous Nginx site configuration ...\n' >&2
    if [[ -n "$previous_release" ]]; then
        switch_current "$previous_release"
    else
        rm -f -- "$current_link"
        restore_enabled_site
    fi
    nginx -t >/dev/null 2>&1 && systemctl reload "$NGINX_SERVICE" || true
}

if [[ ! -f "$original_dir/KIND" ]]; then
    if [[ -L "$ENABLED_SITE" ]]; then
        printf 'symlink\n' >"$original_dir/KIND"
        readlink "$ENABLED_SITE" >"$original_dir/TARGET"
    elif [[ -f "$ENABLED_SITE" ]]; then
        printf 'file\n' >"$original_dir/KIND"
        install -m 0644 "$ENABLED_SITE" "$original_dir/FILE"
    elif [[ -e "$ENABLED_SITE" ]]; then
        fail "enabled site exists but is neither a regular file nor a symlink: $ENABLED_SITE"
    else
        printf 'missing\n' >"$original_dir/KIND"
    fi
elif [[ ! -L "$ENABLED_SITE" || "$(readlink "$ENABLED_SITE")" != "$SITE_ROOT/current/relay.conf" ]]; then
    if [[ -L "$current_link" ]] || ! enabled_site_matches_original; then
        fail "$ENABLED_SITE changed outside this deployment; refusing to overwrite it"
    fi
fi

switch_current "$RELEASE_ID"

if [[ ! -L "$ENABLED_SITE" || "$(readlink "$ENABLED_SITE")" != "$SITE_ROOT/current/relay.conf" ]]; then
    temp_enabled="$ENABLED_SITE.new.$$"
    ln -s "$SITE_ROOT/current/relay.conf" "$temp_enabled"
    mv -Tf -- "$temp_enabled" "$ENABLED_SITE"
fi

nginx_test_output="$(mktemp)"
trap 'rm -f "$nginx_test_output"' EXIT
if ! nginx -t >"$nginx_test_output" 2>&1; then
    cat "$nginx_test_output" >&2
    restore_previous
    fail "nginx -t rejected release $RELEASE_ID"
fi
cat "$nginx_test_output"

if grep -Fq "conflicting server name \"$DOMAIN\"" "$nginx_test_output"; then
    restore_previous
    fail "another enabled Nginx site already owns $DOMAIN"
fi

if ! systemctl reload "$NGINX_SERVICE"; then
    restore_previous
    fail "Nginx reload failed"
fi

if ! "$release_dir/verify.sh" --mode "$MODE" --domain "$DOMAIN"; then
    restore_previous
    fail "release verification failed; previous configuration was restored"
fi

if [[ "$MODE" == "tls" ]]; then
    hook_dir="${CERTBOT_DEPLOY_HOOK%/*}"
    hook_temp="$CERTBOT_DEPLOY_HOOK.new.$$"
    if ! install -d -m 0755 "$hook_dir" \
        || ! install -m 0755 "$release_dir/certbot-deploy-hook.sh" "$hook_temp" \
        || ! mv -Tf -- "$hook_temp" "$CERTBOT_DEPLOY_HOOK"; then
        rm -f -- "$hook_temp"
        restore_previous
        fail "failed to install Certbot deploy hook"
    fi
fi

printf 'Activated Nginx release %s (%s).\n' "$RELEASE_ID" "$MODE"
if [[ -n "$previous_release" ]]; then
    printf 'Rollback target: %s\n' "$previous_release"
else
    printf 'Rollback target: original sites-enabled state\n'
fi
