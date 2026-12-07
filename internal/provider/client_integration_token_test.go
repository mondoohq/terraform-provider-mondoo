// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package provider

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Issuing a token creates a credential or a single-use ticket, so the client
// must send the mutation, with the integration's MRN in the input.
func TestIssueClientIntegrationTokenRequest(t *testing.T) {
	c, got := newGraphqlTestClient(t, `{"data":{"issueClientIntegrationToken":{"token":"issued"}}}`)

	token, err := c.IssueClientIntegrationToken(context.Background(), "//captain.api.mondoo.app/spaces/s/integrations/i", true)
	require.NoError(t, err)

	assert.Equal(t,
		`mutation($input:GetClientIntegrationTokenInput!){issueClientIntegrationToken(input: $input){token}}`,
		got.Query)
	assert.JSONEq(t, `{"mrn":"//captain.api.mondoo.app/spaces/s/integrations/i","longLivedToken":true}`, string(got.Variables["input"]))
	require.NotNil(t, token)
	assert.Equal(t, "issued", string(token.Token))
}
