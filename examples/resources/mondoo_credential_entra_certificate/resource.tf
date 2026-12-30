variable "certificate" {
  description = "Certificate and its unencrypted RSA private key, together in PEM format"
  type        = string
  sensitive   = true
}

provider "mondoo" {
  space = "hungry-poet-123456"
}

# Store the Microsoft Entra ID certificate in Mondoo
resource "mondoo_credential_entra_certificate" "example" {
  name        = "Microsoft Entra ID certificate"
  tenant_id   = "ffffffff-ffff-ffff-ffff-ffffffffffff"
  client_id   = "ffffffff-ffff-ffff-ffff-ffffffffffff"
  certificate = var.certificate
}
