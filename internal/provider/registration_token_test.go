// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package provider

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestAccRegistrationTokenResource(t *testing.T) {
	orgID, err := getOrgId()
	if err != nil {
		t.Fatal(err)
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			// Create and Read testing
			{
				Config: testAccRegistrationTokenResourceConfig(orgID, "one"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("mondoo_registration_token.test", "description", "one"),
				),
			},
			// ImportState testing
			// NOTE: not implemented by resource
			//{
			//	ResourceName:      "mondoo_registration_token.test",
			//	ImportState:       false,
			//	ImportStateVerify: false,
			//},
			// Update and Read testing
			{
				Config: testAccRegistrationTokenResourceConfig(orgID, "one"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("mondoo_registration_token.test", "description", "one"),
				),
			},
			// Delete testing automatically occurs in TestCase
		},
	})
}

func TestAccRegistrationTokenResourceNoDescription(t *testing.T) {
	orgID, err := getOrgId()
	if err != nil {
		t.Fatal(err)
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testAccRegistrationTokenResourceNoDescriptionConfig(orgID),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr("mondoo_registration_token.test", "description"),
					resource.TestCheckResourceAttrSet("mondoo_registration_token.test", "result"),
				),
			},
		},
	})
}

func TestAccRegistrationTokenResourceOrgRoutingTag(t *testing.T) {
	orgID, err := getOrgId()
	if err != nil {
		t.Fatal(err)
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`
resource "mondoo_registration_token" "routed" {
  org_id      = %[1]q
  description = "routing tag test"
  expires_in  = "1h"
  routing_tag = "tf-acc-token"
}
`, orgID),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("mondoo_registration_token.routed", "routing_tag", "tf-acc-token"),
					resource.TestCheckNoResourceAttr("mondoo_registration_token.routed", "space_id"),
					resource.TestCheckResourceAttrSet("mondoo_registration_token.routed", "result"),
				),
			},
		},
	})
}

func TestRoutingTagValidation(t *testing.T) {
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: `
resource "mondoo_registration_token" "bad" {
  org_id      = "o1"
  routing_tag = "Bad Tag!"
}
`,
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`must be lowercase letters`),
			},
			{
				Config: `
resource "mondoo_service_account" "no_org" {
  space_id    = "s1"
  routing_tag = "team-payments"
}
`,
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`org_id`),
			},
		},
	})
}

func testAccRegistrationTokenResourceNoDescriptionConfig(resourceOrgID string) string {
	return fmt.Sprintf(`

resource "mondoo_space" "test" {
  org_id = %[1]q
  name = "registration-token-no-description-test"
}

resource "mondoo_registration_token" "test" {
  space_id = mondoo_space.test.id
}
`, resourceOrgID)
}

func testAccRegistrationTokenResourceConfig(resourceOrgID, configurableAttribute string) string {
	return fmt.Sprintf(`

resource "mondoo_space" "test" {
  org_id = %[1]q
  name = "registration-token-test"
}

resource "mondoo_registration_token" "test" {
  space_id = mondoo_space.test.id
  description = %[2]q
  # 24h or longer is stored server-side, so destroy revokes it
  expires_in = "24h"
}
`, resourceOrgID, configurableAttribute)
}
