variable "space_id" {
  type        = string
  description = "The ID of the Mondoo space."
}

provider "mondoo" {
  region = "eu"
  space  = var.space_id
}

data "mondoo_assets" "assets_data" {
  space_id = var.space_id
}

locals {
  ssl_asset = [for asset in data.mondoo_assets.assets_data.assets : asset if startswith(asset.name, "https")]
  asset_id  = one(local.ssl_asset).id
}


resource "mondoo_exception" "exception" {
  scope_mrn     = "//assets.api.mondoo.app/spaces/${var.space_id}/assets/${local.asset_id}"
  valid_until   = "2027-12-11"
  justification = "testing"
  action        = "RISK_ACCEPTED"
  check_mrns    = ["//policy.api.mondoo.app/queries/mondoo-tls-security-mitigate-beast"]
}

# An exception for Attack Surface findings, without an end date
# ("Indefinitely" in the Mondoo console). Leaving valid_until out requires
# a space whose settings allow exceptions without an end date.
resource "mondoo_exception" "attack_surface_finding" {
  scope_mrn     = "//captain.api.mondoo.app/spaces/${var.space_id}"
  justification = "The static site's theme sets inline styles."
  action        = "RISK_ACCEPTED"
  finding_mrns  = ["//fex.api.mondoo.app/findings/vex_source_mhunt/zap-10055-6"]
}
