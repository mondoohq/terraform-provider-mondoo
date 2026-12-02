// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package provider

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestAccTeamResourceWithCustomId(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			// Create and Read testing with custom ID
			{
				Config: testAccTeamResourceConfigWithId("custom-team-id", "Custom Team", "Team with custom ID"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("mondoo_team.test", "id", "custom-team-id"),
					resource.TestCheckResourceAttr("mondoo_team.test", "name", "Custom Team"),
					resource.TestCheckResourceAttr("mondoo_team.test", "description", "Team with custom ID"),
					resource.TestCheckResourceAttrSet("mondoo_team.test", "mrn"),
					resource.TestCheckResourceAttrSet("mondoo_team.test", "scope_mrn"),
				),
			},
			// Delete testing automatically occurs in TestCase
		},
	})
}

func TestAccTeamResource(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			// Create and Read testing
			{
				Config: testAccTeamResourceConfig("team-1", "Team responsible for security policies"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("mondoo_team.test", "name", "team-1"),
					resource.TestCheckResourceAttr("mondoo_team.test", "description", "Team responsible for security policies"),
					resource.TestCheckResourceAttrSet("mondoo_team.test", "id"),
					resource.TestCheckResourceAttrSet("mondoo_team.test", "mrn"),
					resource.TestCheckResourceAttrSet("mondoo_team.test", "scope_mrn"),
				),
			},
			// Update and Read testing
			{
				Config: testAccTeamResourceConfig("team-1", "Updated team description"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("mondoo_team.test", "name", "team-1"),
					resource.TestCheckResourceAttr("mondoo_team.test", "description", "Updated team description"),
					resource.TestCheckResourceAttrSet("mondoo_team.test", "id"),
					resource.TestCheckResourceAttrSet("mondoo_team.test", "mrn"),
					resource.TestCheckResourceAttrSet("mondoo_team.test", "scope_mrn"),
				),
			},
			// Test team without description
			{
				Config: testAccTeamResourceConfig("team-1", ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("mondoo_team.test", "name", "team-1"),
					resource.TestCheckResourceAttr("mondoo_team.test", "description", ""),
					resource.TestCheckResourceAttrSet("mondoo_team.test", "id"),
					resource.TestCheckResourceAttrSet("mondoo_team.test", "mrn"),
					resource.TestCheckResourceAttrSet("mondoo_team.test", "scope_mrn"),
				),
			},
			// Delete testing automatically occurs in TestCase
		},
	})
}

func testAccTeamResourceConfig(name, description string) string {
	return fmt.Sprintf(`
resource "mondoo_team" "test" {
  name        = %[1]q
  description = %[2]q
  scope_mrn   = %[3]q
}
`, name, description, accSpace.MRN())
}

func testAccTeamResourceConfigWithId(id, name, description string) string {
	return fmt.Sprintf(`
resource "mondoo_team" "test" {
  id          = %[1]q
  name        = %[2]q
  description = %[3]q
  scope_mrn   = %[4]q
}
`, id, name, description, accSpace.MRN())
}

// A team's link is optional: set, changed in place, and cleared when it is
// removed from the configuration.
func TestAccTeamResourceExternalLink(t *testing.T) {
	const memberList = "https://portal.azure.com/#view/Microsoft_AAD_IAM/GroupMembersList.ReactView/groupId/7c1e0000-0000-0000-0000-000000000003"
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testAccTeamResourceConfigWithLink("team-link", memberList),
				Check:  resource.TestCheckResourceAttr("mondoo_team.test", "external_link", memberList),
			},
			{
				Config: testAccTeamResourceConfigWithLink("team-link", "https://wiki.example.com/team-link"),
				Check:  resource.TestCheckResourceAttr("mondoo_team.test", "external_link", "https://wiki.example.com/team-link"),
			},
			{
				Config: testAccTeamResourceConfig("team-link", ""),
				Check:  resource.TestCheckNoResourceAttr("mondoo_team.test", "external_link"),
			},
		},
	})
}

func testAccTeamResourceConfigWithLink(name, link string) string {
	return fmt.Sprintf(`
resource "mondoo_team" "test" {
  name          = %[1]q
  scope_mrn     = %[2]q
  external_link = %[3]q
}
`, name, accSpace.MRN(), link)
}

// A team without a link has none in the state.
func TestTeamExternalLink(t *testing.T) {
	if got := teamExternalLink(TeamPayload{}); !got.IsNull() {
		t.Errorf("no link: got %v, want null", got)
	}
	if got := teamExternalLink(TeamPayload{ExternalLink: "https://wiki.example.com/t"}); got.ValueString() != "https://wiki.example.com/t" {
		t.Errorf("link: got %v", got)
	}
}

// An update sends an empty string for a removed link, which clears it, and
// nothing for an unknown one, which keeps it.
func TestTeamExternalLinkUpdate(t *testing.T) {
	if got := teamExternalLinkUpdate(types.StringNull()); got == nil || *got != "" {
		t.Errorf("removed: got %v, want an empty string", got)
	}
	if got := teamExternalLinkUpdate(types.StringUnknown()); got != nil {
		t.Errorf("unknown: got %v, want nil", *got)
	}
	if got := teamExternalLinkUpdate(types.StringValue("https://wiki.example.com/t")); got == nil || *got != "https://wiki.example.com/t" {
		t.Errorf("set: got %v", got)
	}
}
