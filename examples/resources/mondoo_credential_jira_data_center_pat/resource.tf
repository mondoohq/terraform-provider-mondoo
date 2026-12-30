variable "jira_token" {
  description = "Jira personal access token"
  type        = string
  sensitive   = true
}

provider "mondoo" {
  space = "hungry-poet-123456"
}

# Store the Jira Data Center personal access token in Mondoo
resource "mondoo_credential_jira_data_center_pat" "example" {
  name  = "Jira Data Center personal access token"
  host  = "https://jira.example.com"
  token = var.jira_token
}
