# Variables
# ----------------------------------------------

variable "gcp_project" {
  description = "GCP Project"
  type        = string
}

# Create GCP Service Account
# ----------------------------------------------

provider "google" {
  project = var.gcp_project
  region  = "us-central1"
}

data "google_project" "project" {}

# Create a new service account
# https://registry.terraform.io/providers/hashicorp/google/latest/docs/resources/google_service_account_key
resource "google_service_account" "mondoo_integration" {
  account_id   = "mondoo-integration"
  display_name = "My Service Account"
}

# Create a new service account key for the service account
resource "google_service_account_key" "mykey" {
  service_account_id = google_service_account.mondoo_integration.name
}

# use the following command to see the output
# terraform output -raw google_service_account_key | base64 -d
output "google_service_account_key" {
  description = "Google Key"
  value       = google_service_account_key.mykey.private_key
  sensitive   = true
}

# Configure Mondoo
# ----------------------------------------------

provider "mondoo" {
  space = "hungry-poet-123456"
}

# Store the service account key in Mondoo
resource "mondoo_credential_gcp_service_account" "example" {
  name             = "Google Cloud service account key"
  credentials_json = base64decode(google_service_account_key.mykey.private_key)
}

# Set up the GCP integration
resource "mondoo_integration_gcp" "name" {
  name           = "GCP ${data.google_project.project.name}"
  project_id     = data.google_project.project.project_id
  credential_mrn = mondoo_credential_gcp_service_account.example.mrn
}
