#!/usr/bin/env bash
set -Eeuo pipefail
cd "$(dirname "$0")"

tar -cf - deploy.py overpass-deploy.service overpass-deploy.timer |
    ssh -o BatchMode=yes -o StrictHostKeyChecking=yes "ubuntu@${OVERPASS_VM_IP:?}" '
        set -eu
        work=$(mktemp -d)
        trap '\''rm -rf "$work"'\'' EXIT
        tar -xf - -C "$work"
        sudo install -d -m 0755 /usr/local/libexec
        sudo install -d -m 0700 /var/lib/overpass-deploy
        sudo install -m 0755 "$work/deploy.py" /usr/local/libexec/overpass-deploy.py
        sudo install -m 0644 "$work/overpass-deploy.service" "$work/overpass-deploy.timer" /etc/systemd/system/
        sudo python3 /usr/local/libexec/overpass-deploy.py --initialize
        sudo systemctl daemon-reload
        sudo systemctl enable overpass-deploy.timer
        sudo systemctl restart overpass-deploy.timer
    '
