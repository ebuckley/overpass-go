# Overpass Cloudflare Tunnel

This OpenTofu stack creates a remotely managed tunnel and a proxied CNAME for
one hostname. It installs `cloudflared` on the existing Ubuntu ARM64 VM over
SSH, enables its systemd service, and waits for a tunnel connection before it
creates the DNS record. The same hostname serves the explorer and API.
`deployment.auto.tfvars` selects the public hostname `overpass.ersin.nz`.

The OCI stack continues to own the VM. The tunnel forwards to
`http://127.0.0.1:8080` and connects to Cloudflare using outbound traffic.
[Cloudflare Tunnel with Terraform](https://developers.cloudflare.com/tunnel/guides/terraform/)

## Apply

Use an active Cloudflare DNS zone. Create an API token with **Cloudflare Tunnel
Edit**, **Zone Read**, and **DNS Edit** for the account and selected zone. For
private access, also grant **Access: Apps and Policies Edit** and use an
existing Cloudflare Access login method. [Cloudflare API tokens](https://developers.cloudflare.com/fundamentals/api/get-started/create-token/)

From the repository root, enter `nix-shell` and set the token in your shell.
The VM must accept SSH as `ubuntu` with the key and verified host key in your
local SSH configuration.

```sh
read -rsp 'Cloudflare API token ' CLOUDFLARE_API_TOKEN
printf '\n'
export CLOUDFLARE_API_TOKEN
export TF_VAR_vm_ip="$(tofu -chdir=infra/oci output -raw public_ip)"
```

To change the hostname or restrict access, edit `deployment.auto.tfvars`.
An empty `access_allow_emails` set allows public access.

```sh
tofu -chdir=infra/cloudflare init
tofu -chdir=infra/cloudflare plan -out=overpass.tfplan
tofu -chdir=infra/cloudflare apply overpass.tfplan
tofu -chdir=infra/cloudflare output -raw url
unset CLOUDFLARE_API_TOKEN
```

The deployment fetches the connector token at apply time and copies it over
SSH to a root-only file on the VM. Both tokens stay out of OpenTofu state.
To reinstall the connector or pick up a rotated tunnel token, apply with
`-replace=terraform_data.connector`. A change to the installer, VM address,
or tunnel ID also reapplies the connector.

The connector runs as `cloudflared-overpass.service`. Its on-VM readiness
check is `curl -fsS http://127.0.0.1:20241/ready`. [Cloudflare Tunnel observability](https://developers.cloudflare.com/tunnel/observability/)
