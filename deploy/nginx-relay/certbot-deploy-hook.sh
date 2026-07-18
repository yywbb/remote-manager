#!/usr/bin/env bash

set -Eeuo pipefail

DOMAIN="${REMOTE_MANAGER_RELAY_DOMAIN:-relay.svc.lanchihub.com}"
NGINX_SERVICE="${REMOTE_MANAGER_NGINX_SERVICE:-nginx}"

domain_was_renewed="false"
for renewed_domain in ${RENEWED_DOMAINS:-}; do
    if [[ "$renewed_domain" == "$DOMAIN" ]]; then
        domain_was_renewed="true"
        break
    fi
done

if [[ "$domain_was_renewed" != "true" ]]; then
    exit 0
fi

nginx -t
systemctl reload "$NGINX_SERVICE"
