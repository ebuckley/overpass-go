# Overpass on OCI

This stack uses one Ubuntu 24.04 ARM instance in `ap-sydney-1` with two A1
OCPUs, 12 GB of memory, and a 100 GB Balanced boot volume. Sydney must be the
tenancy's home region. Check the tenancy's remaining Always Free compute and
block storage before applying. [Oracle Always Free resources](https://docs.oracle.com/en-us/iaas/Content/FreeTier/freetier_topic-Always_Free_Resources.htm)

The instance has an ephemeral public IPv4 address. The subnet allows SSH
from one administrator IPv4 address. Cloudflare Tunnel can connect to
Overpass on `127.0.0.1:8080` without an inbound HTTP rule.

## Provision

Run these commands from the repository root. `nix-shell` also opens the
development shell.

```sh
nix develop
oci session authenticate --region ap-sydney-1 --profile-name OVERPASS
export OCI_AUTH=SecurityToken
export OCI_CONFIG_FILE_PROFILE=OVERPASS
```

Create `infra/oci/local.auto.tfvars.json` with the tenancy OCID from the local
OCI profile, your OpenSSH public key, and your public IPv4 address as a `/32`.
The stack uses the tenancy root compartment by default. Set `compartment_ocid`
to use a different compartment.

```sh
tofu -chdir=infra/oci init
tofu -chdir=infra/oci plan -out=overpass.tfplan
tofu -chdir=infra/oci apply overpass.tfplan
tofu -chdir=infra/oci output -raw public_ip
```

Keep `infra/oci/terraform.tfstate` where you can recover it. Use that state for
later changes to the same VM.

## Install the service

Wait for `sudo cloud-init status --wait` over SSH as `ubuntu`. Cloud-init
enables the `overpass-server` unit and creates `/var/lib/overpass`. The commands
below install its binary and database, then start the service.

From the repository root, substitute the public IP and the database you want
to serve. `rsync --partial` lets you resume an interrupted upload.

```sh
host=ubuntu@INSTANCE_IP
database=nz.osm.pbf.v4.db
mkdir -p bin
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -o bin/overpass-server ./cmd/overpass-server
rsync --partial bin/overpass-server "$host:overpass-server"
rsync --partial "$database" "$host:overpass-data.db"
ssh "$host" 'sudo install -m 0755 overpass-server /usr/local/bin/overpass-server &&
  chmod 0644 overpass-data.db &&
  sudo mv overpass-data.db /var/lib/overpass/data.db &&
  sudo systemctl restart overpass-server'
ssh "$host" 'curl -fsS http://127.0.0.1:8080/'
```

Use the [Cloudflare stack](../cloudflare/README.md) to install and configure
the connector on this VM and publish the service over HTTPS.

Use the [release deployment stack](../deploy/README.md) to install new
server binaries automatically after successful GitHub Actions builds.
