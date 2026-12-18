// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package provider

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func TestAccSpaceResource(t *testing.T) {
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
				Config: testAccSpaceResourceConfig(orgID, "one"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("mondoo_space.test", "name", "one"),
					resource.TestCheckResourceAttr("mondoo_space.test", "org_id", orgID),
				),
			},
			// ImportState testing
			{
				ResourceName:      "mondoo_space.test",
				ImportState:       true,
				ImportStateVerify: true,
			},
			// ImportState testing with the space MRN, as the docs show it
			{
				ResourceName:      "mondoo_space.test",
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateIdFunc: func(s *terraform.State) (string, error) {
					rs, ok := s.RootModule().Resources["mondoo_space.test"]
					if !ok {
						return "", fmt.Errorf("mondoo_space.test not found in state")
					}
					return rs.Primary.Attributes["mrn"], nil
				},
			},
			// Update and Read testing
			{
				Config: testAccSpaceResourceConfig(orgID, "two"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("mondoo_space.test", "name", "two"),
				),
			},
			// Delete testing automatically occurs in TestCase
		},
	})
}

func testAccSpaceResourceConfig(resourceOrgID string, name string) string {
	return fmt.Sprintf(`
resource "mondoo_space" "test" {
  org_id = %[1]q
  name = %[2]q
}
`, resourceOrgID, name)
}

func TestAccSpaceWithIDResource(t *testing.T) {
	orgID, err := getOrgId()
	if err != nil {
		t.Fatal(err)
	}

	// A deleted space keeps its ID, so every run uses one up for good: draw from
	// a space far too large to run out of, not a few thousand numbers.
	customSpaceID := "my-custom-space-id-" + acctest.RandStringFromCharSet(8, acctest.CharSetAlphaNum)

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			// Create Space with custom ID
			{
				Config: testAccSpaceResourceConfigWithID(orgID, customSpaceID, "one"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("mondoo_space.test", "name", "one"),
					resource.TestCheckResourceAttr("mondoo_space.test", "id", customSpaceID),
				),
			},
			// Update and Read testing
			{
				Config: testAccSpaceResourceConfigWithID(orgID, customSpaceID, "two"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("mondoo_space.test", "name", "two"),
					resource.TestCheckResourceAttr("mondoo_space.test", "id", customSpaceID),
				),
			},
			// Delete testing automatically occurs in TestCase
		},
	})
}

func testAccSpaceResourceConfigWithID(resourceOrgID string, id string, name string) string {
	return fmt.Sprintf(`
resource "mondoo_space" "test" {
  org_id = %[1]q
  id     = %[2]q
  name   = %[3]q
}
`, resourceOrgID, id, name)
}

func TestAccSpaceResourceWithAnnotations(t *testing.T) {
	orgID, err := getOrgId()
	if err != nil {
		t.Fatal(err)
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			// Create with annotations
			{
				Config: testAccSpaceResourceConfigWithAnnotations(orgID, "tagged-space", map[string]string{
					"env":  "test",
					"team": "engineering",
				}),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("mondoo_space.test", "name", "tagged-space"),
					resource.TestCheckResourceAttr("mondoo_space.test", "annotations.env", "test"),
					resource.TestCheckResourceAttr("mondoo_space.test", "annotations.team", "engineering"),
				),
			},
			// ImportState testing
			{
				ResourceName:      "mondoo_space.test",
				ImportState:       true,
				ImportStateVerify: true,
			},
			// Update annotations
			{
				Config: testAccSpaceResourceConfigWithAnnotations(orgID, "tagged-space", map[string]string{
					"env":     "production",
					"project": "alpha",
				}),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("mondoo_space.test", "name", "tagged-space"),
					resource.TestCheckResourceAttr("mondoo_space.test", "annotations.env", "production"),
					resource.TestCheckResourceAttr("mondoo_space.test", "annotations.project", "alpha"),
					resource.TestCheckNoResourceAttr("mondoo_space.test", "annotations.team"),
				),
			},
			// Delete testing automatically occurs in TestCase
		},
	})
}

func testAccSpaceResourceConfigWithAnnotations(resourceOrgID string, name string, annotations map[string]string) string {
	annotationsHCL := ""
	for k, v := range annotations {
		annotationsHCL += fmt.Sprintf("    %q = %q\n", k, v)
	}
	return fmt.Sprintf(`
resource "mondoo_space" "test" {
  org_id = %[1]q
  name   = %[2]q

  annotations = {
%[3]s  }
}
`, resourceOrgID, name, annotationsHCL)
}

