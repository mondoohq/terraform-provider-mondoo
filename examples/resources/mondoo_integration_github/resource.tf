variable "github_token" {
  description = "The GitHub Token"
  type        = string
  sensitive   = true
}

provider "mondoo" {
  space = "hungry-poet-123456"
}

# Store the GitHub token in Mondoo
resource "mondoo_credential_github_pat" "example" {
  name  = "GitHub token"
  token = var.github_token
}

# Set up the GitHub integration
resource "mondoo_integration_github" "gh_integration" {
  name           = "GitHub Integration"
  owner          = "lunalectric"
  credential_mrn = mondoo_credential_github_pat.example.mrn

  # define a repository if you want to restrict scanning to a single repository
  # repository  = "repo1"

  # alternatively, you can define a list of repositories to allow or deny scanning
  # repository_allow_list= ["repo1", "repo2"]
  # repository_deny_list = ["repo1", "repo2"]

  # configure discovery options
  discovery = {
    terraform     = true
    k8s_manifests = true
  }

  # scans to run on the repositories. A scan you leave out is off on a new
  # integration and keeps its current setting on updates.
  enable_code_scan   = true
  enable_secret_scan = true
  enable_vuln_scan   = true

  # A new token is applied in place. Changing force_replace instead creates a
  # new integration, where scans that are not set here are off.
  # force_replace = true
}
