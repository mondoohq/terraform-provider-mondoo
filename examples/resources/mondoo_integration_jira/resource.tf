variable "jira_token" {
  description = "The Jira API Token"
  type        = string
  sensitive   = true
}

provider "mondoo" {
  space = "hungry-poet-123456"
}

# Store the Jira API token in Mondoo
resource "mondoo_credential_jira" "example" {
  name      = "Jira API token"
  host      = "https://your-instance.atlassian.net"
  email     = "jira.owner@email.com"
  api_token = var.jira_token
}

# Set up the Jira integration
resource "mondoo_integration_jira" "jira_integration" {
  name           = "My Jira Integration"
  credential_mrn = mondoo_credential_jira.example.mrn
  # default_project = "MONDOO"

  auto_create = true
  auto_close  = true
}

# Or set it up once for the organization: every space of the organization can
# file tickets through it. An organization integration cannot set auto_create,
# and its credential has to belong to the organization, too.
resource "mondoo_credential_jira" "org_example" {
  org_id    = "your-org-1234567"
  name      = "Jira API token"
  host      = "https://your-instance.atlassian.net"
  email     = "jira.owner@email.com"
  api_token = var.jira_token
}

resource "mondoo_integration_jira" "org_jira_integration" {
  org_id         = "your-org-1234567"
  name           = "Organization Jira"
  credential_mrn = mondoo_credential_jira.org_example.mrn

  auto_close = true
}
