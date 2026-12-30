
variable "auto_close_tickets" {
  description = "The AzureDevops AutoCloseTickets"
  type        = bool
}
variable "auto_create_tickets" {
  description = "The AzureDevops AutoCreateTickets"
  type        = bool
}
variable "default_project_name" {
  description = "The AzureDevops DefaultProjectName"
  type        = string
  default     = null
}
variable "organization_url" {
  description = "The AzureDevops OrganizationUrl"
  type        = string
}
variable "client_secret" {
  description = "Client secret of the Microsoft Entra ID app registration"
  type        = string
  sensitive   = true
}

# Store the client secret in Mondoo
resource "mondoo_credential_entra_client_secret" "example" {
  name          = "Azure DevOps client secret"
  tenant_id     = "00000000-0000-0000-0000-000000000000"
  client_id     = "11111111-1111-1111-1111-111111111111"
  client_secret = var.client_secret
}

provider "mondoo" {
  space = "hungry-poet-123456"
}

# Set up the AzureDevops integration
resource "mondoo_integration_azure_devops" "example" {
  name                 = "AzureDevops Integration"
  credential_mrn       = mondoo_credential_entra_client_secret.example.mrn
  auto_close_tickets   = var.auto_close_tickets
  auto_create_tickets  = var.auto_create_tickets
  default_project_name = var.default_project_name
  organization_url     = var.organization_url
}
