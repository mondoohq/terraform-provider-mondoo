variable "github_token" {
  description = "GitHub personal access token"
  type        = string
  sensitive   = true
}

provider "mondoo" {
  space = "hungry-poet-123456"
}

# Store the GitHub personal access token in Mondoo
resource "mondoo_credential_github_pat" "example" {
  name  = "GitHub personal access token"
  token = var.github_token

  # For GitHub Enterprise Server
  # base_url = "https://github.example.com"
}
