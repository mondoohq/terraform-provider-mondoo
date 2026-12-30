variable "password" {
  description = "Password of the Jira account"
  type        = string
  sensitive   = true
}

provider "mondoo" {
  space = "hungry-poet-123456"
}

# Store the Jira Data Center username and password in Mondoo
resource "mondoo_credential_jira_data_center_basic" "example" {
  name     = "Jira Data Center username and password"
  host     = "https://jira.example.com"
  username = "mondoo"
  password = var.password
}
