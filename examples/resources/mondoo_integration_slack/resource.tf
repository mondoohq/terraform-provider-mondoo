variable "slack_token" {
  description = "The Slack Token"
  type        = string
  sensitive   = true
}

provider "mondoo" {
  space = "hungry-poet-123456"
}

# Store the Slack token in Mondoo
resource "mondoo_credential_slack" "example" {
  name      = "Slack token"
  bot_token = var.slack_token
}

# Set up the Slack integration
resource "mondoo_integration_slack" "slack_integration" {
  name           = "My Slack Integration"
  credential_mrn = mondoo_credential_slack.example.mrn
}
