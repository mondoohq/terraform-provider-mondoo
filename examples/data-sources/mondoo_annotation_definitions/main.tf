terraform {
  required_providers {
    mondoo = {
      source  = "mondoohq/mondoo"
      version = ">= 0.58"
    }
  }
}

provider "mondoo" {}

variable "org_id" {
  description = "The ID of the organization"
  type        = string
}
