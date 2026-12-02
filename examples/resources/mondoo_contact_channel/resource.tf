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

resource "mondoo_owners" "space" {
  resource_type = "SPACE"
  resource_mrn  = var.space_mrn
  people        = ["jane.doe@example.com"]
}

# Reach a person who owns something at a second address.
resource "mondoo_contact_channel" "jane_mobile" {
  subject_mrn = mondoo_owners.space.person_mrns["jane.doe@example.com"]
  email       = "jane.doe@mobile.example.com"
}
