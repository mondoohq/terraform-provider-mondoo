// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package provider

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	mondoov1 "go.mondoo.com/mondoo-go"
)

const testOrgGithubMrn = "//integration.api.mondoo.app/organizations/lunalectric/integrations/2Abd08lk860"

func TestGithubAppSchemasAreValid(t *testing.T) {
	for _, r := range []resource.Resource{NewIntegrationGithubAppResource(), NewGithubRemediationRepositoryResource()} {
		var resp resource.SchemaResponse
		r.Schema(context.Background(), resource.SchemaRequest{}, &resp)
		require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
		assert.False(t, resp.Schema.ValidateImplementation(context.Background()).HasError())
	}
}

// The documents must match the API's GraphQL schema, so they are pinned here.

func TestGetGithubAppIntegrationRequest(t *testing.T) {
	c, got := newGraphqlTestClient(t, `{"data":{"clientIntegration":{"integration":{
		"mrn":"`+testOrgGithubMrn+`","name":"GitHub","type":"GITHUB","configurationOptions":{
		"type":"ORG","owner":"lunalectric","githubOrganization":"lunalectric","reposAllowList":null,"reposDenyList":["legacy-*"],
		"githubDiscoverTerraform":true,"githubDiscoverK8sManifests":false,"enableCodeScan":false,"enableSecretScan":true,
		"enableVulnScan":true,"enableFixes":false,"installationId":"4242"}}}}}`)

	in, err := c.getGithubAppIntegration(context.Background(), testOrgGithubMrn)
	require.NoError(t, err)
	assert.Equal(t,
		`query($mrn:String!){clientIntegration(input: {mrn: $mrn}){integration{mrn,name,type,configurationOptions{... on GithubConfigurationOptions{type,owner,githubOrganization: organization,reposAllowList,reposDenyList,githubDiscoverTerraform: discoverTerraform,githubDiscoverK8sManifests: discoverK8sManifests,enableCodeScan,enableSecretScan,enableVulnScan,enableFixes,installationId}}}}}`,
		got.Query)

	var m integrationGithubAppResourceModel
	require.NoError(t, m.fromAPI(in))
	assert.Equal(t, "lunalectric", m.OrgID.ValueString())
	assert.Equal(t, "4242", m.InstallationID.ValueString())
	assert.True(t, m.RepositoryAllowList.IsNull(), "an unset list stays null so it does not plan a change")
	assert.Equal(t, ConvertListValue([]string{"legacy-*"}), m.RepositoryDenyList)
	assert.True(t, m.EnableSecretScan.ValueBool())
}

func TestGithubAppFromAPIRefusesWhatItMustNotManage(t *testing.T) {
	app := func() *githubAppIntegration {
		id := "4242"
		in := &githubAppIntegration{Mrn: testOrgGithubMrn, Type: "GITHUB"}
		in.ConfigurationOptions.Github.InstallationId = &id
		return in
	}
	var m integrationGithubAppResourceModel

	tokenBased := app()
	tokenBased.ConfigurationOptions.Github.InstallationId = nil
	assert.ErrorContains(t, m.fromAPI(tokenBased), "no GitHub App installation")

	other := app()
	other.Type = "AWS"
	assert.ErrorContains(t, m.fromAPI(other), "not GitHub")

	inSpace := app()
	inSpace.Mrn = "//integration.api.mondoo.app/spaces/hungry-poet-123456/integrations/2Abd08lk860"
	assert.ErrorContains(t, m.fromAPI(inSpace), "not an organization-level")

	assert.NoError(t, m.fromAPI(app()))
}

func TestGithubAppCreateExplainsImport(t *testing.T) {
	var resp resource.CreateResponse
	NewIntegrationGithubAppResource().Create(context.Background(), resource.CreateRequest{}, &resp)
	require.True(t, resp.Diagnostics.HasError())
	assert.Contains(t, resp.Diagnostics[0].Detail(), "terraform import")
}

