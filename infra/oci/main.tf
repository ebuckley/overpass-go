terraform {
  required_version = ">= 1.5.0"

  required_providers {
    oci = {
      source  = "oracle/oci"
      version = "~> 8.29.0"
    }
  }
}

provider "oci" {
  region = "ap-sydney-1"
}

variable "tenancy_ocid" {
  description = "OCID of the tenancy with Sydney as its home region."
  type        = string
}

variable "compartment_ocid" {
  description = "Compartment for the stack resources. Defaults to the tenancy root."
  type        = string
  default     = null
}

variable "ssh_public_key" {
  description = "OpenSSH public key for the Ubuntu administrator."
  type        = string

  validation {
    condition     = can(regex("^(ssh-ed25519|ssh-rsa|ecdsa-sha2-nistp(256|384|521)) [A-Za-z0-9+/=]+( [^\r\n]*)?$", trimspace(var.ssh_public_key)))
    error_message = "Enter a single OpenSSH public key."
  }
}

variable "ssh_source_cidr" {
  description = "The administrator's public IPv4 address in CIDR notation, with a /32 prefix."
  type        = string

  validation {
    condition     = can(cidrnetmask(var.ssh_source_cidr)) && endswith(var.ssh_source_cidr, "/32")
    error_message = "Enter a single IPv4 address with a /32 prefix."
  }
}

variable "image_ocid" {
  description = "OCI Ubuntu 24.04 ARM platform image in Sydney."
  type        = string
  # Canonical-Ubuntu-24.04-aarch64-2026.09.18-0
  default = "ocid1.image.oc1.ap-sydney-1.aaaaaaaabtl4ncr2wrha5krfzl3etb66rpegvolpjgudr7nzvkkojpx33spa"
}

locals {
  compartment_ocid = coalesce(var.compartment_ocid, var.tenancy_ocid)
  tags             = { project = "overpass-go" }
}

data "oci_identity_region_subscriptions" "tenancy" {
  tenancy_id = var.tenancy_ocid
}

data "oci_identity_availability_domains" "sydney" {
  compartment_id = var.tenancy_ocid
}

resource "oci_core_vcn" "overpass" {
  compartment_id = local.compartment_ocid
  cidr_blocks    = ["10.42.0.0/16"]
  display_name   = "overpass-vcn"
  dns_label      = "overpass"
  freeform_tags  = local.tags

  lifecycle {
    precondition {
      condition = anytrue([
        for region in data.oci_identity_region_subscriptions.tenancy.region_subscriptions :
        region.is_home_region && region.region_name == "ap-sydney-1"
      ])
      error_message = "This Always Free stack requires Sydney (ap-sydney-1) as the tenancy home region."
    }
  }
}

resource "oci_core_internet_gateway" "overpass" {
  compartment_id = local.compartment_ocid
  vcn_id         = oci_core_vcn.overpass.id
  display_name   = "overpass-internet"
  freeform_tags  = local.tags
}

resource "oci_core_route_table" "overpass" {
  compartment_id = local.compartment_ocid
  vcn_id         = oci_core_vcn.overpass.id
  display_name   = "overpass-public"
  freeform_tags  = local.tags

  route_rules {
    destination       = "0.0.0.0/0"
    destination_type  = "CIDR_BLOCK"
    network_entity_id = oci_core_internet_gateway.overpass.id
  }
}

resource "oci_core_security_list" "overpass" {
  compartment_id = local.compartment_ocid
  vcn_id         = oci_core_vcn.overpass.id
  display_name   = "overpass-ssh"
  freeform_tags  = local.tags

  ingress_security_rules {
    protocol    = "6"
    source      = var.ssh_source_cidr
    source_type = "CIDR_BLOCK"

    tcp_options {
      min = 22
      max = 22
    }
  }

  # IPv4 path MTU discovery.
  ingress_security_rules {
    protocol    = "1"
    source      = "0.0.0.0/0"
    source_type = "CIDR_BLOCK"

    icmp_options {
      type = 3
      code = 4
    }
  }

  egress_security_rules {
    protocol         = "all"
    destination      = "0.0.0.0/0"
    destination_type = "CIDR_BLOCK"
  }
}

resource "oci_core_subnet" "overpass" {
  compartment_id             = local.compartment_ocid
  vcn_id                     = oci_core_vcn.overpass.id
  cidr_block                 = "10.42.1.0/24"
  display_name               = "overpass-public"
  dns_label                  = "public"
  prohibit_public_ip_on_vnic = false
  route_table_id             = oci_core_route_table.overpass.id
  security_list_ids          = [oci_core_security_list.overpass.id]
  freeform_tags              = local.tags
}

resource "oci_core_instance" "overpass" {
  availability_domain = one(data.oci_identity_availability_domains.sydney.availability_domains).name
  compartment_id      = local.compartment_ocid
  display_name        = "overpass-sydney"
  shape               = "VM.Standard.A1.Flex"
  freeform_tags       = local.tags

  shape_config {
    ocpus         = 2
    memory_in_gbs = 12
  }

  create_vnic_details {
    subnet_id        = oci_core_subnet.overpass.id
    assign_public_ip = true
  }

  source_details {
    source_type             = "image"
    source_id               = var.image_ocid
    boot_volume_size_in_gbs = 100
    boot_volume_vpus_per_gb = 10
  }

  metadata = {
    ssh_authorized_keys = trimspace(var.ssh_public_key)
    user_data           = filebase64("${path.module}/cloud-init.yaml")
  }
}

output "instance_id" {
  value = oci_core_instance.overpass.id
}

output "public_ip" {
  value = oci_core_instance.overpass.public_ip
}
