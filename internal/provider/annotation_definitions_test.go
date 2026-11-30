// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package provider

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	tfresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	mondoov1 "go.mondoo.com/mondoo-go"
)

const testAnnotationOrgMrn = "//captain.api.mondoo.app/organizations/my-org-123456"

// TestAccAnnotationDefinitionResources defines a key on the test organization,
// changes it, sets the organization's enforcement mode, imports both, and
// reads them back through the data source. Definitions and the mode apply to
// every space in the organization, so the test runs on a single Terraform
// version in CI, like the organization SLA tests.
func TestAccAnnotationDefinitionResources(t *testing.T) {
	if os.Getenv("RUN_ANNOTATION_DEFINITION_TESTS") != "true" {
		t.Skip("skipping: annotation definition tests only run on a single TF version to avoid parallel conflicts")
	}
	orgID, err := getOrgId()
	if err != nil {
		t.Skip("skipping: no org-scoped service account available")
	}
	orgMrn := orgPrefix + orgID
	key := fmt.Sprintf("tf-acc-environment-%d", os.Getpid())
	const def = "mondoo_annotation_definition.test"
	const mode = "mondoo_annotation_enforcement.test"

	tfresource.Test(t, tfresource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []tfresource.TestStep{
			{
				Config: testAccAnnotationDefinitionConfig(orgMrn, key, "Deployment stage", `["production", "staging"]`, "WARN"),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(def, "scope_mrn", orgMrn),
					tfresource.TestCheckResourceAttr(def, "key", key),
					tfresource.TestCheckResourceAttr(def, "description", "Deployment stage"),
					tfresource.TestCheckResourceAttr(def, "allowed_values.#", "2"),
					tfresource.TestCheckResourceAttr(def, "allowed_values.1", "staging"),
					tfresource.TestCheckResourceAttr(mode, "mode", "WARN"),
					tfresource.TestCheckResourceAttr("data.mondoo_annotation_definitions.org", "enforcement_mode", "WARN"),
					tfresource.TestCheckResourceAttr("data.mondoo_annotation_definitions.org", "enforcement_mode_set_by_mrn", orgMrn),
				),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			// Change the definition in place: any value, no description.
			{
				Config: testAccAnnotationDefinitionConfig(orgMrn, key, "", "null", "DROP"),
				Check: tfresource.ComposeAggregateTestCheckFunc(
					tfresource.TestCheckResourceAttr(def, "description", ""),
					tfresource.TestCheckNoResourceAttr(def, "allowed_values.#"),
					tfresource.TestCheckResourceAttr(mode, "mode", "DROP"),
				),
				ConfigPlanChecks: tfresource.ConfigPlanChecks{
					PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(def, plancheck.ResourceActionUpdate)},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			{
				ResourceName:                         def,
				ImportState:                          true,
				ImportStateId:                        orgMrn + "/" + key,
				ImportStateVerify:                    true,
				ImportStateVerifyIdentifierAttribute: "key",
			},
			{
				ResourceName:                         mode,
				ImportState:                          true,
				ImportStateId:                        orgMrn,
				ImportStateVerify:                    true,
				ImportStateVerifyIdentifierAttribute: "scope_mrn",
			},
		},
	})
}

func testAccAnnotationDefinitionConfig(orgMrn, key, description, allowedValues, mode string) string {
	return fmt.Sprintf(`
resource "mondoo_annotation_definition" "test" {
  scope_mrn      = %[1]q
  key            = %[2]q
  description    = %[3]q
  allowed_values = %[4]s
}

resource "mondoo_annotation_enforcement" "test" {
  scope_mrn = %[1]q
  mode      = %[5]q
}

data "mondoo_annotation_definitions" "org" {
  scope_mrn  = %[1]q
  depends_on = [mondoo_annotation_definition.test, mondoo_annotation_enforcement.test]
}
`, orgMrn, key, description, allowedValues, mode)
}

func TestAnnotationSchemasAreValid(t *testing.T) {
	ctx := context.Background()
	for _, r := range []resource.Resource{&AnnotationDefinitionResource{}, &AnnotationEnforcementResource{}} {
		var resp resource.SchemaResponse
		r.Schema(ctx, resource.SchemaRequest{}, &resp)
		require.False(t, resp.Diagnostics.HasError(), "schema diagnostics: %v", resp.Diagnostics)
		diags := resp.Schema.ValidateImplementation(ctx)
		assert.False(t, diags.HasError(), "schema implementation diagnostics: %v", diags)
	}

	var resp datasource.SchemaResponse
	(&annotationDefinitionsDataSource{}).Schema(ctx, datasource.SchemaRequest{}, &resp)
	require.False(t, resp.Diagnostics.HasError(), "schema diagnostics: %v", resp.Diagnostics)
	assert.False(t, resp.Schema.ValidateImplementation(ctx).HasError())
}

