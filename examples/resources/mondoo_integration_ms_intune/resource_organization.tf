# Create the integration in the Mondoo organization instead of a space. At
# organization scope the integration must import its devices (import_devices =
# true). The API creates no routing rule: the organization's asset routing rules
# place each imported device into a space, and a device no rule matches is not
# imported.

variable "tenant_id" {
  description = "The Azure Active Directory Tenant ID"
  type        = string
}

variable "client_id" {
  description = "The Azure Application (Client) ID"
  type        = string
}

variable "client_secret" {
  description = "The Azure Application Client Secret"
  type        = string
  sensitive   = true
}

provider "mondoo" {}

# The credential has to belong to the organization, too
resource "mondoo_credential_entra_client_secret" "org" {
  org_id        = "your-org-1234567"
  name          = "Intune client secret"
  tenant_id     = var.tenant_id
  client_id     = var.client_id
  client_secret = var.client_secret
}

resource "mondoo_integration_ms_intune" "org" {
  org_id         = "your-org-1234567"
  name           = "Intune"
  credential_mrn = mondoo_credential_entra_client_secret.org.mrn
  import_devices = true
}

# Route the integration's devices into a space
resource "mondoo_asset_routing_rule" "intune" {
  org_mrn          = "//captain.api.mondoo.app/organizations/your-org-1234567"
  target_space_mrn = "//captain.api.mondoo.app/spaces/hungry-poet-123456"
  priority         = 10

  condition {
    field    = "LABEL"
    operator = "EQUAL"
    key      = "mondoo.com/integration-mrn"
    values   = [mondoo_integration_ms_intune.org.mrn]
  }
}
