variable "client_id" {
  description = "The Client ID"
  type        = string
  sensitive   = true
}

variable "client_secret" {
  description = "The Client Secret"
  type        = string
  sensitive   = true
}

provider "mondoo" {
  space = "hungry-poet-123456"
}

# Store the Falcon API client in Mondoo
resource "mondoo_credential_crowdstrike" "example" {
  name          = "Falcon API client"
  client_id     = var.client_id
  client_secret = var.client_secret
}

# Set up the CrowdStrike integration
resource "mondoo_integration_crowdstrike" "crowdstrike_integration" {
  name           = "CrowdStrike Integration"
  credential_mrn = mondoo_credential_crowdstrike.example.mrn

  # Optional: also import Falcon alerts and quarantined files (needs the
  # Alerts: Read and Quarantined Files: Read API scopes). Spotlight
  # vulnerabilities are always imported.
  finding_types = ["VULNERABILITY", "THREAT"]

  # Optional: import only these severities. Omit or leave empty for all.
  severities = ["CRITICAL", "HIGH"]

  # Optional: import only hosts that belong to these Falcon host groups (host
  # group IDs, 32 hexadecimal characters each). Omit or leave empty for all.
  import_host_groups = ["0123456789abcdef0123456789abcdef"]
}
