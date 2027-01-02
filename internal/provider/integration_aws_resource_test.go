// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package provider

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testAwsRoleArn = "arn:aws:iam::123456789012:role/example"

// TestIntegrationAwsGetConfigurationOptions_Role compares the JSON sent to the
// API, because state holds the configured external ID even if it is never sent.
func TestIntegrationAwsGetConfigurationOptions_Role(t *testing.T) {
	for _, tc := range []struct {
		name       string
		externalID types.String
		want       string
	}{
		{
			name:       "external ID",
			externalID: types.StringValue("example-external-id"),
			want:       `{"roleCredential":{"role":"arn:aws:iam::123456789012:role/example","externalId":"example-external-id"}}`,
		},
		{
			name:       "no external ID",
			externalID: types.StringNull(),
			want:       `{"roleCredential":{"role":"arn:aws:iam::123456789012:role/example"}}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := integrationAwsResourceModel{
				Credential: &integrationAwsCredentialModel{
					Role: &roleCredentialModel{
						RoleArn:    types.StringValue(testAwsRoleArn),
						ExternalId: tc.externalID,
					},
				},
			}

			got, err := json.Marshal(m.GetConfigurationOptions())
			require.NoError(t, err)
			assert.JSONEq(t, tc.want, string(got))
		})
	}
}

func TestAccAwsIntegrationResource_Role(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			// Create and Read testing. The API rejects a role without an external ID.
			{
				Config: testAccAwsIntegrationResourceRoleConfig(accSpace.ID(), "one", "example-external-id-one"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("mondoo_integration_aws.test", "name", "one"),
					resource.TestCheckResourceAttr("mondoo_integration_aws.test", "space_id", accSpace.ID()),
					resource.TestCheckResourceAttr("mondoo_integration_aws.test", "credentials.role.role_arn", testAwsRoleArn),
					resource.TestCheckResourceAttr("mondoo_integration_aws.test", "credentials.role.external_id", "example-external-id-one"),
				),
			},
			// Update and Read testing
			{
				Config: testAccAwsIntegrationResourceRoleConfig(accSpace.ID(), "two", "example-external-id-two"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("mondoo_integration_aws.test", "name", "two"),
					resource.TestCheckResourceAttr("mondoo_integration_aws.test", "credentials.role.external_id", "example-external-id-two"),
				),
			},
			// Delete testing automatically occurs in TestCase
		},
	})
}

func testAccAwsIntegrationResourceRoleConfig(spaceID, intName, externalID string) string {
	return fmt.Sprintf(`
resource "mondoo_integration_aws" "test" {
  space_id = %[1]q
  name     = %[2]q
  credentials = {
    role = {
      role_arn    = %[3]q
      external_id = %[4]q
    }
  }
}
`, spaceID, intName, testAwsRoleArn, externalID)
}
