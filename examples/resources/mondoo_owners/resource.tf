variable "org_id" {
  description = "The organization to create the space in"
  type        = string
}

resource "mondoo_space" "production" {
  org_id = var.org_id
  name   = "Production"
}

resource "mondoo_team" "platform" {
  name      = "platform"
  scope_mrn = mondoo_space.production.mrn
}

# The platform team and one person own the space. Its assets inherit these
# owners unless they have their own.
resource "mondoo_owners" "production" {
  resource_type = "SPACE"
  resource_mrn  = mondoo_space.production.mrn
  teams         = [mondoo_team.platform.mrn]
  people        = ["jane.doe@example.com"]
}

# A CVE is owned by the platform team everywhere in the space.
resource "mondoo_owners" "openssl_cve" {
  resource_type = "FINDING"
  resource_mrn  = "//vadvisor.api.mondoo.app/cves/CVE-2024-12797"
  scope_mrn     = mondoo_space.production.mrn
  teams         = [mondoo_team.platform.mrn]
}
