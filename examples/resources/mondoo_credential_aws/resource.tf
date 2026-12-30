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
  region            = "us-east-1"
}
