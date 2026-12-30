variable "credentials_json" {
  description = "Service account key as JSON, unchanged as downloaded from Google Cloud"
  type        = string
  sensitive   = true
}

provider "mondoo" {
  space = "hungry-poet-123456"
}

# Store the Google Cloud service account key in Mondoo
resource "mondoo_credential_gcp_service_account" "example" {
  name             = "Google Cloud service account key"
  credentials_json = var.credentials_json
}

# Export the data of the space to the bucket
resource "mondoo_export_gcs_bucket" "example" {
  name           = "Bucket export"
  bucket_name    = "my-bucket-name"
  export_format  = "jsonl"
  credential_mrn = mondoo_credential_gcp_service_account.example.mrn
}
