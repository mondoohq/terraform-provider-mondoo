variable "tenant_id" {
  description = "The Azure Active Directory Tenant ID"
  type        = string
}

variable "client_id" {
  description = "The Azure Application (Client) ID"
  type        = string
}

variable "client_secret" {
  description = "The Azure Application Client Secret"
  type        = string
  sensitive   = true
}

provider "mondoo" {
  space = "hungry-poet-123456"
}

# Store the client secret in Mondoo
resource "mondoo_credential_entra_client_secret" "example" {
  name          = "Intune client secret"
  tenant_id     = var.tenant_id
  client_id     = var.client_id
  client_secret = var.client_secret
}

# Set up the Intune integration
resource "mondoo_integration_ms_intune" "intune_integration" {
  name           = "Intune Integration"
  credential_mrn = mondoo_credential_entra_client_secret.example.mrn
}
