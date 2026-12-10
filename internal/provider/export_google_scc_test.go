// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package provider

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

const testGoogleSccResource = "mondoo_export_google_scc.test"

func TestAccExportGoogleSccResourceAtOrg(t *testing.T) {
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
				Config: testExportGoogleSccWif("scc-org-export", orgMrn, "organizations/1/sources/1"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(testGoogleSccResource, "name", "scc-org-export"),
					resource.TestCheckResourceAttr(testGoogleSccResource, "scope_mrn", orgMrn),
					resource.TestCheckResourceAttr(testGoogleSccResource, "source_name", "organizations/1/sources/1"),
					// An organization's export gets the organization's WIF subject.
					resource.TestMatchResourceAttr(testGoogleSccResource, "wif_subject", orgWifSubjectPattern(orgID)),
				),
			},
			{
				Config: testExportGoogleSccWif("scc-org-export-updated", orgMrn, "organizations/1/sources/2"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(testGoogleSccResource, "name", "scc-org-export-updated"),
					resource.TestCheckResourceAttr(testGoogleSccResource, "source_name", "organizations/1/sources/2"),
				),
			},
			{
				ResourceName: testGoogleSccResource,
				ImportStateIdFunc: func(s *terraform.State) (string, error) {
					return s.RootModule().Resources[testGoogleSccResource].Primary.Attributes["mrn"], nil
				},
				ImportStateVerifyIdentifierAttribute: "mrn",
				ImportState:                          true,
				ImportStateVerify:                    true,
			},
		},
	})
}

func TestAccExportGoogleSccResourceAtSpace(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`
				resource "mondoo_export_google_scc" "test" {
					name        = "scc-space-export"
					scope_mrn   = "%s"
					source_name = "organizations/1/sources/1"
					credentials = {
						private_key = "ServiceAccount_1"
					}
				}
				`, accSpace.MRN()),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(testGoogleSccResource, "scope_mrn", accSpace.MRN()),
				),
			},
		},
	})
}

// orgWifSubjectPattern matches the subject the server gives an integration
// that lives in the organization: {id}@integrations.{org-id}.organizations.iam...
func orgWifSubjectPattern(orgID string) *regexp.Regexp {
	return regexp.MustCompile(`@integrations\.` + regexp.QuoteMeta(orgID) + `\.organizations\.iam\.`)
}

func testExportGoogleSccWif(name, scopeMrn, sourceName string) string {
	return fmt.Sprintf(`
	resource "mondoo_export_google_scc" "test" {
		name        = "%s"
		scope_mrn   = "%s"
		source_name = "%s"
		credentials = {
			wif = {
				audience              = "//iam.googleapis.com/projects/1/locations/global/workloadIdentityPools/mondoo/providers/mondoo"
				service_account_email = "mondoo-export@example-project.iam.gserviceaccount.com"
			}
		}
	}
	`, name, scopeMrn, sourceName)
}
