// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package provider

import (
	"fmt"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/stretchr/testify/assert"
)

func TestExceptionResource(t *testing.T) {
	const address = "mondoo_exception.windows_defender_exception"
	tomorrow := time.Now().Add(24 * time.Hour).Format("2006-01-02")
	var createdId string

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			// Create and Read testing
			{
				Config: testCreateException(accSpace.ID(), accSpace.MRN(), "RISK_ACCEPTED", tomorrow),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "action", "RISK_ACCEPTED"),
					resource.TestCheckResourceAttrWith(address, "exception_id", func(value string) error {
						if value == "" {
							return fmt.Errorf("exception_id is empty")
						}
						createdId = value
						return nil
					}),
				),
			},
			// Update testing: an update replaces the exception in Mondoo, so the
			// state must hold the new exception's ID, and the next plan is empty.
			{
				Config: testCreateException(accSpace.ID(), accSpace.MRN(), "FALSE_POSITIVE", tomorrow),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "action", "FALSE_POSITIVE"),
					resource.TestCheckResourceAttrWith(address, "exception_id", func(value string) error {
						if value == "" || value == createdId {
							return fmt.Errorf("exception_id is %q after the update, want the new exception's ID (created as %q)", value, createdId)
						}
						return nil
					}),
				),
			},
			// No valid_until: an exception without an end date ("Indefinitely").
			{
				Config: testCreateException(accSpace.ID(), accSpace.MRN(), "FALSE_POSITIVE", ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "action", "FALSE_POSITIVE"),
					resource.TestCheckNoResourceAttr(address, "valid_until"),
				),
			},
			// // import testing
			// {
			// 	Config:       importException(accSpace.ID()),
			// 	ResourceName: "mondoo_exception.windows_defender_exception",
			// 	ImportStateIdFunc: func(s *terraform.State) (string, error) {
			// 		return s.RootModule().Resources["mondoo_exception.windows_defender_exception"].Primary.Attributes["exception_id"], nil
			// 	},

			// 	ImportStateVerifyIdentifierAttribute: "exception_id",
			// 	ImportState:                          true,
			// 	ImportStateVerify:                    true,
			// },
		},
	})
}

func TestSpaceMrnForScope(t *testing.T) {
	tests := []struct {
		name    string
		scope   string
		want    string
		wantErr bool
	}{
		{
			name:  "space MRN",
			scope: "//captain.api.mondoo.app/spaces/test-space-123",
			want:  "//captain.api.mondoo.app/spaces/test-space-123",
		},
		{
			name:  "asset MRN",
			scope: "//assets.api.mondoo.app/spaces/test-space-123/assets/2Xb4kz9dTzbqdTcLpH4mPzNw0Qj",
			want:  "//captain.api.mondoo.app/spaces/test-space-123",
		},
		{
			name:  "workspace MRN",
			scope: "//captain.api.mondoo.app/spaces/test-space-123/workspaces/test-workspace",
			want:  "//captain.api.mondoo.app/spaces/test-space-123",
		},
		{
			name:    "organization MRN has no space",
			scope:   "//captain.api.mondoo.app/organizations/test-org",
			wantErr: true,
		},
		{
			name:    "space MRN without an ID",
			scope:   "//captain.api.mondoo.app/spaces/",
			wantErr: true,
		},
		{
			name:    "space ID instead of an MRN",
			scope:   "test-space-123",
			wantErr: true,
		},
		{
			name:    "empty",
			scope:   "",
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := spaceMrnForScope(tt.scope)
			if tt.wantErr {
				assert.Error(t, err)
				return
			}
			assert.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestValidUntilTimestamp(t *testing.T) {
	cet := time.FixedZone("CET", 3600)

	t.Run("unset means no end date", func(t *testing.T) {
		got, err := validUntilTimestamp("", time.Now())
		assert.NoError(t, err)
		assert.Nil(t, got)
	})

	t.Run("date at the current time of day in UTC", func(t *testing.T) {
		now := time.Date(2026, 12, 15, 1, 2, 3, 0, cet)
		got, err := validUntilTimestamp("2027-03-31", now)
		assert.NoError(t, err)
		if assert.NotNil(t, got) {
			assert.Equal(t, "2027-03-31T00:02:03Z", *got)
		}
	})

	t.Run("invalid date", func(t *testing.T) {
		_, err := validUntilTimestamp("2027-13-01", time.Now())
		assert.Error(t, err)
	})
}

// func importException(spaceId string) string {
// 	return fmt.Sprintf(`
// provider "mondoo" {
//   space = "%s"
// }
// resource "mondoo_exception" "windows_defender_exception" {
// }
// `, spaceId)
// }

func testCreateException(spaceId string, spaceMrn string, action string, validUntil string) string {
	validUntilLine := ""
	if validUntil != "" {
		validUntilLine = fmt.Sprintf("valid_until = %q", validUntil)
	}
	return fmt.Sprintf(`
		resource "mondoo_policy_assignment" "cis_policy_assignment_enabled" {
		space_id = "%s"
		policies = [
			"//policy.api.mondoo.app/policies/cis-microsoft-azure-windows-server-2022-dc-level-1",
			"//policy.api.mondoo.app/policies/cis-microsoft-azure-windows-server-2022-ms-level-1",
			"//policy.api.mondoo.app/policies/mondoo-edr-policy",
		]

		state = "enabled"
		}

		# Set exceptions for Windows policies in the space
		resource "mondoo_exception" "windows_defender_exception" {
		justification = "Windows Defender is disabled. Other EDR is used/configured instead."
		scope_mrn =  "%s"
		action        = "%s"
		%s
		check_mrns = [
			"//policy.api.mondoo.app/queries/cis-microsoft-azure-windows-server-2022--2.3.1.1",
			"//policy.api.mondoo.app/queries/cis-microsoft-azure-windows-server-2022--2.3.1.3",
		]
		depends_on = [
			mondoo_policy_assignment.cis_policy_assignment_enabled
		]
		}
		`, spaceId, spaceMrn, action, validUntilLine)
}
