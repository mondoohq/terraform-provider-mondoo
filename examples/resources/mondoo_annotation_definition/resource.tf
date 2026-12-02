# Every space in the organization uses these keys. On their own they change
# nothing on assets; mondoo_annotation_enforcement decides what happens to an
# annotation they don't allow.
resource "mondoo_annotation_definition" "environment" {
  scope_mrn      = "//captain.api.mondoo.app/organizations/${var.org_id}"
  key            = "environment"
  description    = "Deployment stage of the asset"
  allowed_values = ["production", "staging", "development"]
}

# Without allowed_values, the key accepts any value.
resource "mondoo_annotation_definition" "team" {
  scope_mrn   = "//captain.api.mondoo.app/organizations/${var.org_id}"
  key         = "team"
  description = "Team that owns the asset"
}
