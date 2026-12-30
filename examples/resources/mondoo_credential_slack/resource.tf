variable "slack_bot_token" {
  description = "Slack bot token"
  type        = string
  sensitive   = true
}

provider "mondoo" {
  space = "hungry-poet-123456"
}

# Store the Slack bot token in Mondoo
resource "mondoo_credential_slack" "example" {
  name      = "Slack bot token"
  bot_token = var.slack_bot_token
}
