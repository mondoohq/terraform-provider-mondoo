// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package provider

import (
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func TestAccQueryPackAssignmentResource(t *testing.T) {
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
				Config: testAccQueryPackAssignmentResourceConfig(orgID, "enabled"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("mondoo_querypack_assignment.space", "state", "enabled"),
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
				Config: testAccQueryPackAssignmentResourceConfig(orgID, "disabled"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("mondoo_querypack_assignment.space", "state", "disabled"),
				),
			},
			// Delete testing automatically occurs in TestCase
		},
	})
}

func testAccQueryPackAssignmentResourceConfig(resourceOrgID string, state string) string {
	return fmt.Sprintf(`

resource "mondoo_space" "test" {
  org_id = %[1]q
  name = "registration-token-test"
}

resource "mondoo_querypack_assignment" "space" {
  space_id = mondoo_space.test.id

  querypacks = [
    "//policy.api.mondoo.app/policies/mondoo-incident-response-aws",
  ]

  state = %[2]q

  depends_on = [
    mondoo_space.test
  ]
}
`, resourceOrgID, state)
}

// Removing a query pack from the list unassigns it from the space.
func TestAccQueryPackAssignmentRemovesEntry(t *testing.T) {
	orgID, err := getOrgId()
	if err != nil {
		t.Fatal(err)
	}
	const kept = "//policy.api.mondoo.app/policies/mondoo-incident-response-aws"
	const removed = "//policy.api.mondoo.app/policies/mondoo-okta-incident-response"
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testAccQueryPackAssignmentListConfig(orgID, kept, removed),
				Check: resource.ComposeAggregateTestCheckFunc(
					testCheckAssignedQueryPack("data.mondoo_policies.assigned", kept, true),
					testCheckAssignedQueryPack("data.mondoo_policies.assigned", removed, true),
				),
			},
			{
				Config: testAccQueryPackAssignmentListConfig(orgID, kept),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("mondoo_querypack_assignment.space", "querypacks.#", "1"),
					testCheckAssignedQueryPack("data.mondoo_policies.assigned", kept, true),
					testCheckAssignedQueryPack("data.mondoo_policies.assigned", removed, false),
				),
			},
		},
	})
}

func testAccQueryPackAssignmentListConfig(resourceOrgID string, queryPacks ...string) string {
	list := ""
	for _, mrn := range queryPacks {
		list += fmt.Sprintf("    %q,\n", mrn)
	}
	return fmt.Sprintf(`
resource "mondoo_space" "test" {
  org_id = %[1]q
  name   = "querypack-assignment-removes-entry"
}

resource "mondoo_querypack_assignment" "space" {
  space_id = mondoo_space.test.id

  querypacks = [
%[2]s  ]
}

data "mondoo_policies" "assigned" {
  space_id      = mondoo_space.test.id
  catalog_type  = "QUERYPACK"
  assigned_only = true

  depends_on = [mondoo_querypack_assignment.space]
}
`, resourceOrgID, list)
}

// testCheckAssignedQueryPack checks whether the policies data source lists mrn.
func testCheckAssignedQueryPack(name, mrn string, want bool) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[name]
		if !ok {
			return fmt.Errorf("%s not found in state", name)
		}
		found := false
		for key, value := range rs.Primary.Attributes {
			if strings.HasSuffix(key, ".policy_mrn") && value == mrn {
				found = true
				break
			}
		}
		if found != want {
			return fmt.Errorf("%s lists %s: %t, want %t", name, mrn, found, want)
		}
		return nil
	}
}
