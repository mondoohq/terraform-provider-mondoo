variable "private_key" {
  description = "Private key of the OCI API key, in PEM format"
  type        = string
  sensitive   = true
}

provider "mondoo" {
  space = "hungry-poet-123456"
}

# Store the OCI API key in Mondoo
resource "mondoo_credential_oci_api_key" "example" {
  name         = "OCI API key"
  tenancy_ocid = "ocid1.tenancy.oc1..aaaaaaaavvvvvvvvwwwwwwwwxxxxxx..."
  user_ocid    = "ocid1.user.oc1..aaaaaaaabbbbbbbbccccccccddddeeeeee..."
  region       = "us-ashburn-1"
  fingerprint  = "12:34:56:78:9a:bc:de:f1:23:45:67:89:ab:cd:ef:12"
  private_key  = var.private_key
}

# Set up the OCI integration
resource "mondoo_integration_oci_tenant" "tenant_abc" {
  name           = "tenant ABC"
  credential_mrn = mondoo_credential_oci_api_key.example.mrn
}
