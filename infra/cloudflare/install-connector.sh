#!/usr/bin/env bash
set -euo pipefail

version=2026.12.0
checksum=d31aef9629b7cd0157baba418cb56f62ef1100e4fca4509cbb6c84ff392f7efe
package=cloudflared-linux-arm64.deb

test "$(dpkg --print-architecture)" = arm64
curl --fail --silent --show-error --max-time 5 http://127.0.0.1:8080/ >/dev/null

installed=$(dpkg-query -W -f='${Version}' cloudflared 2>/dev/null || true)
if ! dpkg --compare-versions "${installed:-0}" ge "$version"; then
    staging=$(mktemp -d)
    trap 'rm -f -- "$staging/$package"; rmdir -- "$staging"' EXIT
    curl --fail --silent --show-error --location --retry 3 \
        --max-time 120 --output "$staging/$package" \
        "https://github.com/cloudflare/cloudflared/releases/download/$version/$package"
    printf '%s  %s\n' "$checksum" "$staging/$package" | sha256sum --check
    dpkg --install "$staging/$package"
fi

install -d -m 0700 /etc/overpass-tunnel
install -m 0644 /dev/stdin /etc/systemd/system/cloudflared-overpass.service <<'UNIT'
[Unit]
Description=Cloudflare Tunnel for Overpass
Wants=network-online.target
After=network-online.target overpass-server.service

[Service]
DynamicUser=true
NoNewPrivileges=true
LoadCredential=tunnel-token:/etc/overpass-tunnel/token
ExecStart=/usr/bin/cloudflared tunnel --no-autoupdate --metrics 127.0.0.1:20241 run --token-file %d/tunnel-token
Restart=on-failure
RestartSec=5s

[Install]
WantedBy=multi-user.target
UNIT
