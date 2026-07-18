# Relay Nginx TLS deployment

This directory deploys `relay.svc.lanchihub.com` through the Nginx instance
already running on the Relay host. It adds one uniquely named site and does not
replace `/etc/nginx/nginx.conf` or any other enabled site.

The production site has these invariants:

- HTTP redirects to HTTPS with status 308, except the ACME challenge path.
- HTTPS proxies to `127.0.0.1:8851` and preserves WebSocket upgrades.
- HTTPS accepts deployment requests up to 512 MiB.
- `/metrics` and `/metrics/` return 403 on both HTTP and HTTPS.
- `/health` remains public for health checks.
- Every activation runs `nginx -t`, reloads Nginx, and verifies health, TLS,
  redirect, metrics blocking, and a WebSocket `101` response.

## Prerequisites

Before the first change, verify all of the following:

1. `relay.svc.lanchihub.com` resolves to `47.93.156.119`.
2. The Relay returns exactly `OK` from `http://127.0.0.1:8851/health`.
3. Nginx is active and ports 80 and 443 are allowed by the cloud security group.
4. No other enabled Nginx site owns `relay.svc.lanchihub.com`.
5. The deployment directory has been copied to the host as an immutable bundle.
6. Certbot's `options-ssl-nginx.conf` and `ssl-dhparams.pem` files exist before
   activating TLS mode.

Do not close public port 8851 until all Agents and CLIs have migrated to HTTPS.
The Relay currently listens on all interfaces; after migration, remove the
cloud security-group rule for TCP 8851 (or reject it in the host firewall).
Nginx alone does not make that port private.

## First certificate and TLS cutover

Use an explicit, unique release ID. The bootstrap release exposes only the ACME
challenge, `/health`, and the blocked `/metrics` endpoint over HTTP:

```bash
sudo ./install.sh --mode bootstrap --release-id bootstrap-20260718T120000Z
```

Issue the first certificate with Certbot's webroot mode. This does not let
Certbot rewrite the Nginx configuration:

```bash
sudo certbot certonly --webroot \
  --webroot-path /var/www/letsencrypt \
  --domain relay.svc.lanchihub.com
```

Then activate the final TLS release:

```bash
sudo ./install.sh --mode tls --release-id tls-20260718T121000Z
```

TLS activation also installs this Certbot deploy hook:

```text
/etc/letsencrypt/renewal-hooks/deploy/remote-manager-nginx-reload
```

The hook reloads Nginx only when the renewed lineage contains
`relay.svc.lanchihub.com`, and it refuses to reload if `nginx -t` fails. Verify
the complete renewal path after installation:

```bash
sudo certbot renew \
  --cert-name relay.svc.lanchihub.com \
  --dry-run \
  --run-deploy-hooks
```

The installer stores immutable releases under:

```text
/etc/nginx/sites-available/remote-manager-relay/releases/<release-id>/
```

It atomically switches `current`, while the only added enabled-site entry is:

```text
/etc/nginx/sites-enabled/remote-manager-relay.conf
  -> /etc/nginx/sites-available/remote-manager-relay/current/relay.conf
```

On first activation, an existing object at that exact enabled-site path is
preserved under `original/`. A failed syntax check, reload, or functional
verification restores the prior release automatically.

## Verification

Run the same acceptance checks again at any time:

```bash
sudo /etc/nginx/sites-available/remote-manager-relay/current/verify.sh --mode tls
```

From a second machine, also verify the real public path rather than loopback:

```bash
curl --fail --show-error https://relay.svc.lanchihub.com/health
curl --output /dev/null --write-out '%{http_code}\n' https://relay.svc.lanchihub.com/metrics
```

Expected output is `OK` and `403`. A real CLI/Agent connection is still required
before declaring the client migration complete.

## Rollback

The default rollback restores the exact release recorded before the active one:

```bash
sudo /etc/nginx/sites-available/remote-manager-relay/current/rollback.sh
```

An explicit known-good release can be selected:

```bash
sudo /etc/nginx/sites-available/remote-manager-relay/current/rollback.sh \
  --to tls-20260718T121000Z
```

To remove the managed site and restore the original enabled-site entry:

```bash
sudo /etc/nginx/sites-available/remote-manager-relay/current/rollback.sh --original
```

Every rollback also runs `nginx -t`, reloads Nginx, and verifies a managed
target. If the target fails, the script switches back to the release that was
active when rollback began.
