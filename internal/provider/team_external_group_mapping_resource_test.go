// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package provider

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	mondoov1 "go.mondoo.com/mondoo-go"
)

func TestAccTeamExternalGroupMappingResource(t *testing.T) {
	// These tests are skipped because the tests are run with an agent that is scoped
	// to a specific organization. Assigning these mappings requires a platform admin.
	t.SkipNow()
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			// Create and Read testing
			{
				Config: testAccTeamExternalGroupMappingResourceConfig("test-team", "external-group-1"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("mondoo_team_external_group_mapping.test", "external_id", "external-group-1"),
					resource.TestCheckResourceAttrSet("mondoo_team_external_group_mapping.test", "mrn"),
					resource.TestCheckResourceAttrSet("mondoo_team_external_group_mapping.test", "team_mrn"),
					resource.TestCheckResourceAttrSet("mondoo_team_external_group_mapping.test", "created_at"),
				),
			},
			// ImportState testing
			{
				ResourceName:      "mondoo_team_external_group_mapping.test",
				ImportState:       true,
				ImportStateVerify: true,
			},
			// Delete testing automatically occurs in TestCase
		},
	})
}

func TestAccTeamExternalGroupMappingResourceReplacement(t *testing.T) {
	// These tests are skipped because the tests are run with an agent that is scoped
	// to a specific organization. Assigning these mappings requires a platform admin.
	t.SkipNow()
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			// Create initial resource
			{
				Config: testAccTeamExternalGroupMappingResourceConfig("test-team", "external-group-1"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("mondoo_team_external_group_mapping.test", "external_id", "external-group-1"),
					resource.TestCheckResourceAttrSet("mondoo_team_external_group_mapping.test", "mrn"),
				),
			},
			// Change external_id - should force replacement
			{
				Config: testAccTeamExternalGroupMappingResourceConfig("test-team", "external-group-2"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("mondoo_team_external_group_mapping.test", "external_id", "external-group-2"),
					resource.TestCheckResourceAttrSet("mondoo_team_external_group_mapping.test", "mrn"),
				),
			},
			// Change team - should force replacement
			{
				Config: testAccTeamExternalGroupMappingResourceConfig("test-team-2", "external-group-2"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("mondoo_team_external_group_mapping.test", "external_id", "external-group-2"),
					resource.TestCheckResourceAttrSet("mondoo_team_external_group_mapping.test", "mrn"),
				),
			},
		},
	})
}

func testAccTeamExternalGroupMappingResourceConfig(teamName, externalId string) string {
	return fmt.Sprintf(`
resource "mondoo_team" "test" {
  name      = %[1]q
  scope_mrn = %[3]q
}

resource "mondoo_team_external_group_mapping" "test" {
  team_mrn    = mondoo_team.test.mrn
  external_id = %[2]q
}
`, teamName, externalId, accSpace.MRN())
}

// A stored link is configuration and goes into the state. A link Mondoo
// generated from the group ID does not, so leaving external_link unset shows
// no change on the next plan.
func TestStoredExternalLink(t *testing.T) {
	link := mondoov1.String("https://idp.example.com/groups/1")
	empty := mondoov1.String("")
	cases := []struct {
		name    string
		payload TeamExternalGroupMappingPayload
		want    types.String
	}{
		{"stored", TeamExternalGroupMappingPayload{ExternalLink: &link}, types.StringValue(string(link))},
		{"generated", TeamExternalGroupMappingPayload{ExternalLink: &link, ExternalLinkDerived: true}, types.StringNull()},
		{"none", TeamExternalGroupMappingPayload{}, types.StringNull()},
		{"empty", TeamExternalGroupMappingPayload{ExternalLink: &empty}, types.StringNull()},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := storedExternalLink(c.payload); !got.Equal(c.want) {
				t.Errorf("storedExternalLink() = %v, want %v", got, c.want)
			}
		})
	}
}

// An unset link is sent as nothing, which keeps or clears the generated one.
func TestExternalLinkInput(t *testing.T) {
	if got := externalLinkInput(types.StringNull()); got != nil {
		t.Errorf("null: got %v, want nil", *got)
	}
	if got := externalLinkInput(types.StringUnknown()); got != nil {
		t.Errorf("unknown: got %v, want nil", *got)
	}
	got := externalLinkInput(types.StringValue("https://idp.example.com/groups/1"))
	if got == nil || string(*got) != "https://idp.example.com/groups/1" {
		t.Errorf("set: got %v", got)
	}
}
