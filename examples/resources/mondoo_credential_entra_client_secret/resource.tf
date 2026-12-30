variable "client_secret" {
  description = "Value of the client secret"
  type        = string
  sensitive   = true
}

provider "mondoo" {
  space = "hungry-poet-123456"
}

# Store the Microsoft Entra ID client secret in Mondoo
resource "mondoo_credential_entra_client_secret" "example" {
  name          = "Microsoft Entra ID client secret"
  tenant_id     = "ffffffff-ffff-ffff-ffff-ffffffffffff"
  client_id     = "ffffffff-ffff-ffff-ffff-ffffffffffff"
  client_secret = var.client_secret
}
