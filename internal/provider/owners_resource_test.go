// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package provider

import (
	"context"
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	mondoov1 "go.mondoo.com/mondoo-go"
)

func TestAccOwnersResource(t *testing.T) {
	orgID, err := getOrgId()
	require.NoError(t, err)

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			// A team and a person own the space.
			{
				Config: testAccOwnersConfig(orgID, `[mondoo_team.ops.mrn]`, `["Owner-One@example.com"]`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("mondoo_owners.test", "resource_type", "SPACE"),
					resource.TestCheckResourceAttr("mondoo_owners.test", "teams.#", "1"),
					resource.TestCheckResourceAttrPair("mondoo_owners.test", "teams.0", "mondoo_team.ops", "mrn"),
					// The configured spelling stays; Mondoo stores the address lowercased.
					resource.TestCheckResourceAttr("mondoo_owners.test", "people.#", "1"),
					resource.TestCheckResourceAttr("mondoo_owners.test", "people.0", "Owner-One@example.com"),
				),
			},
			// The team alone: the person is no longer an owner.
			{
				Config: testAccOwnersConfig(orgID, `[mondoo_team.ops.mrn]`, `[]`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("mondoo_owners.test", "teams.#", "1"),
					resource.TestCheckResourceAttr("mondoo_owners.test", "people.#", "0"),
				),
			},
			{
				ResourceName:                         "mondoo_owners.test",
				ImportState:                          true,
				ImportStateVerify:                    true,
				ImportStateVerifyIdentifierAttribute: "resource_mrn",
				// An empty set in the config reads back as null on import.
				ImportStateVerifyIgnore: []string{"people"},
				ImportStateIdFunc: func(s *terraform.State) (string, error) {
					return "SPACE|" + s.RootModule().Resources["mondoo_owners.test"].Primary.Attributes["resource_mrn"], nil
				},
			},
		},
	})
}

// testAccOwnersConfig makes a space owned by teams and people.
func testAccOwnersConfig(orgID, teams, people string) string {
	return fmt.Sprintf(`
resource "mondoo_space" "owned" {
  org_id = %[1]q
  name   = "owners-test-space"
}

resource "mondoo_team" "ops" {
  name      = "owners-test-ops"
  scope_mrn = mondoo_space.owned.mrn
}

resource "mondoo_owners" "test" {
  resource_type = "SPACE"
  resource_mrn  = mondoo_space.owned.mrn
  teams         = %[2]s
  people        = %[3]s
}
`, orgID, teams, people)
}

func TestAccOwnersResourceFinding(t *testing.T) {
	const cve = "//vadvisor.api.mondoo.app/cves/CVE-2024-12797"
	config := func(teams string) string {
		return fmt.Sprintf(`
resource "mondoo_team" "a" {
  name      = "owners-test-finding-a"
  scope_mrn = %[1]q
}

resource "mondoo_team" "b" {
  name      = "owners-test-finding-b"
  scope_mrn = %[1]q
}

resource "mondoo_owners" "finding" {
  resource_type = "FINDING"
  resource_mrn  = %[2]q
  scope_mrn     = %[1]q
  teams         = %[3]s
}
`, accSpace.MRN(), cve, teams)
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: config(`[mondoo_team.a.mrn]`),
				Check:  resource.TestCheckResourceAttrPair("mondoo_owners.finding", "teams.0", "mondoo_team.a", "mrn"),
			},
			{
				Config: config(`[mondoo_team.a.mrn, mondoo_team.b.mrn]`),
				Check:  resource.TestCheckResourceAttr("mondoo_owners.finding", "teams.#", "2"),
			},
			{
				ResourceName:                         "mondoo_owners.finding",
				ImportState:                          true,
				ImportStateVerify:                    true,
				ImportStateVerifyIdentifierAttribute: "resource_mrn",
				ImportStateId:                        "FINDING|" + cve + "|" + accSpace.MRN(),
			},
		},
	})
}

