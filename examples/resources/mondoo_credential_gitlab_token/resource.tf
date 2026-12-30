variable "gitlab_token" {
  description = "GitLab access token"
  type        = string
  sensitive   = true
}

provider "mondoo" {
  space = "hungry-poet-123456"
}

# Store the GitLab access token in Mondoo
resource "mondoo_credential_gitlab_token" "example" {
  name  = "GitLab access token"
  token = var.gitlab_token

  # For a self-managed GitLab instance
  # base_url = "https://gitlab.example.com"
}
