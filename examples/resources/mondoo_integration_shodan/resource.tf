variable "shodan_token" {
  description = "The Shodan Token"
  type        = string
  sensitive   = true
}

provider "mondoo" {
  space = "hungry-poet-123456"
}

# Store the Shodan API key in Mondoo
resource "mondoo_credential_shodan_api_key" "example" {
  name    = "Shodan API key"
  api_key = var.shodan_token
}

# Set up the Shodan integration
resource "mondoo_integration_shodan" "shodan_integration" {
  name           = "Shodan Integration"
  targets        = ["8.8.8.8", "mondoo.com", "63.192.236.0/24"]
  credential_mrn = mondoo_credential_shodan_api_key.example.mrn
}
