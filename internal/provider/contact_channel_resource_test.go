// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package provider

import (
	"context"
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testChannel = `{"mrn":"//captain.api.mondoo.app/spaces/s1/teams/ops/contactchannels/c1","kind":"EMAIL",
	"target":{"address":"oncall@example.com"},"verified":false,"doNotUse":false,"primary":false}`

func TestAccContactChannelResource(t *testing.T) {
	config := func(email string) string {
		return fmt.Sprintf(`
resource "mondoo_team" "ops" {
  name      = "contact-channel-test-ops"
  scope_mrn = %q
}

resource "mondoo_contact_channel" "oncall" {
  subject_mrn = mondoo_team.ops.mrn
  email       = %q
}
`, accSpace.MRN(), email)
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: config("oncall@example.com"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("mondoo_contact_channel.oncall", "mrn"),
					resource.TestCheckResourceAttr("mondoo_contact_channel.oncall", "email", "oncall@example.com"),
					resource.TestCheckResourceAttr("mondoo_contact_channel.oncall", "do_not_use", "false"),
				),
			},
			{
				ResourceName:                         "mondoo_contact_channel.oncall",
				ImportState:                          true,
				ImportStateVerify:                    true,
				ImportStateVerifyIdentifierAttribute: "mrn",
				ImportStateIdFunc: func(s *terraform.State) (string, error) {
					return s.RootModule().Resources["mondoo_contact_channel.oncall"].Primary.Attributes["mrn"], nil
				},
			},
			// Another spelling of the address is the same channel.
			{
				Config: config("OnCall@example.com"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("mondoo_contact_channel.oncall", plancheck.ResourceActionUpdate),
				}},
				Check: resource.TestCheckResourceAttr("mondoo_contact_channel.oncall", "email", "OnCall@example.com"),
			},
		},
	})
}

func TestContactChannelRequests(t *testing.T) {
	ctx := context.Background()

	c, got := newGraphqlTestClient(t, `{"data":{"addContactChannel":`+testChannel+`}}`)
	ch, err := c.AddContactChannel(ctx, "//captain.api.mondoo.app/spaces/s1/teams/ops", "oncall@example.com")
	require.NoError(t, err)
	assert.Equal(t, `mutation($input:AddContactChannelInput!){addContactChannel(input: $input){mrn,kind,target{... on EmailTarget{address}},verified,doNotUse,primary}}`, got.Query)
	assert.JSONEq(t, `{"subjectMrn":"//captain.api.mondoo.app/spaces/s1/teams/ops","target":{"email":{"address":"oncall@example.com"}}}`, string(got.Variables["input"]))
	assert.Equal(t, "oncall@example.com", string(ch.Target.EmailTarget.Address))

	c, got = newGraphqlTestClient(t, `{"data":{"contactChannels":{"edges":[{"node":`+testChannel+`}],"pageInfo":{"hasNextPage":false,"endCursor":"c1"}}}}`)
	found, err := c.GetContactChannel(ctx, "//captain.api.mondoo.app/spaces/s1/teams/ops", "//captain.api.mondoo.app/spaces/s1/teams/ops/contactchannels/c1")
	require.NoError(t, err)
	assert.Equal(t, `query($after:String$first:Int!$subjectMrn:String!){contactChannels(subjectMrn: $subjectMrn, first: $first, after: $after){edges{node{mrn,kind,target{... on EmailTarget{address}},verified,doNotUse,primary}},pageInfo{hasNextPage,endCursor}}}`, got.Query)
	require.NotNil(t, found)

	missing, err := c.GetContactChannel(ctx, "//captain.api.mondoo.app/spaces/s1/teams/ops", "//captain.api.mondoo.app/spaces/s1/teams/ops/contactchannels/gone")
	require.NoError(t, err)
	assert.Nil(t, missing, "a channel that is gone is not an error")

	c, got = newGraphqlTestClient(t, `{"data":{"deleteContactChannel":true}}`)
	require.NoError(t, c.DeleteContactChannel(ctx, "//captain.api.mondoo.app/spaces/s1/teams/ops/contactchannels/c1"))
	assert.Equal(t, `mutation($mrn:String!){deleteContactChannel(mrn: $mrn)}`, got.Query)
}

func TestChannelSubject(t *testing.T) {
	s, ok := channelSubject("//captain.api.mondoo.app/organizations/o1/shadowusers/p1/contactchannels/c1")
	assert.True(t, ok)
	assert.Equal(t, "//captain.api.mondoo.app/organizations/o1/shadowusers/p1", s)

	for _, bad := range []string{"", "//captain.api.mondoo.app/spaces/s1/teams/ops", "/contactchannels/c1", "//t/contactchannels/"} {
		_, ok := channelSubject(bad)
		assert.False(t, ok, bad)
	}
}
