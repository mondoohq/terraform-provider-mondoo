# Import the owners of a resource by its type and MRN.
terraform import mondoo_owners.production "SPACE|//captain.api.mondoo.app/spaces/my-space-123456"

# A finding's owners also need the scope they apply in.
terraform import mondoo_owners.openssl_cve "FINDING|//vadvisor.api.mondoo.app/cves/CVE-2024-12797|//captain.api.mondoo.app/spaces/my-space-123456"

# The platform's owners.
terraform import mondoo_owners.platform "PLATFORM"