// annotationDefinitionTestConfig builds a raw configuration for the
// definition resource, as Terraform sends it to ValidateConfig. values nil
// leaves allowed_values unset.
func annotationDefinitionTestConfig(t *testing.T, key string, values []string) tfsdk.Config {
	t.Helper()
	ctx := context.Background()
	var resp resource.SchemaResponse
	(&AnnotationDefinitionResource{}).Schema(ctx, resource.SchemaRequest{}, &resp)
	objectType, ok := resp.Schema.Type().TerraformType(ctx).(tftypes.Object)
	require.True(t, ok)

	listType := tftypes.List{ElementType: tftypes.String}
	allowed := tftypes.NewValue(listType, nil)
	if values != nil {
		elems := make([]tftypes.Value, len(values))
		for i, v := range values {
			elems[i] = tftypes.NewValue(tftypes.String, v)
		}
		allowed = tftypes.NewValue(listType, elems)
	}
	return tfsdk.Config{Schema: resp.Schema, Raw: tftypes.NewValue(objectType, map[string]tftypes.Value{
		"scope_mrn":      tftypes.NewValue(tftypes.String, testAnnotationOrgMrn),
		"key":            tftypes.NewValue(tftypes.String, key),
		"description":    tftypes.NewValue(tftypes.String, nil),
		"allowed_values": allowed,
	})}
}

func TestAnnotationDefinitionValidateConfig(t *testing.T) {
	cases := []struct {
		name    string
		key     string
		values  []string
		wantErr string
	}{
		{name: "valid", key: "environment", values: []string{"production", "staging"}},
		{name: "any value", key: "team"},
		{name: "uppercase key", key: "Environment", wantErr: `such as "environment"`},
		{name: "surrounding spaces", key: " environment", wantErr: "lowercase without surrounding spaces"},
		{name: "reserved key", key: "mondoo.com/owner", wantErr: "can't be defined"},
		{name: "values repeat without regard to case", key: "environment", values: []string{"Production", "production"}, wantErr: "the same value"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var resp resource.ValidateConfigResponse
			(&AnnotationDefinitionResource{}).ValidateConfig(context.Background(), resource.ValidateConfigRequest{
				Config: annotationDefinitionTestConfig(t, tc.key, tc.values),
			}, &resp)
			if tc.wantErr == "" {
				assert.False(t, resp.Diagnostics.HasError(), "diagnostics: %v", resp.Diagnostics)
				return
			}
			require.True(t, resp.Diagnostics.HasError())
			assert.Contains(t, resp.Diagnostics.Errors()[0].Detail(), tc.wantErr)
		})
	}
}

func TestSplitAnnotationDefinitionImportID(t *testing.T) {
	scope, key, err := splitAnnotationDefinitionImportID(testAnnotationOrgMrn + "/environment")
	require.NoError(t, err)
	assert.Equal(t, testAnnotationOrgMrn, scope)
	assert.Equal(t, "environment", key)

	scope, key, err = splitAnnotationDefinitionImportID("//platform.api.mondoo.app/team/owner")
	require.NoError(t, err)
	assert.Equal(t, platformMrn, scope)
	assert.Equal(t, "team/owner", key, "a key may contain slashes")

	for _, id := range []string{
		"environment",
		testAnnotationOrgMrn,
		testAnnotationOrgMrn + "/",
		"//platform.api.mondoo.app",
		"//captain.api.mondoo.app/spaces/my-space/environment",
	} {
		_, _, err := splitAnnotationDefinitionImportID(id)
		assert.Error(t, err, id)
	}
}

func TestAnnotationRuleScope(t *testing.T) {
	assert.NoError(t, annotationRuleScope(platformMrn))
	assert.NoError(t, annotationRuleScope(testAnnotationOrgMrn))
	for _, mrn := range []string{"", "my-org-123456", orgPrefix, "//captain.api.mondoo.app/spaces/my-space", testAnnotationOrgMrn + "/x"} {
		assert.Error(t, annotationRuleScope(mrn), mrn)
		assert.False(t, annotationRuleScopeRegexp.MatchString(mrn), mrn)
	}
	assert.True(t, annotationRuleScopeRegexp.MatchString(platformMrn))
	assert.True(t, annotationRuleScopeRegexp.MatchString(testAnnotationOrgMrn))
}

