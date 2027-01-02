variable "access_key_id" {
  description = "AWS access key ID"
  type        = string
}

variable "secret_access_key" {
  description = "AWS secret access key"
  type        = string
  sensitive   = true
}

provider "mondoo" {
  space = "hungry-poet-123456"
}

# Store the AWS access key in Mondoo
resource "mondoo_credential_aws" "example" {
  name              = "AWS access key"
  access_key_id     = var.access_key_id
  secret_access_key = var.secret_access_key
}

# Export the data of the space to the bucket
resource "mondoo_export_s3" "example" {
  name           = "S3 export"
  bucket_name    = "my-mondoo-exports"
  region         = "us-west-2"
  export_format  = "jsonl"
  credential_mrn = mondoo_credential_aws.example.mrn
}
