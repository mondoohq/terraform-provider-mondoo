variable "sentinelone_api_token" {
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
  host      = "https://example.sentinelone.net"
  api_token = var.sentinelone_api_token
}
