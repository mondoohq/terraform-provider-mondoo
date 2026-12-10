# Create the integration in the Mondoo console and install the Mondoo GitHub
# App, then import it (see import.sh). Terraform manages its settings from then on.
resource "mondoo_integration_github_app" "github" {
  name = "GitHub"

  repository_deny_list = ["archived-*"]
  enable_vuln_scan     = true
  enable_secret_scan   = true
}
