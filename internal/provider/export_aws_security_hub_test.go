// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package provider

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

const testSecurityHubResource = "mondoo_export_aws_security_hub.test"

func TestAccExportAwsSecurityHubResourceAtOrg(t *testing.T) {
	orgID, err := getOrgId()
	if err != nil {
		t.Fatal(err)
	}
	orgMrn := orgPrefix + orgID

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testExportAwsSecurityHub("sechub-org-export", orgMrn, "us-east-1"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(testSecurityHubResource, "name", "sechub-org-export"),
					resource.TestCheckResourceAttr(testSecurityHubResource, "scope_mrn", orgMrn),
					resource.TestCheckResourceAttr(testSecurityHubResource, "region", "us-east-1"),
				),
			},
			{
				Config: testExportAwsSecurityHub("sechub-org-export-updated", orgMrn, "eu-central-1"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(testSecurityHubResource, "name", "sechub-org-export-updated"),
					resource.TestCheckResourceAttr(testSecurityHubResource, "scope_mrn", orgMrn),
					resource.TestCheckResourceAttr(testSecurityHubResource, "region", "eu-central-1"),
				),
			},
			{
				ResourceName: testSecurityHubResource,
				ImportStateIdFunc: func(s *terraform.State) (string, error) {
					return s.RootModule().Resources[testSecurityHubResource].Primary.Attributes["mrn"], nil
				},
				ImportStateVerifyIdentifierAttribute: "mrn",
				ImportState:                          true,
				ImportStateVerify:                    true,
				ImportStateVerifyIgnore:              []string{"credentials"},
			},
		},
	})
}

func TestAccExportAwsSecurityHubResourceAtSpace(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testExportAwsSecurityHub("sechub-space-export", accSpace.MRN(), "us-east-1"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(testSecurityHubResource, "scope_mrn", accSpace.MRN()),
				),
			},
		},
	})
}

func testExportAwsSecurityHub(name, scopeMrn, region string) string {
	return fmt.Sprintf(`
	resource "mondoo_export_aws_security_hub" "test" {
		name           = "%s"
		scope_mrn      = "%s"
		region         = "%s"
		aws_account_id = "123456789012"
		product_arn    = "arn:aws:securityhub:%s:123456789012:product/123456789012/default"
		credentials = {
			access_key = "AKIAEXAMPLE"
			secret_key = "secret-example"
		}
	}
	`, name, scopeMrn, region, region)
}
