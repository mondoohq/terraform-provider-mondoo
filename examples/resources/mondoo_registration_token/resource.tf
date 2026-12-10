# Variables
# ----------------------------------------------

variable "space_names" {
  description = "Create Spaces with these names"
  type        = list(string)
  default     = []
}

variable "org_id" {
  description = "The ID of the organization in which to create the spaces"
  type        = string
  default     = ""
}

# Configure Mondoo
# ----------------------------------------------

provider "mondoo" {}

resource "mondoo_space" "my_space" {
  count  = length(var.space_names)
  name   = var.space_names[count.index]
  org_id = var.org_id
}

resource "mondoo_registration_token" "token" {
  description   = "Get a Mondoo registration token"
  count         = length(var.space_names)
  space_id      = mondoo_space.my_space[count.index].id
  no_expiration = true
  # define optional expiration
  # expires_in = "1h"
  depends_on = [
    mondoo_space.my_space
  ]
}

output "space_registration_token" {
  description = "The list of space registration tokens for the specified spaces"
  value = [
    for count, space in mondoo_space.my_space :
    {
      space-name : space.name,
      space-id : space.id,
      token : mondoo_registration_token.token[count].result
    }
  ]
  sensitive = true
}

# Organization token that routes every host it registers to a team's space.
# ----------------------------------------------

data "mondoo_organization" "current" {
  id = var.org_id
}

resource "mondoo_space" "payments" {
  name   = "Team Payments"
  org_id = var.org_id
}

resource "mondoo_asset_routing_rule" "payments" {
  org_mrn          = data.mondoo_organization.current.mrn
  target_space_mrn = mondoo_space.payments.mrn
  priority         = 0

  condition {
    field    = "LABEL"
    operator = "EQUAL"
    key      = "mondoo.com/routing-tag"
    values   = ["team-payments"]
  }
}

resource "mondoo_registration_token" "payments" {
  org_id      = var.org_id
  description = "payments hosts"
  expires_in  = "24h"
  routing_tag = "team-payments"
}
