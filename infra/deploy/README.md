# Deploy releases to the OCI VM

The `CI and releases` GitHub Actions workflow publishes a Linux ARM64 archive
and SHA-256 checksums after a successful push to `main`. The OCI VM checks the
public GitHub Releases API every five minutes. It selects the newest published
main release by workflow run number.

The updater verifies the archive, runs the candidate server against the
existing database on a second loopback port, and checks the explorer and
interpreter. It then replaces the server binary and restarts the existing
systemd service. If the new service fails its health check, the updater
restores the previous binary. A rejected release is skipped until a newer
release is available. There can be a brief interruption during the restart.

## Install or update the updater

From the repository root, enter `nix-shell` and use the address of the existing
OCI instance. SSH access as `ubuntu` with a verified host key is required for
this installation.

```sh
export TF_VAR_vm_ip="$(tofu -chdir=infra/oci output -raw public_ip)"
tofu -chdir=infra/deploy init
tofu -chdir=infra/deploy apply
```

The initial installation records the latest published main release as a
baseline and keeps the existing binary. Subsequent releases are deployed
automatically. The VM uses outbound HTTPS and needs no GitHub or OCI token.
The OCI stack owns the VM and the Cloudflare stack owns the public hostname.

## Monitor deployments

On the VM:

```sh
systemctl list-timers overpass-deploy.timer
sudo journalctl -u overpass-deploy.service -n 50 --no-pager
sudo cat /var/lib/overpass-deploy/release.json
```

Use `sudo systemctl start overpass-deploy.service` to check for a release
immediately. To pause automatic deployments, use
`sudo systemctl disable --now overpass-deploy.timer`. Re-enable it with
`sudo systemctl enable --now overpass-deploy.timer`.
