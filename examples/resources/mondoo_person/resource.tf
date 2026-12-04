variable "org_mrn" {
  description = "The organization the person belongs to"
  type        = string
}

variable "space_mrn" {
  description = "The space the person owns"
  type        = string
}

resource "mondoo_person" "jane" {
  scope_mrn = var.org_mrn
  email     = "jane.doe@example.com"
  name      = "Jane Doe"

  # Update the owners below before this person is deleted or replaced.
  lifecycle {
    create_before_destroy = true
  }
}

# Reach Jane at a second address. This does not depend on what they own.
resource "mondoo_contact_channel" "jane_mobile" {
  subject_mrn = mondoo_person.jane.mrn
  email       = "jane.doe@mobile.example.com"
}

# Jane owns a space.
resource "mondoo_owners" "space" {
  resource_type = "SPACE"
  resource_mrn  = var.space_mrn
  people        = [mondoo_person.jane.email]
}
