
variable "customer_id" {
  description = "The GoogleWorkspace CustomerId"
  type        = string
}
variable "impersonated_user_email" {
  description = "The GoogleWorkspace ImpersonatedUserEmail"
  type        = string
}
variable "service_account" {
  description = "Google Cloud service account key as JSON"
  type        = string
  sensitive   = true
}

# Store the service account key in Mondoo
resource "mondoo_credential_gcp_service_account" "example" {
  name             = "Google Workspace service account"
  credentials_json = var.service_account
}

provider "mondoo" {
  space = "hungry-poet-123456"
}

# Set up the GoogleWorkspace integration
resource "mondoo_integration_google_workspace" "example" {
  name                    = "GoogleWorkspace Integration"
  credential_mrn          = mondoo_credential_gcp_service_account.example.mrn
  customer_id             = var.customer_id
  impersonated_user_email = var.impersonated_user_email
}
