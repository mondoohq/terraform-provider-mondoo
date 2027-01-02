variable "mondoo_org_id" {
  description = "The Mondoo organization ID"
  type        = string
}

variable "access_key_id" {
  description = "AWS access key ID allowed to call securityhub:BatchImportFindings"
  type        = string
}

variable "secret_access_key" {
  description = "AWS secret access key"
  type        = string
  sensitive   = true
}

provider "mondoo" {}

# Store the AWS access key in the organization, where the export is
resource "mondoo_credential_aws" "example" {
  org_id            = var.mondoo_org_id
  name              = "AWS access key"
  access_key_id     = var.access_key_id
  secret_access_key = var.secret_access_key
}

# Export the findings of every space in the organization to one Security Hub,
# once a day.
resource "mondoo_export_aws_security_hub" "org" {
  name           = "Security Hub export"
  scope_mrn      = "//captain.api.mondoo.app/organizations/${var.mondoo_org_id}"
  region         = "us-east-1"
  aws_account_id = "123456789012"
  product_arn    = "arn:aws:securityhub:us-east-1:123456789012:product/123456789012/default"
  credential_mrn = mondoo_credential_aws.example.mrn
}
