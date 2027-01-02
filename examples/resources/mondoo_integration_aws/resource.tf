variable "aws_access_key" {
  description = "AWS access key"
  type        = string
  sensitive   = true
}

variable "aws_secret_key" {
  description = "AWS secret key"
  type        = string
  sensitive   = true
}

provider "mondoo" {
  space = "hungry-poet-123456"
}

# Store the AWS access key in Mondoo
resource "mondoo_credential_aws" "example" {
  name              = "AWS access key"
  access_key_id     = var.aws_access_key
  secret_access_key = var.aws_secret_key
}

# Set up the AWS integration
resource "mondoo_integration_aws" "name" {
  name           = "AWS Integration"
  credential_mrn = mondoo_credential_aws.example.mrn
}
