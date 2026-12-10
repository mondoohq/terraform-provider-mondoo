terraform {
  required_providers {
    mondoo = {
      source  = "mondoohq/mondoo"
      version = ">= 0.19"
    }
    github = {
      source  = "integrations/github"
      version = ">= 6.0"
    }
  }
}
