terraform {
  required_version = ">= 1.5.0"

  required_providers {
    cloudflare = {
      source  = "cloudflare/cloudflare"
      version = "~> 5.30.0"
    }
  }
}

provider "cloudflare" {}

variable "zone" {
  description = "An active Cloudflare DNS zone, for example example.com."
  type        = string
}

variable "subdomain" {
  description = "The DNS label for the Overpass explorer and API."
  type        = string
  default     = "overpass"

  validation {
    condition     = can(regex("^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$", var.subdomain))
    error_message = "Enter one lowercase DNS label, for example overpass."
  }
}

variable "vm_ip" {
  description = "Public IPv4 address from the OCI stack's public_ip output."
  type        = string

  validation {
    condition     = can(cidrnetmask("${var.vm_ip}/32"))
    error_message = "Enter the OCI instance's IPv4 address."
  }
}

variable "access_allow_emails" {
  description = "Cloudflare Access allowlist. An empty set publishes the endpoint publicly."
  type        = set(string)
  default     = []
}

data "cloudflare_zones" "selected" {
  name   = var.zone
  status = "active"

  lifecycle {
    postcondition {
      condition     = length(self.result) == 1
      error_message = "The API token must be able to read exactly one active zone with this name."
    }
  }
}

locals {
  zone_id    = one(data.cloudflare_zones.selected.result[*].id)
  account_id = one(data.cloudflare_zones.selected.result[*].account.id)
  hostname   = "${var.subdomain}.${var.zone}"
}

resource "cloudflare_zero_trust_tunnel_cloudflared" "overpass" {
  account_id = local.account_id
  name       = "overpass-sydney"
  config_src = "cloudflare"
}

resource "cloudflare_zero_trust_tunnel_cloudflared_config" "overpass" {
  account_id = local.account_id
  tunnel_id  = cloudflare_zero_trust_tunnel_cloudflared.overpass.id

  config = {
    ingress = [
      {
        hostname = local.hostname
        service  = "http://127.0.0.1:8080"
      },
      { service = "http_status:404" },
    ]
  }
}

resource "cloudflare_zero_trust_access_policy" "overpass" {
  count = length(var.access_allow_emails) == 0 ? 0 : 1

  account_id = local.account_id
  name       = "Overpass ${local.hostname} allowed users"
  decision   = "allow"
  include    = [for email in var.access_allow_emails : { email = { email = email } }]
}

resource "cloudflare_zero_trust_access_application" "overpass" {
  count = length(var.access_allow_emails) == 0 ? 0 : 1

  account_id = local.account_id
  name       = "Overpass ${local.hostname}"
  type       = "self_hosted"
  domain     = local.hostname
  policies = [
    {
      id         = cloudflare_zero_trust_access_policy.overpass[0].id
      precedence = 1
    },
  ]
}

# Changing the connector package or unit reapplies it over SSH. The OCI stack
# owns the VM and its boot volume.
resource "terraform_data" "connector" {
  triggers_replace = {
    vm_ip     = var.vm_ip
    tunnel_id = cloudflare_zero_trust_tunnel_cloudflared.overpass.id
    installer = filesha256("${path.module}/install-connector.sh")
    deployer  = filesha256("${path.module}/deploy-connector.py")
  }

  depends_on = [cloudflare_zero_trust_tunnel_cloudflared_config.overpass]

  provisioner "local-exec" {
    command     = "python3 deploy-connector.py"
    working_dir = path.module
    environment = {
      OVERPASS_VM_IP        = var.vm_ip
      CLOUDFLARE_ACCOUNT_ID = local.account_id
      CLOUDFLARE_TUNNEL_ID  = cloudflare_zero_trust_tunnel_cloudflared.overpass.id
    }
  }
}

resource "cloudflare_dns_record" "overpass" {
  zone_id = local.zone_id
  name    = local.hostname
  type    = "CNAME"
  content = "${cloudflare_zero_trust_tunnel_cloudflared.overpass.id}.cfargotunnel.com"
  proxied = true
  ttl     = 1

  depends_on = [terraform_data.connector, cloudflare_zero_trust_access_application.overpass]
}

output "url" {
  value = "https://${cloudflare_dns_record.overpass.name}"
}