func TestFlattenAnnotationDefinition(t *testing.T) {
	ctx := context.Background()
	var data AnnotationDefinitionResourceModel
	diags := flattenAnnotationDefinition(ctx, &AnnotationDefinitionPayload{Key: "team", Description: "Owning team"}, &data)
	require.False(t, diags.HasError())
	assert.Equal(t, "team", data.Key.ValueString())
	assert.True(t, data.AllowedValues.IsNull(), "no allowed values reads as null")

	diags = flattenAnnotationDefinition(ctx, &AnnotationDefinitionPayload{Key: "environment", AllowedValues: []string{"production"}}, &data)
	require.False(t, diags.HasError())
	var values []string
	require.False(t, data.AllowedValues.ElementsAs(ctx, &values, false).HasError())
	assert.Equal(t, []string{"production"}, values)
}

func TestOwnAnnotationEnforcementMode(t *testing.T) {
	drop := "DROP"
	assert.Equal(t, "OFF", ownAnnotationEnforcementMode(nil))
	assert.Equal(t, "OFF", ownAnnotationEnforcementMode(&AnnotationDefinitionSetPayload{}))
	assert.Equal(t, "DROP", ownAnnotationEnforcementMode(&AnnotationDefinitionSetPayload{OwnEnforcementMode: &drop}))
}

// The queries and mutations must match the API's GraphQL schema, which
// mondoo-go does not carry yet, so the documents are pinned here.

func TestGetAnnotationDefinitionsRequest(t *testing.T) {
	c, got := newGraphqlTestClient(t, `{"data":{"annotationDefinitions":{
		"scopeMrn":"//captain.api.mondoo.app/organizations/my-org-123456",
		"enforcementMode":"DROP",
		"enforcementModeSetByMrn":"//captain.api.mondoo.app/organizations/my-org-123456",
		"ownEnforcementMode":"DROP",
		"definitions":[
			{"key":"environment","description":"Deployment stage","allowedValues":["production"],"source":"PLATFORM","definedAtMrn":"//platform.api.mondoo.app","shadowed":false},
			{"key":"mondoo.com/aws-account-id","description":"","allowedValues":[],"source":"SYSTEM","definedAtMrn":null,"shadowed":false}
		]}}}`)

	set, err := c.GetAnnotationDefinitions(context.Background(), testAnnotationOrgMrn)
	require.NoError(t, err)

	assert.Equal(t,
		`query($scopeMrn:String!){annotationDefinitions(scopeMrn: $scopeMrn){scopeMrn,enforcementMode,enforcementModeSetByMrn,ownEnforcementMode,definitions{key,description,allowedValues,source,definedAtMrn,shadowed}}}`,
		got.Query)
	assert.JSONEq(t, `"//captain.api.mondoo.app/organizations/my-org-123456"`, string(got.Variables["scopeMrn"]))

	assert.Equal(t, "DROP", set.EnforcementMode)
	assert.Equal(t, "DROP", ownAnnotationEnforcementMode(set))
	require.Len(t, set.Definitions, 2)
	assert.Equal(t, []string{"production"}, set.Definitions[0].AllowedValues)
	assert.Nil(t, set.Definitions[1].DefinedAtMrn)

	out := flattenAnnotationDefinitionSet(types.StringValue(testAnnotationOrgMrn), set)
	assert.Equal(t, testAnnotationOrgMrn, out.EnforcementModeSetByMrn.ValueString())
	assert.Equal(t, "PLATFORM", out.Definitions[0].Source.ValueString())
	assert.True(t, out.Definitions[1].DefinedAtMrn.IsNull())
}

func TestGetAnnotationDefinitionRequest(t *testing.T) {
	c, got := newGraphqlTestClient(t, `{"data":{"annotationDefinition":{"key":"environment","description":"","allowedValues":["production","staging"],"source":"ORGANIZATION","definedAtMrn":"//captain.api.mondoo.app/organizations/my-org-123456","shadowed":false}}}`)

	def, err := c.GetAnnotationDefinition(context.Background(), testAnnotationOrgMrn, "environment")
	require.NoError(t, err)
	assert.Equal(t,
		`query($key:String!$scopeMrn:String!){annotationDefinition(scopeMrn: $scopeMrn, key: $key){key,description,allowedValues,source,definedAtMrn,shadowed}}`,
		got.Query)
	assert.JSONEq(t, `"environment"`, string(got.Variables["key"]))
	require.NotNil(t, def)
	assert.Equal(t, []string{"production", "staging"}, def.AllowedValues)
}

func TestGetAnnotationDefinitionNull(t *testing.T) {
	c, _ := newGraphqlTestClient(t, `{"data":{"annotationDefinition":null}}`)
	def, err := c.GetAnnotationDefinition(context.Background(), testAnnotationOrgMrn, "environment")
	require.NoError(t, err)
	assert.Nil(t, def)
}

