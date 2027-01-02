variable "api_token" {
  description = "API token of a SentinelOne service user"
  type        = string
  sensitive   = true
}

provider "mondoo" {
  space = "hungry-poet-123456"
}

# Store the SentinelOne API token in Mondoo
resource "mondoo_credential_sentinelone" "example" {
  name      = "SentinelOne API token"
  host      = "https://domain.sentinelone.net"
  api_token = var.api_token
}

# Set up the SentinelOne integration
resource "mondoo_integration_sentinel_one" "example" {
  name           = "SentinelOne Integration"
  account        = "Your Account"
  credential_mrn = mondoo_credential_sentinelone.example.mrn
}
