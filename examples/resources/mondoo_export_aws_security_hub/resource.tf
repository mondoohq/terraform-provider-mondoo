variable "mondoo_org_id" {
  description = "The Mondoo organization ID"
  type        = string
}

variable "aws_access_key" {
  description = "AWS access key ID allowed to call securityhub:BatchImportFindings"
  type        = string
  sensitive   = true
}

variable "aws_secret_key" {
  description = "AWS secret access key"
  type        = string
  sensitive   = true
}

provider "mondoo" {}

# Export the findings of every space in the organization to one Security Hub,
# once a day.
resource "mondoo_export_aws_security_hub" "org" {
  name           = "Security Hub export"
  scope_mrn      = "//captain.api.mondoo.app/organizations/${var.mondoo_org_id}"
  region         = "us-east-1"
  aws_account_id = "123456789012"
  product_arn    = "arn:aws:securityhub:us-east-1:123456789012:product/123456789012/default"

  credentials = {
    access_key = var.aws_access_key
    secret_key = var.aws_secret_key
  }
}