func TestSetAnnotationDefinitionRequest(t *testing.T) {
	c, got := newGraphqlTestClient(t, `{"data":{"setAnnotationDefinition":{"key":"environment","description":"Deployment stage","allowedValues":["production"],"source":"ORGANIZATION","definedAtMrn":"//captain.api.mondoo.app/organizations/my-org-123456","shadowed":false}}}`)

	values := []mondoov1.String{"production"}
	_, err := c.SetAnnotationDefinition(context.Background(), SetAnnotationDefinitionInput{
		ScopeMrn:      testAnnotationOrgMrn,
		Key:           "environment",
		Description:   mondoov1.NewStringPtr("Deployment stage"),
		AllowedValues: &values,
	})
	require.NoError(t, err)
	assert.Equal(t,
		`mutation($input:SetAnnotationDefinitionInput!){setAnnotationDefinition(input: $input){key,description,allowedValues,source,definedAtMrn,shadowed}}`,
		got.Query)
	assert.JSONEq(t, `{
		"scopeMrn": "//captain.api.mondoo.app/organizations/my-org-123456",
		"key": "environment",
		"description": "Deployment stage",
		"allowedValues": ["production"]
	}`, string(got.Variables["input"]))
}

// A definition without allowed values sends none: the API reads that as any
// value.
func TestSetAnnotationDefinitionAnyValue(t *testing.T) {
	c, got := newGraphqlTestClient(t, `{"data":{"setAnnotationDefinition":{"key":"team","description":"","allowedValues":[],"source":"ORGANIZATION","definedAtMrn":"//captain.api.mondoo.app/organizations/my-org-123456","shadowed":false}}}`)
	_, err := c.SetAnnotationDefinition(context.Background(), SetAnnotationDefinitionInput{
		ScopeMrn:    testAnnotationOrgMrn,
		Key:         "team",
		Description: mondoov1.NewStringPtr(""),
	})
	require.NoError(t, err)
	assert.JSONEq(t, `{"scopeMrn":"//captain.api.mondoo.app/organizations/my-org-123456","key":"team","description":""}`, string(got.Variables["input"]))
}

func TestDeleteAnnotationDefinitionRequest(t *testing.T) {
	c, got := newGraphqlTestClient(t, `{"data":{"deleteAnnotationDefinition":true}}`)
	require.NoError(t, c.DeleteAnnotationDefinition(context.Background(), testAnnotationOrgMrn, "environment"))
	assert.Equal(t,
		`mutation($input:DeleteAnnotationDefinitionInput!){deleteAnnotationDefinition(input: $input)}`,
		got.Query)
	assert.JSONEq(t, `{"scopeMrn":"//captain.api.mondoo.app/organizations/my-org-123456","key":"environment"}`, string(got.Variables["input"]))
}

func TestSetAnnotationEnforcementModeRequest(t *testing.T) {
	c, got := newGraphqlTestClient(t, `{"data":{"setAnnotationEnforcementMode":{"scopeMrn":"//captain.api.mondoo.app/organizations/my-org-123456","enforcementMode":"FAIL","enforcementModeSetByMrn":"//captain.api.mondoo.app/organizations/my-org-123456","ownEnforcementMode":"FAIL","definitions":[]}}}`)

	set, err := c.SetAnnotationEnforcementMode(context.Background(), testAnnotationOrgMrn, "FAIL")
	require.NoError(t, err)
	assert.Equal(t,
		`mutation($input:SetAnnotationEnforcementModeInput!){setAnnotationEnforcementMode(input: $input){scopeMrn,enforcementMode,enforcementModeSetByMrn,ownEnforcementMode,definitions{key,description,allowedValues,source,definedAtMrn,shadowed}}}`,
		got.Query)
	assert.JSONEq(t, `{"scopeMrn":"//captain.api.mondoo.app/organizations/my-org-123456","mode":"FAIL"}`, string(got.Variables["input"]))
	assert.Equal(t, "FAIL", ownAnnotationEnforcementMode(set))
}

func TestAnnotationDefinitionErrorIsReturned(t *testing.T) {
	c, _ := newGraphqlTestClient(t, `{"errors":[{"message":"annotation key \"environment\" is defined by the platform and cannot be defined by an organization","extensions":{"code":"FailedPrecondition"}}],"data":{"setAnnotationDefinition":null}}`)
	_, err := c.SetAnnotationDefinition(context.Background(), SetAnnotationDefinitionInput{ScopeMrn: testAnnotationOrgMrn, Key: "environment"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "defined by the platform")
	assert.False(t, isNotFoundError(err))
}
