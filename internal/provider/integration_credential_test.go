// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package provider

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIntegrationCredentialMrn(t *testing.T) {
	for name, tc := range map[string]struct{ credentials, want string }{
		"stored credential": {`[{"purpose":"other","mrn":"other-mrn"},{"purpose":"default","mrn":"default-mrn"}]`, "default-mrn"},
		"own secret":        {`[]`, ""},
		"null":              {`null`, ""},
	} {
		t.Run(name, func(t *testing.T) {
			c, got := newGraphqlTestClient(t, `{"data":{"clientIntegration":{"integration":{"mrn":"integration-mrn","credentials":`+tc.credentials+`}}}}`)
			integration, err := c.GetClientIntegration(context.Background(), "integration-mrn")
			require.NoError(t, err)
			assert.Equal(t, tc.want, integration.CredentialMrn())
			assert.Contains(t, got.Query, "credentials{purpose,mrn}")
		})
	}
}

// integrationCredentialInUse asks the API which stored credential the
// integration uses. State can't tell, because the API stores an inline secret
// as a credential without reporting it.
func integrationCredentialInUse(s *terraform.State, address string) (string, error) {
	rs, ok := s.RootModule().Resources[address]
	if !ok {
		return "", fmt.Errorf("%s is not in state", address)
	}
	client, err := mondooClient()
	if err != nil {
		return "", err
	}
	integration, err := (&ExtendedGqlClient{Client: client}).GetClientIntegration(context.Background(), rs.Primary.Attributes["mrn"])
	if err != nil {
		return "", err
	}
	return integration.CredentialMrn(), nil
}

// TestAccIntegrationSwitchToCredential moves an integration from its inline
// secret to a credential that is created in the same apply.
func TestAccIntegrationSwitchToCredential(t *testing.T) {
	const credential = "mondoo_credential_okta_api_token.test"
	const integration = "mondoo_integration_okta.test"
	provider := fmt.Sprintf("provider \"mondoo\" {\n  space = %q\n}\n", accSpace.ID())
	mrn := newCompareMrn(integration)
	var stored string

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: provider + `
resource "mondoo_integration_okta" "test" {
  name         = "switch-to-credential"
  organization = "dev-123456.okta.com"
  token        = "placeholder-1"
}
`,
				ConfigPlanChecks:  expectAction(integration, plancheck.ResourceActionCreate),
				ConfigStateChecks: []statecheck.StateCheck{mrn.same()},
				Check: func(s *terraform.State) (err error) {
					if stored, err = integrationCredentialInUse(s, integration); err == nil && stored == "" {
						err = errors.New("the API did not store the inline secret as a credential")
					}
					return err
				},
			},
			{
				Config: provider + `
resource "mondoo_credential_okta_api_token" "test" {
  name      = "switch-to-credential"
  domain    = "dev-123456.okta.com"
  api_token = "placeholder-2"
}
resource "mondoo_integration_okta" "test" {
  name           = "switch-to-credential"
  credential_mrn = mondoo_credential_okta_api_token.test.mrn
}
`,
				ConfigPlanChecks:  expectAction(integration, plancheck.ResourceActionUpdate),
				ConfigStateChecks: []statecheck.StateCheck{mrn.same()},
				Check: func(s *terraform.State) error {
					want, err := credentialMrn(credential)(s)
					if err != nil {
						return err
					}
					got, err := integrationCredentialInUse(s, integration)
					if err != nil {
						return err
					}
					if got != want || got == stored {
						return fmt.Errorf("the integration uses credential %q, want %q; before the switch it used %q", got, want, stored)
					}
					return nil
				},
			},
		},
	})
}
