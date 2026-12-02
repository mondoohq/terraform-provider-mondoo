# Record annotations that break the organization's definitions, without
# changing what assets store. Move to "DROP" or "FAIL" once teams follow them.
resource "mondoo_annotation_enforcement" "org" {
  scope_mrn = "//captain.api.mondoo.app/organizations/${var.org_id}"
  mode      = "WARN"
}
