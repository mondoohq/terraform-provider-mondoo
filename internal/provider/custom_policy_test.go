// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package provider

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func TestAccCustomPolicyResource(t *testing.T) {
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
				Config: testAccCustomPolicyResourceConfig(orgID, "./testdata/policy_1.mql.yaml"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("mondoo_custom_policy.my_policy", "crc32c", "cf4443a2"),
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
				Config: testAccCustomPolicyResourceConfig(orgID, "./testdata/policy_2.mql.yaml"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("mondoo_custom_policy.my_policy", "crc32c", "4a12c92c"),
				),
			},
			// Delete testing automatically occurs in TestCase
		},
	})
}

func testAccCustomPolicyResourceConfig(resourceOrgID, policyPath string) string {
	return fmt.Sprintf(`

resource "mondoo_space" "test" {
  org_id = %[1]q
  name = "registration-token-test"
}

resource "mondoo_custom_policy" "my_policy" {
  space_id = mondoo_space.test.id
  source  =  %[2]q
}
`, resourceOrgID, policyPath)
}

// Changing the file behind source, with the same path, uploads the new
// content. Read used to copy the file's checksum into the state, so the plan
// showed no change and the space kept the old policy.
func TestAccCustomPolicyResourceSourceFileChanged(t *testing.T) {
	orgID, err := getOrgId()
	if err != nil {
		t.Fatal(err)
	}
	policyPath := filepath.Join(t.TempDir(), "policy.mql.yaml")
	copyFile := func(src string) func() {
		return func() {
			data, err := os.ReadFile(src)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(policyPath, data, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	copyFile("./testdata/policy_1.mql.yaml")()

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testAccCustomPolicySourceFileConfig(orgID, policyPath),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("mondoo_custom_policy.my_policy", "crc32c", "cf4443a2"),
					testCheckPolicyName("data.mondoo_policies.uploaded", "Example policy"),
				),
			},
			{
				PreConfig: copyFile("./testdata/policy_2.mql.yaml"),
				Config:    testAccCustomPolicySourceFileConfig(orgID, policyPath),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("mondoo_custom_policy.my_policy", "crc32c", "4a12c92c"),
					testCheckPolicyName("data.mondoo_policies.uploaded", "Example policy 2"),
				),
			},
		},
	})
}

func testAccCustomPolicySourceFileConfig(resourceOrgID, policyPath string) string {
	return fmt.Sprintf(`
resource "mondoo_space" "test" {
  org_id = %[1]q
  name   = "custom-policy-source-file-changed"
}

resource "mondoo_custom_policy" "my_policy" {
  space_id = mondoo_space.test.id
  source   = %[2]q
}

data "mondoo_policies" "uploaded" {
  space_id     = mondoo_space.test.id
  catalog_type = "POLICY"

  depends_on = [mondoo_custom_policy.my_policy]
}
`, resourceOrgID, policyPath)
}

// testCheckPolicyName checks that the policies data source lists a policy with
// the given name, so the check reads what the space holds, not the state.
func testCheckPolicyName(name, policyName string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[name]
		if !ok {
			return fmt.Errorf("%s not found in state", name)
		}
		for key, value := range rs.Primary.Attributes {
			if strings.HasSuffix(key, ".policy_name") && value == policyName {
				return nil
			}
		}
		return fmt.Errorf("%s lists no policy named %q", name, policyName)
	}
}

func TestSourceChanged(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "p.mql.yaml")
	if err := os.WriteFile(file, []byte("policies: []\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	same := types.StringValue(newCrc32Checksum([]byte("policies: []\n")))

	cases := []struct {
		name     string
		source   types.String
		uploaded types.String
		want     bool
		wantErr  bool
	}{
		{name: "file unchanged", source: types.StringValue(file), uploaded: same, want: false},
		{name: "file changed", source: types.StringValue(file), uploaded: types.StringValue("cf4443a2"), want: true},
		{name: "nothing uploaded yet", source: types.StringValue(file), uploaded: types.StringNull(), want: true},
		{name: "content instead of source", source: types.StringNull(), uploaded: same, want: false},
		{name: "source not known yet", source: types.StringUnknown(), uploaded: same, want: false},
		{name: "file missing", source: types.StringValue(filepath.Join(dir, "missing.yaml")), uploaded: same, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := sourceChanged(tc.source, tc.uploaded)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("sourceChanged = %t, want an error", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("sourceChanged: %v", err)
			}
			if got != tc.want {
				t.Errorf("sourceChanged = %t, want %t", got, tc.want)
			}
		})
	}
}
