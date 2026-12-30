variable "client_id" {
  description = "Client ID of the Falcon API client"
  type        = string
}

variable "client_secret" {
  description = "Client secret of the Falcon API client"
  type        = string
  sensitive   = true
}

provider "mondoo" {
  space = "hungry-poet-123456"
}

# Store the CrowdStrike Falcon API client in Mondoo
resource "mondoo_credential_crowdstrike" "example" {
  name          = "CrowdStrike Falcon API client"
  client_id     = var.client_id
  client_secret = var.client_secret

  # The region is detected if you leave this out
  # base_url = "us-2"
}
