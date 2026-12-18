#!/usr/bin/env python3
"""Install the Cloudflare connector and send its token over SSH stdin."""

import json
import os
from pathlib import Path
import shlex
import subprocess
import urllib.request


START_CONNECTOR = """
set -euo pipefail
token_file=$(mktemp /etc/overpass-tunnel/token.XXXXXX)
trap 'rm -f -- "$token_file"' EXIT
cat > "$token_file"
test -s "$token_file"
mv -T -- "$token_file" /etc/overpass-tunnel/token
systemctl daemon-reload
systemctl enable cloudflared-overpass.service
systemctl restart cloudflared-overpass.service
for attempt in {1..30}; do
    if curl -fs --max-time 2 http://127.0.0.1:20241/ready >/dev/null; then
        echo 'Cloudflare Tunnel is connected.'
        exit 0
    fi
    sleep 2
done
journalctl -u cloudflared-overpass.service -n 15 --no-pager
exit 1
"""


def tunnel_token():
    account = os.environ["CLOUDFLARE_ACCOUNT_ID"]
    tunnel = os.environ["CLOUDFLARE_TUNNEL_ID"]
    url = f"https://api.cloudflare.com/client/v4/accounts/{account}/cfd_tunnel/{tunnel}/token"
    request = urllib.request.Request(
        url, headers={"Authorization": f"Bearer {os.environ['CLOUDFLARE_API_TOKEN']}"}
    )
    with urllib.request.urlopen(request, timeout=20) as response:
        result = json.load(response)
    if not result.get("success") or not isinstance(result.get("result"), str):
        raise RuntimeError("Cloudflare did not return a connector token")
    return result["result"].encode()


def main():
    ssh = [
        "ssh", "-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=yes",
        "-o", "ConnectTimeout=10", f"ubuntu@{os.environ['OVERPASS_VM_IP']}",
    ]
    token = tunnel_token()
    installer = Path(__file__).with_name("install-connector.sh").read_bytes()
    subprocess.run([*ssh, "sudo /bin/bash -s"], input=installer, check=True)
    subprocess.run(
        [*ssh, f"sudo /bin/bash -c {shlex.quote(START_CONNECTOR)}"],
        input=token,
        check=True,
    )


if __name__ == "__main__":
    main()
