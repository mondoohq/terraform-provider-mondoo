// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package provider

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestAccPolicyAssignmentResource(t *testing.T) {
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
				Config: testAccPolicyAssignmentResourceConfig(orgID, "enabled"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("mondoo_policy_assignment.space", "state", "enabled"),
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
				Config: testAccPolicyAssignmentResourceConfig(orgID, "disabled"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("mondoo_policy_assignment.space", "state", "disabled"),
				),
			},
			// Delete testing automatically occurs in TestCase
		},
	})
}

func testAccPolicyAssignmentResourceConfig(resourceOrgID string, state string) string {
	return fmt.Sprintf(`

resource "mondoo_space" "test" {
  org_id = %[1]q
  name = "registration-token-test"
}

resource "mondoo_policy_assignment" "space" {
  space_id = mondoo_space.test.id

  policies = [
    "//policy.api.mondoo.app/policies/mondoo-aws-security",
  ]

  state = %[2]q

  depends_on = [
    mondoo_space.test
  ]
}
`, resourceOrgID, state)
}

func TestAccPolicyAssignmentResourceWithScopeMrn(t *testing.T) {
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
				Config: testAccPolicyAssignmentResourceWithScopeMrnConfig(orgID, "enabled"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("mondoo_policy_assignment.scope_mrn", "state", "enabled"),
				),
			},
			// Update and Read testing
			{
				Config: testAccPolicyAssignmentResourceWithScopeMrnConfig(orgID, "disabled"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("mondoo_policy_assignment.scope_mrn", "state", "disabled"),
				),
			},
			// Delete testing automatically occurs in TestCase
		},
	})
}

func testAccPolicyAssignmentResourceWithScopeMrnConfig(orgID string, state string) string {
	return fmt.Sprintf(`
resource "mondoo_space" "scope_mrn_test" {
  org_id = %[1]q
  name   = "scope-mrn-policy-test"
}

resource "mondoo_policy_assignment" "scope_mrn" {
  scope_mrn = mondoo_space.scope_mrn_test.mrn

  policies = [
    "//policy.api.mondoo.app/policies/mondoo-aws-security",
  ]

  state = %[2]q

  depends_on = [
    mondoo_space.scope_mrn_test
  ]
}
`, orgID, state)
}

// risk-factors is a built-in policy that activePolicies leaves out. Read must
// still see it as assigned: the test framework fails a step whose plan is not
// empty after apply.
func TestAccPolicyAssignmentRiskFactors(t *testing.T) {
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
resource "mondoo_space" "risk_factors" {
  org_id = %[1]q
  name   = "policy-assignment-risk-factors"
}

resource "mondoo_policy_assignment" "risk_factors" {
  scope_mrn = mondoo_space.risk_factors.mrn

  policies = [
    "//policy.api.mondoo.app/policies/mondoo-aws-security",
    "//policy.api.mondoo.app/policies/risk-factors",
  ]
}
`, orgID),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("mondoo_policy_assignment.risk_factors", "state", "enabled"),
				),
			},
		},
	})
}

func TestRemovedEntries(t *testing.T) {
	cases := []struct {
		name           string
		prior, planned []string
		want           []string
	}{
		{name: "one removed", prior: []string{"a", "b", "c"}, planned: []string{"a", "c"}, want: []string{"b"}},
		{name: "keeps the order of prior", prior: []string{"c", "b", "a"}, planned: []string{"b"}, want: []string{"c", "a"}},
		{name: "only additions", prior: []string{"a"}, planned: []string{"a", "b"}, want: []string{}},
		{name: "same list in another order", prior: []string{"a", "b"}, planned: []string{"b", "a"}, want: []string{}},
		{name: "all removed", prior: []string{"a", "b"}, planned: []string{}, want: []string{"a", "b"}},
		{name: "no prior", prior: nil, planned: []string{"a"}, want: []string{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := removedEntries(tc.prior, tc.planned)
			if got == nil {
				t.Fatalf("removedEntries returned nil, want an empty list")
			}
			if fmt.Sprint(got) != fmt.Sprint(tc.want) {
				t.Errorf("removedEntries(%v, %v) = %v, want %v", tc.prior, tc.planned, got, tc.want)
			}
		})
	}
}