func TestSetupGithubRemediationRepositoryRequest(t *testing.T) {
	c, got := newGraphqlTestClient(t, `{"data":{"setupGithubRemediationRepository":{"repository":{
		"fullName":"lunalectric/infra","githubRepoId":"99","spaceMrn":"//captain.api.mondoo.app/spaces/s1",
		"keyMode":"MONDOO_PROVISIONED","publicKey":"ssh-ed25519 AAAA","serviceAccountMrn":"//sa","setUpAt":"2026-12-09T00:00:00Z"}}}}`)

	repo, err := c.setupGithubRemediationRepository(context.Background(), mondoov1.SetupGithubRemediationRepositoryInput{
		IntegrationMrn: testOrgGithubMrn,
		Repository:     "lunalectric/infra",
		SpaceMrn:       "//captain.api.mondoo.app/spaces/s1",
		KeyMode:        mondoov1.GithubRemediationKeyModeMondooProvisioned,
	})
	require.NoError(t, err)
	assert.Equal(t,
		`mutation($input:SetupGithubRemediationRepositoryInput!){setupGithubRemediationRepository(input: $input){repository{fullName,githubRepoId,spaceMrn,keyMode,publicKey,serviceAccountMrn,setUpAt}}}`,
		got.Query)
	assert.JSONEq(t, `{"integrationMrn":"`+testOrgGithubMrn+`","repository":"lunalectric/infra","spaceMrn":"//captain.api.mondoo.app/spaces/s1","keyMode":"MONDOO_PROVISIONED"}`,
		string(got.Variables["input"]))

	var m githubRemediationRepositoryModel
	m.fromAPI(repo)
	assert.Equal(t, "s1", m.SpaceID.ValueString())
	assert.Equal(t, "ssh-ed25519 AAAA", m.PublicKey.ValueString())
}

func TestGetGithubRemediationRepositoryMatchesNameCaseInsensitively(t *testing.T) {
	c, got := newGraphqlTestClient(t, `{"data":{"githubRemediationRepositories":[
		{"fullName":"lunalectric/other","githubRepoId":"1","spaceMrn":"//s","keyMode":"CUSTOMER_MANAGED"},
		{"fullName":"Lunalectric/Infra","githubRepoId":"99","spaceMrn":"//s","keyMode":"CUSTOMER_MANAGED"}]}}`)

	repo, err := c.getGithubRemediationRepository(context.Background(), testOrgGithubMrn, "lunalectric/infra")
	require.NoError(t, err)
	assert.Equal(t,
		`query($integrationMrn:String!){githubRemediationRepositories(integrationMrn: $integrationMrn){fullName,githubRepoId,spaceMrn,keyMode,publicKey,serviceAccountMrn,setUpAt}}`,
		got.Query)
	require.NotNil(t, repo)
	assert.Equal(t, "99", repo.GithubRepoId)

	missing, err := c.getGithubRemediationRepository(context.Background(), testOrgGithubMrn, "lunalectric/gone")
	require.NoError(t, err)
	assert.Nil(t, missing)
}

func TestRemoveGithubRemediationRepositoryRequest(t *testing.T) {
	c, got := newGraphqlTestClient(t, `{"data":{"removeGithubRemediationRepository":true}}`)
	require.NoError(t, c.removeGithubRemediationRepository(context.Background(), testOrgGithubMrn, "lunalectric/infra"))
	assert.Equal(t,
		`mutation($input:GithubRemediationRepositoryInput!){removeGithubRemediationRepository(input: $input)}`,
		got.Query)
}

func TestRemediationRepositoryKeepsConfiguredCase(t *testing.T) {
	m := githubRemediationRepositoryModel{Repository: types.StringValue("lunalectric/infra")}
	m.fromAPI(&githubRemediationRepositoryPayload{FullName: "Lunalectric/Infra"})
	assert.Equal(t, "lunalectric/infra", m.Repository.ValueString(), "a case-only difference must not plan a replace")

	m.fromAPI(&githubRemediationRepositoryPayload{FullName: "lunalectric/renamed"})
	assert.Equal(t, "lunalectric/renamed", m.Repository.ValueString())
}

func TestSplitRemediationRepositoryID(t *testing.T) {
	mrn, repo, ok := splitRemediationRepositoryID(testOrgGithubMrn + "/lunalectric/infra")
	assert.True(t, ok)
	assert.Equal(t, testOrgGithubMrn, mrn)
	assert.Equal(t, "lunalectric/infra", repo)

	for _, bad := range []string{"lunalectric/infra", testOrgGithubMrn, testOrgGithubMrn + "/infra", "//not-an-mrn/a/b/owner/name", testOrgGithubMrn + "/-owner/name"} {
		_, _, ok := splitRemediationRepositoryID(bad)
		assert.False(t, ok, bad)
	}
}
