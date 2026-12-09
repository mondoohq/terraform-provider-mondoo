resource "mondoo_integration_github_app" "github" {
  name = "GitHub"
}

# If the App installation is limited to selected repositories, give it access
# to the repository on GitHub first.
resource "github_app_installation_repository" "infra" {
  installation_id = mondoo_integration_github_app.github.installation_id
  repository      = "infra-remediation"
}

# Set the repository up for remediation pull requests.
resource "mondoo_github_remediation_repository" "infra" {
  integration_mrn = mondoo_integration_github_app.github.mrn
  repository      = "lunalectric/infra-remediation"
  space_id        = "hungry-poet-123456"
  key_mode        = "MONDOO_PROVISIONED"

  depends_on = [github_app_installation_repository.infra]
}

output "remediation_ssh_public_key" {
  description = "The SSH public key the hosts the remediation playbooks reach must trust"
  value       = mondoo_github_remediation_repository.infra.public_key
}
