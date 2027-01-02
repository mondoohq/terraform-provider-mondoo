variable "gitlab_token" {
  description = "The GitLab Token"
  type        = string
  sensitive   = true
}

provider "mondoo" {
  space = "hungry-poet-123456"
}

# Store the GitLab token in Mondoo
resource "mondoo_credential_gitlab_token" "example" {
  name  = "GitLab token"
  token = var.gitlab_token

  # base_url = "https://my-self-hosted-gitlab.com"
}

# Set up the GitLab integration
resource "mondoo_integration_gitlab" "gitlab_integration" {
  name           = "GitLab Integration"
  credential_mrn = mondoo_credential_gitlab_token.example.mrn

  # group = "my-group"

  # configure discovery options
  discovery = {
    groups        = true
    projects      = true
    terraform     = true
    k8s_manifests = true
  }
}
