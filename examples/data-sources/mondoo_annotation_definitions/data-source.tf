data "mondoo_annotation_definitions" "org" {
  scope_mrn = "//captain.api.mondoo.app/organizations/${var.org_id}"
}

output "annotation_keys" {
  description = "The annotation keys in force in the organization"
  value       = [for d in data.mondoo_annotation_definitions.org.definitions : d.key]
}

output "annotation_enforcement_mode" {
  description = "The enforcement mode that applies in the organization"
  value       = data.mondoo_annotation_definitions.org.enforcement_mode
}
