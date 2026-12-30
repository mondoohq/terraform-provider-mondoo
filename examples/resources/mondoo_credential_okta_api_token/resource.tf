variable "okta_api_token" {
  description = "Okta API token"
  type        = string
  sensitive   = true
}

provider "mondoo" {
  space = "hungry-poet-123456"
}

# Store the Okta API token in Mondoo
resource "mondoo_credential_okta_api_token" "example" {
  name      = "Okta API token"
  domain    = "dev-123456.okta.com"
  api_token = var.okta_api_token
}

# Use the credential in an integration
resource "mondoo_integration_okta" "example" {
  name           = "Okta Integration"
  credential_mrn = mondoo_credential_okta_api_token.example.mrn
}
