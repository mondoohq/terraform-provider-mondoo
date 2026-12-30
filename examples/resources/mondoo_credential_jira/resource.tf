variable "jira_api_token" {
  description = "Atlassian API token"
  type        = string
  sensitive   = true
}

provider "mondoo" {
  space = "hungry-poet-123456"
}

# Store the Jira Cloud API token in Mondoo
resource "mondoo_credential_jira" "example" {
  name      = "Jira Cloud API token"
  host      = "https://example.atlassian.net"
  email     = "jira.owner@example.com"
  api_token = var.jira_api_token

  # Required if the API token has scopes
  # cloud_id = "ffffffff-ffff-ffff-ffff-ffffffffffff"
}
