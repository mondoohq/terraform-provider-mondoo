// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package provider

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testChannel = `{"mrn":"//captain.api.mondoo.app/spaces/s1/teams/ops/contactchannels/c1","kind":"EMAIL",
	"target":{"address":"oncall@example.com"},"verified":false,"doNotUse":false,"primary":false}`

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
