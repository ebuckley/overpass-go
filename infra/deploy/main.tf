terraform {
  required_version = ">= 1.5.0"
}

variable "vm_ip" {
  description = "Public IPv4 address from the OCI stack's public_ip output."
  type        = string

  validation {
    condition     = can(cidrnetmask("${var.vm_ip}/32"))
    error_message = "Enter the OCI instance's IPv4 address."
  }
}

# Install the release updater on the existing VM over SSH.
resource "terraform_data" "release_updater" {
  triggers_replace = {
    vm_ip     = var.vm_ip
    installer = filesha256("${path.module}/install.sh")
    updater   = filesha256("${path.module}/deploy.py")
    service   = filesha256("${path.module}/overpass-deploy.service")
    timer     = filesha256("${path.module}/overpass-deploy.timer")
  }

  provisioner "local-exec" {
    command     = "bash install.sh"
    working_dir = path.module
    environment = {
      OVERPASS_VM_IP = var.vm_ip
    }
  }
}
