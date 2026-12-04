variable "space_mrn" {
  description = "The space the team belongs to"
  type        = string
}

resource "mondoo_team" "platform" {
  name      = "platform"
  scope_mrn = var.space_mrn
  email     = "platform@example.com"
}

# Reach the platform team at its on-call address too.
resource "mondoo_contact_channel" "platform_oncall" {
  subject_mrn = mondoo_team.platform.mrn
  email       = "platform-oncall@example.com"
}
