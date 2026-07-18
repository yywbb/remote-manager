#!/usr/bin/env bash

set -Eeuo pipefail

DOMAIN="relay.svc.lanchihub.com"
MODE="tls"
UPSTREAM_URL="http://127.0.0.1:8851"
CONNECT_ADDRESS="127.0.0.1"

usage() {
    printf 'Usage: %s [--mode bootstrap|tls] [--domain DOMAIN] [--connect-address IP]\n' "$0"
}

fail() {
    printf 'ERROR: %s\n' "$*" >&2
    exit 1
}

while (($# > 0)); do
    case "$1" in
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
        --connect-address)
            (($# >= 2)) || fail "--connect-address requires a value"
            CONNECT_ADDRESS="$2"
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

[[ "$MODE" == "bootstrap" || "$MODE" == "tls" ]] || fail "mode must be bootstrap or tls"
command -v curl >/dev/null 2>&1 || fail "curl is required"
if [[ "$MODE" == "tls" ]]; then
    for command_name in nginx openssl readlink; do
        command -v "$command_name" >/dev/null 2>&1 || fail "$command_name is required in TLS mode"
    done
fi

tmp_dir="$(mktemp -d)"
trap 'rm -rf "$tmp_dir"' EXIT

expect_body() {
    local expected="$1"
    shift
    local actual=""
    local attempt
    for ((attempt = 1; attempt <= 10; attempt++)); do
        if actual="$(curl --fail --silent --show-error "$@")" \
            && [[ "$actual" == "$expected" ]]; then
            return 0
        fi
        sleep 1
    done
    printf 'Last response body: %.200s\n' "$actual" >&2
    return 1
}

printf 'Checking Relay upstream %s/health ...\n' "$UPSTREAM_URL"
expect_body "OK" "$UPSTREAM_URL/health" || fail "Relay upstream health check failed"

if [[ "$MODE" == "bootstrap" ]]; then
    printf 'Checking bootstrap HTTP site ...\n'
    expect_body "OK" --noproxy '*' --resolve "$DOMAIN:80:$CONNECT_ADDRESS" "http://$DOMAIN/health" \
        || fail "bootstrap health check failed"

    metrics_status="$(curl --silent --show-error --output /dev/null --write-out '%{http_code}' \
        --noproxy '*' --resolve "$DOMAIN:80:$CONNECT_ADDRESS" "http://$DOMAIN/metrics")"
    [[ "$metrics_status" == "403" ]] || fail "bootstrap /metrics returned $metrics_status, expected 403"

    printf 'Bootstrap verification passed.\n'
    exit 0
fi

printf 'Active enabled site: '
readlink -f /etc/nginx/sites-enabled/remote-manager-relay.conf || true
printf 'Nginx server_name entries for %s: ' "$DOMAIN"
nginx -T 2>/dev/null | grep -Fc "server_name $DOMAIN;" || true
printf 'Certificate currently served for %s:\n' "$DOMAIN"
openssl s_client -connect "$CONNECT_ADDRESS:443" -servername "$DOMAIN" </dev/null 2>/dev/null \
    | openssl x509 -noout -subject -ext subjectAltName || true

printf 'Checking HTTPS health and certificate ...\n'
expect_body "OK" --noproxy '*' --resolve "$DOMAIN:443:$CONNECT_ADDRESS" "https://$DOMAIN/health" \
    || fail "HTTPS health or certificate verification failed"

redirect_headers="$tmp_dir/redirect.headers"
curl --silent --show-error --output /dev/null --dump-header "$redirect_headers" \
    --noproxy '*' \
    --resolve "$DOMAIN:80:$CONNECT_ADDRESS" "http://$DOMAIN/health"
grep -Eq '^HTTP/[0-9.]+ 308([[:space:]]|$)' "$redirect_headers" \
    || fail "HTTP endpoint did not return 308"
grep -Eiq "^location: https://$DOMAIN/health([[:space:]]|$)" "$redirect_headers" \
    || fail "HTTP endpoint did not redirect to the expected HTTPS URL"

for path in /metrics /metrics/; do
    metrics_status="$(curl --silent --show-error --output /dev/null --write-out '%{http_code}' \
        --noproxy '*' --resolve "$DOMAIN:443:$CONNECT_ADDRESS" "https://$DOMAIN$path")"
    [[ "$metrics_status" == "403" ]] \
        || fail "HTTPS $path returned $metrics_status, expected 403"
done

printf 'Checking WebSocket upgrade path ...\n'
websocket_headers="$tmp_dir/websocket.headers"
set +e
curl --silent --show-error --http1.1 --max-time 2 --output /dev/null \
    --dump-header "$websocket_headers" \
    --noproxy '*' \
    --resolve "$DOMAIN:443:$CONNECT_ADDRESS" \
    --header 'Connection: Upgrade' \
    --header 'Upgrade: websocket' \
    --header 'Sec-WebSocket-Version: 13' \
    --header 'Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==' \
    "https://$DOMAIN/ws/client"
websocket_rc=$?
set -e

# Curl normally times out because the Relay keeps the upgraded connection open
# while it waits for the first authentication message. The 101 response is the
# authoritative result; the post-upgrade curl exit code is only diagnostic.
printf 'WebSocket curl exit code after upgrade: %s\n' "$websocket_rc"
grep -Eq '^HTTP/[0-9.]+ 101([[:space:]]|$)' "$websocket_headers" \
    || fail "WebSocket endpoint did not return 101 Switching Protocols"

printf 'TLS proxy verification passed.\n'
