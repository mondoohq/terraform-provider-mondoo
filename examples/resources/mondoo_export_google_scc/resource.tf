variable "mondoo_org_id" {
  description = "The Mondoo organization ID"
  type        = string
}

provider "mondoo" {}

# Export the findings of every space in the organization to one SCC source,
# once a day, authenticating through workload identity federation.
resource "mondoo_export_google_scc" "org" {
  name        = "SCC export"
  scope_mrn   = "//captain.api.mondoo.app/organizations/${var.mondoo_org_id}"
  source_name = "organizations/123456789/sources/987654321"

  credentials = {
    wif = {
      audience              = "//iam.googleapis.com/projects/123456789/locations/global/workloadIdentityPools/mondoo/providers/mondoo"
      service_account_email = "mondoo-export@my-project.iam.gserviceaccount.com"
    }
  }
}

# Allow this subject in the workload identity pool provider.
output "mondoo_wif_subject" {
  description = "OIDC subject Mondoo presents to the workload identity pool provider"
  value       = mondoo_export_google_scc.org.wif_subject
}
