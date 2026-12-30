variable "shodan_api_key" {
  description = "Shodan API key"
  type        = string
  sensitive   = true
}

provider "mondoo" {
  space = "hungry-poet-123456"
}

# Store the Shodan API key in Mondoo
resource "mondoo_credential_shodan_api_key" "example" {
  name    = "Shodan API key"
  api_key = var.shodan_api_key
}