func TestAccSpaceResourceWithSettings(t *testing.T) {
	orgID, err := getOrgId()
	if err != nil {
		t.Fatal(err)
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			// Create and Read testing with all settings enabled
			{
				Config: testAccSpaceResourceConfigWithSettings(orgID, "one",
					true, true, true, true, true, true, true, true, true,
				),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("mondoo_space.test", "name", "one"),
					resource.TestCheckResourceAttr("mondoo_space.test", "org_id", orgID),
					resource.TestCheckResourceAttr("mondoo_space.test", "space_settings.terminated_assets_configuration.cleanup", "true"),
					resource.TestCheckResourceAttr("mondoo_space.test", "space_settings.garbage_collect_assets_configuration.enabled", "true"),
					resource.TestCheckResourceAttr("mondoo_space.test", "space_settings.exceptions_configuration.require_approval", "true"),
					resource.TestCheckResourceAttr("mondoo_space.test", "space_settings.exceptions_configuration.allow_indefinite_valid_until", "true"),
					resource.TestCheckResourceAttr("mondoo_space.test", "space_settings.exceptions_configuration.allow_self_approval", "true"),
				),
			},
			// ImportState testing
			{
				ResourceName:      "mondoo_space.test",
				ImportState:       true,
				ImportStateVerify: true,
			},
			// Update and Read testing with all settings disabled
			{
				Config: testAccSpaceResourceConfigWithSettings(orgID, "two",
					false, false, false, false, false, false, false, false, false,
				),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("mondoo_space.test", "name", "two"),
					resource.TestCheckResourceAttr("mondoo_space.test", "space_settings.terminated_assets_configuration.cleanup", "false"),
					resource.TestCheckResourceAttr("mondoo_space.test", "space_settings.garbage_collect_assets_configuration.enabled", "false"),
					resource.TestCheckResourceAttr("mondoo_space.test", "space_settings.exceptions_configuration.require_approval", "false"),
					resource.TestCheckResourceAttr("mondoo_space.test", "space_settings.exceptions_configuration.allow_indefinite_valid_until", "false"),
					resource.TestCheckResourceAttr("mondoo_space.test", "space_settings.exceptions_configuration.allow_self_approval", "false"),
				),
			},
			// Delete testing automatically occurs in TestCase
		},
	})
}

func testAccSpaceResourceConfigWithSettings(resourceOrgID string, name string,
	terminated, unused, garbage, vuln, eol, cases,
	requireApproval, allowIndefinite, allowSelfApproval bool,
) string {
	return fmt.Sprintf(`
resource "mondoo_space" "test" {
  org_id = %[1]q
  name = %[2]q

  space_settings = {
    terminated_assets_configuration = {
      cleanup = %[3]t
    }
    unused_service_accounts_configuration = {
      cleanup = %[4]t
    }
    garbage_collect_assets_configuration = {
      enabled    = %[5]t
      after_days = 30
    }
    platform_vulnerability_configuration = {
      enabled = %[6]t
    }
    eol_assets_configuration = {
      enabled           = %[7]t
      months_in_advance = 6
    }
    cases_configuration = {
      auto_create        = %[8]t
      aggregation_window = 0
    }
    exceptions_configuration = {
      require_approval             = %[9]t
      allow_indefinite_valid_until = %[10]t
      allow_self_approval          = %[11]t
    }
  }
}
`, resourceOrgID, name,
		terminated, unused, garbage, vuln, eol, cases,
		requireApproval, allowIndefinite, allowSelfApproval,
	)
}

func TestSpaceMrnFromImportID(t *testing.T) {
	cases := []struct {
		name    string
		id      string
		want    string
		wantErr bool
	}{
		{name: "space ID", id: "my-space-123456", want: "//captain.api.mondoo.app/spaces/my-space-123456"},
		// The documented import ID. It was prefixed a second time, and the API
		// refused the resulting MRN with PermissionDenied.
		{name: "space MRN", id: "//captain.api.mondoo.app/spaces/my-space-123456", want: "//captain.api.mondoo.app/spaces/my-space-123456"},
		{name: "empty", id: "", wantErr: true},
		{name: "prefix only", id: "//captain.api.mondoo.app/spaces/", wantErr: true},
		{name: "organization MRN", id: "//captain.api.mondoo.app/organizations/my-org-123456", wantErr: true},
		{name: "space MRN with a trailing path", id: "//captain.api.mondoo.app/spaces/my-space-123456/assets/x", wantErr: true},
		{name: "space ID with a space", id: "my space", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := spaceMrnFromImportID(tc.id)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("spaceMrnFromImportID(%q) = %q, want an error", tc.id, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("spaceMrnFromImportID(%q): %v", tc.id, err)
			}
			if got != tc.want {
				t.Errorf("spaceMrnFromImportID(%q) = %q, want %q", tc.id, got, tc.want)
			}
		})
	}
}