func TestOwnersRequests(t *testing.T) {
	ctx := context.Background()

	c, got := newGraphqlTestClient(t, `{"data":{"owners":[{"owners":[
		{"type":"TEAM","ref":"//captain.api.mondoo.app/spaces/s1/teams/ops","source":"MANUAL","integrationMrn":null,"direct":true},
		{"type":"PERSON","ref":"jane@example.com","source":"MANUAL","integrationMrn":null,"direct":true}]}]}}`)
	owners, err := c.GetOwners(ctx, ownerQuery{resourceType: mondoov1.OwnedResourceTypeFinding, resourceMrn: "//vadvisor.api.mondoo.app/cves/CVE-2024-1234", scopeMrn: "//captain.api.mondoo.app/spaces/s1"})
	require.NoError(t, err)
	assert.Equal(t, `query($effective:Boolean!$queries:[OwnerQueryInput!]!){owners(queries: $queries, effective: $effective){owners{type,ref,source,integrationMrn,direct}}}`, got.Query)
	assert.JSONEq(t, `false`, string(got.Variables["effective"]), "only the resource's own owners")
	assert.JSONEq(t, `[{"resourceType":"FINDING","resourceMrn":"//vadvisor.api.mondoo.app/cves/CVE-2024-1234","scopeMrn":"//captain.api.mondoo.app/spaces/s1"}]`, string(got.Variables["queries"]))
	require.Len(t, owners, 2)
	assert.Equal(t, mondoov1.OwnerTypePerson, owners[1].Type)

	c, got = newGraphqlTestClient(t, `{"data":{"setOwners":true}}`)
	require.NoError(t, c.SetOwners(ctx, ownerQuery{resourceType: mondoov1.OwnedResourceTypeSpace, resourceMrn: "//captain.api.mondoo.app/spaces/s1"}, nil))
	assert.Equal(t, `mutation($input:SetOwnersInput!){setOwners(input: $input)}`, got.Query)
	assert.JSONEq(t, `{"resourceType":"SPACE","owners":[],"resourceMrns":["//captain.api.mondoo.app/spaces/s1"]}`, string(got.Variables["input"]), "removing sends an empty list, not null")

	c, got = newGraphqlTestClient(t, `{"data":{"setOwners":true}}`)
	require.NoError(t, c.SetOwners(ctx, ownerQuery{resourceType: mondoov1.OwnedResourceTypePlatform}, nil))
	assert.JSONEq(t, `{"resourceType":"PLATFORM","owners":[]}`, string(got.Variables["input"]), "the platform takes no MRN")
}

func TestOwnersReconcile(t *testing.T) {
	set := func(vs ...string) types.Set {
		elems := make([]attr.Value, len(vs))
		for i, v := range vs {
			elems[i] = types.StringValue(v)
		}
		return types.SetValueMust(types.StringType, elems)
	}
	person := func(email string) OwnerPayload {
		return OwnerPayload{Type: mondoov1.OwnerTypePerson, Ref: mondoov1.String(email), Source: "MANUAL", Direct: true}
	}
	team := OwnerPayload{Type: mondoov1.OwnerTypeTeam, Ref: "//captain.api.mondoo.app/spaces/s1/teams/ops", Source: "MANUAL", Direct: true}
	integration := mondoov1.String("//integration.api.mondoo.app/spaces/s1/integrations/i1")
	fromDevice := person("device-user@example.com")
	fromDevice.IntegrationMrn = &integration
	annotated := OwnerPayload{Type: mondoov1.OwnerTypeTeam, Ref: "//captain.api.mondoo.app/spaces/s1/teams/from-annotation", Source: "ANNOTATION", Direct: true}
	inherited := OwnerPayload{Type: mondoov1.OwnerTypeTeam, Ref: "//captain.api.mondoo.app/organizations/o1/teams/org", Source: "MANUAL", Direct: false}

	m := OwnersResourceModel{Teams: set(string(team.Ref)), People: set("Jane@Example.com")}
	m.reconcile([]OwnerPayload{team, person("jane@example.com"), fromDevice, inherited})
	assert.Equal(t, set(string(team.Ref)), m.Teams, "integration and inherited owners stay out")
	assert.Equal(t, set("Jane@Example.com"), m.People, "the configured spelling is kept")

	// An owner added outside Terraform shows up, so the next plan removes it.
	m.reconcile([]OwnerPayload{team, person("jane@example.com"), person("bob@example.com")})
	assert.Equal(t, set("Jane@Example.com", "bob@example.com"), m.People)

	// Annotation owners hide the stored ones: what is known of those stays.
	before := m
	m.reconcile([]OwnerPayload{annotated})
	assert.Equal(t, before, m)

	// Unset sets stay null while the resource has no such owners.
	m = OwnersResourceModel{Teams: set(string(team.Ref)), People: types.SetNull(types.StringType)}
	m.reconcile([]OwnerPayload{team})
	assert.True(t, m.People.IsNull())
}

func TestParseOwnersImportID(t *testing.T) {
	m, err := parseOwnersImportID("SPACE|//captain.api.mondoo.app/spaces/s1")
	require.NoError(t, err)
	assert.Equal(t, "SPACE", m.ResourceType.ValueString())
	assert.Equal(t, "//captain.api.mondoo.app/spaces/s1", m.ResourceMrn.ValueString())
	assert.True(t, m.ScopeMrn.IsNull())

	m, err = parseOwnersImportID("FINDING|//vadvisor.api.mondoo.app/cves/CVE-2024-1234|//captain.api.mondoo.app/spaces/s1")
	require.NoError(t, err)
	assert.Equal(t, "//vadvisor.api.mondoo.app/cves/CVE-2024-1234", m.ResourceMrn.ValueString())
	assert.Equal(t, "//captain.api.mondoo.app/spaces/s1", m.ScopeMrn.ValueString())

	m, err = parseOwnersImportID("PLATFORM")
	require.NoError(t, err)
	assert.True(t, m.ResourceMrn.IsNull())

	for _, bad := range []string{"", "CASE|//x", "SPACE", "SPACE|", "FINDING|//f", "PLATFORM|//x", "SPACE|//a|//b"} {
		_, err := parseOwnersImportID(bad)
		assert.Error(t, err, bad)
	}
}
