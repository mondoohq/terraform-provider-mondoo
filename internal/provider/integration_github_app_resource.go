// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	mondoov1 "go.mondoo.com/mondoo-go"
)

var (
	_ resource.Resource                = (*integrationGithubAppResource)(nil)
	_ resource.ResourceWithConfigure   = (*integrationGithubAppResource)(nil)
	_ resource.ResourceWithImportState = (*integrationGithubAppResource)(nil)
)

func NewIntegrationGithubAppResource() resource.Resource {
	return &integrationGithubAppResource{}
}

// integrationGithubAppResource manages a GitHub integration that authenticates
// through the Mondoo GitHub App. Installing the App is a browser flow on GitHub,
// so the integration cannot be created here: it is imported, then managed.
type integrationGithubAppResource struct {
	client *ExtendedGqlClient
}

type integrationGithubAppResourceModel struct {
	OrgID types.String `tfsdk:"org_id"`
	Mrn   types.String `tfsdk:"mrn"`
	Name  types.String `tfsdk:"name"`

	RepositoryAllowList types.List `tfsdk:"repository_allow_list"`
	RepositoryDenyList  types.List `tfsdk:"repository_deny_list"`
	DiscoverTerraform   types.Bool `tfsdk:"discover_terraform"`
	DiscoverK8s         types.Bool `tfsdk:"discover_k8s_manifests"`
	EnableCodeScan      types.Bool `tfsdk:"enable_code_scan"`
	EnableSecretScan    types.Bool `tfsdk:"enable_secret_scan"`
	EnableVulnScan      types.Bool `tfsdk:"enable_vuln_scan"`
	EnableFixes         types.Bool `tfsdk:"enable_fixes"`

	// Set by the App installation on GitHub; read only.
	InstallationID types.String `tfsdk:"installation_id"`
	Type           types.String `tfsdk:"type"`
	Owner          types.String `tfsdk:"owner"`
	Organization   types.String `tfsdk:"organization"`
}

// githubAppOptions is what this resource reads back. It is a query of its own so
// that the fields it adds do not join the query every integration resource runs.
type githubAppOptions struct {
	Type                 string
	Owner                string
	Organization         string `graphql:"githubOrganization: organization"`
	ReposAllowList       []string
	ReposDenyList        []string
	DiscoverTerraform    bool `graphql:"githubDiscoverTerraform: discoverTerraform"`
	DiscoverK8sManifests bool `graphql:"githubDiscoverK8sManifests: discoverK8sManifests"`
	EnableCodeScan       bool
	EnableSecretScan     bool
	EnableVulnScan       bool
	EnableFixes          bool
	InstallationId       *string
}

type githubAppIntegration struct {
	Mrn                  string
	Name                 string
	Type                 string
	ConfigurationOptions struct {
		Github githubAppOptions `graphql:"... on GithubConfigurationOptions"`
	} `graphql:"configurationOptions"`
}

func (c *ExtendedGqlClient) getGithubAppIntegration(ctx context.Context, mrn string) (*githubAppIntegration, error) {
	var q struct {
		ClientIntegration struct {
			Integration githubAppIntegration
		} `graphql:"clientIntegration(input: {mrn: $mrn})"`
	}
	if err := c.Query(ctx, &q, map[string]any{"mrn": mondoov1.String(mrn)}); err != nil {
		return nil, err
	}
	return &q.ClientIntegration.Integration, nil
}

func (r *integrationGithubAppResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_integration_github_app"
}

func (r *integrationGithubAppResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	optionalBool := func(desc string) schema.BoolAttribute {
		return schema.BoolAttribute{MarkdownDescription: desc, Optional: true, Computed: true, Default: booldefault.StaticBool(false)}
	}
	computedString := func(desc string) schema.StringAttribute {
		return schema.StringAttribute{
			MarkdownDescription: desc,
			Computed:            true,
			PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
		}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: `A GitHub integration that authenticates through the Mondoo GitHub App.

Installing the App is a browser flow on GitHub, so this resource cannot create the integration. Create it in the Mondoo console, install the App, then import the integration with ` + "`terraform import`" + `. After that, Terraform manages its settings, and destroying the resource deletes the integration from Mondoo. The App stays installed on GitHub until you uninstall it there.

The repositories the App can reach are set on the App installation in GitHub, not in Mondoo. To manage them with Terraform, use the GitHub provider's ` + "`github_app_installation_repository`" + ` resource with this resource's ` + "`installation_id`" + `.`,
		Attributes: map[string]schema.Attribute{
			"org_id": schema.StringAttribute{
				MarkdownDescription: "Mondoo organization identifier. The GitHub App is only available to organization-level integrations.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"mrn": computedString("Integration identifier. Use it as the import ID."),
			"name": schema.StringAttribute{
				MarkdownDescription: "Name of the integration.",
				Required:            true,
			},
			"repository_allow_list": schema.ListAttribute{
				MarkdownDescription: "Scan only the repositories matching these glob patterns.",
				Optional:            true,
				ElementType:         types.StringType,
				Validators:          []validator.List{listvalidator.ConflictsWith(path.MatchRoot("repository_deny_list"))},
			},
			"repository_deny_list": schema.ListAttribute{
				MarkdownDescription: "Scan every repository except the ones matching these glob patterns.",
				Optional:            true,
				ElementType:         types.StringType,
				Validators:          []validator.List{listvalidator.ConflictsWith(path.MatchRoot("repository_allow_list"))},
			},
			"discover_terraform":     optionalBool("Discover Terraform files in the repositories."),
			"discover_k8s_manifests": optionalBool("Discover Kubernetes manifests in the repositories."),
			"enable_code_scan":       optionalBool("Scan the repository source for code issues (SAST)."),
			"enable_secret_scan":     optionalBool("Detect secrets in the repositories."),
			"enable_vuln_scan":       optionalBool("Scan the repositories' dependencies for vulnerabilities (SCA)."),
			"enable_fixes": optionalBool("Allow the integration to open pull requests that fix vulnerable dependencies. " +
				"The App installation must grant contents and pull request write permissions on GitHub."),
			"installation_id": computedString("The GitHub App installation ID. Pass it to the GitHub provider's `github_app_installation_repository` to give the App access to more repositories."),
			"type":            computedString("What the App was installed on: `ORG` for a GitHub organization, `USER` for a personal account."),
			"owner":           computedString("The GitHub account that owns the repositories."),
			"organization":    computedString("The GitHub organization the App is installed on."),
		},
	}
}

func (r *integrationGithubAppResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	client, ok := req.ProviderData.(*ExtendedGqlClient)
	if !ok {
		resp.Diagnostics.AddError("Unexpected Resource Configure Type",
			fmt.Sprintf("Expected *ExtendedGqlClient. Got: %T. Please report this issue to the provider developers.", req.ProviderData))
		return
	}
	r.client = client
}

func (r *integrationGithubAppResource) Create(_ context.Context, _ resource.CreateRequest, resp *resource.CreateResponse) {
	resp.Diagnostics.AddError("GitHub App integrations cannot be created by Terraform",
		"Installing the Mondoo GitHub App is a browser flow on GitHub. Create the integration in the Mondoo console, "+
			"install the App, then import it: terraform import <resource address> <integration MRN>")
}

func (r *integrationGithubAppResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data integrationGithubAppResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	integration, err := r.client.getGithubAppIntegration(ctx, data.Mrn.ValueString())
	if isNotFoundError(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to read GitHub App integration. Got error: %s", err))
		return
	}
	if err := data.fromAPI(integration); err != nil {
		resp.Diagnostics.AddError("Not a GitHub App integration", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *integrationGithubAppResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state integrationGithubAppResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// An update replaces the whole configuration, so the values the installation
	// set (type, owner, organization) go back as they are stored. No token and
	// no installation ID: the installation stays coupled.
	opts := &mondoov1.GithubConfigurationOptionsInput{
		Type:                 mondoov1.GithubIntegrationType(state.Type.ValueString()),
		Owner:                mondoov1.NewStringPtr(mondoov1.String(state.Owner.ValueString())),
		Organization:         mondoov1.NewStringPtr(mondoov1.String(state.Organization.ValueString())),
		ReposAllowList:       stringListPtr(plan.RepositoryAllowList),
		ReposDenyList:        stringListPtr(plan.RepositoryDenyList),
		DiscoverTerraform:    mondoov1.NewBooleanPtr(mondoov1.Boolean(plan.DiscoverTerraform.ValueBool())),
		DiscoverK8sManifests: mondoov1.NewBooleanPtr(mondoov1.Boolean(plan.DiscoverK8s.ValueBool())),
		EnableCodeScan:       mondoov1.NewBooleanPtr(mondoov1.Boolean(plan.EnableCodeScan.ValueBool())),
		EnableSecretScan:     mondoov1.NewBooleanPtr(mondoov1.Boolean(plan.EnableSecretScan.ValueBool())),
		EnableVulnScan:       mondoov1.NewBooleanPtr(mondoov1.Boolean(plan.EnableVulnScan.ValueBool())),
		EnableFixes:          mondoov1.NewBooleanPtr(mondoov1.Boolean(plan.EnableFixes.ValueBool())),
	}
	if _, err := r.client.UpdateIntegration(ctx, state.Mrn.ValueString(), plan.Name.ValueString(),
		mondoov1.ClientIntegrationTypeGithub, mondoov1.ClientIntegrationConfigurationInput{GithubConfigurationOptions: opts}); err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to update GitHub App integration. Got error: %s", err))
		return
	}

	plan.OrgID, plan.Mrn, plan.InstallationID = state.OrgID, state.Mrn, state.InstallationID
	plan.Type, plan.Owner, plan.Organization = state.Type, state.Owner, state.Organization
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *integrationGithubAppResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data integrationGithubAppResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if _, err := r.client.DeleteIntegration(ctx, data.Mrn.ValueString()); err != nil && !isNotFoundError(err) {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to delete GitHub App integration. Got error: %s", err))
	}
}

func (r *integrationGithubAppResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	integration, err := r.client.getGithubAppIntegration(ctx, req.ID)
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to get integration. Got error: %s", err))
		return
	}
	var data integrationGithubAppResourceModel
	if err := data.fromAPI(integration); err != nil {
		resp.Diagnostics.AddError("Not a GitHub App integration", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

// fromAPI fills the model from the API, refusing an integration this resource
// must not manage: another type, or a GitHub integration without an App
// installation (that one has a token: use mondoo_integration_github).
func (m *integrationGithubAppResourceModel) fromAPI(in *githubAppIntegration) error {
	opts := in.ConfigurationOptions.Github
	if in.Type != string(mondoov1.ClientIntegrationTypeGithub) {
		return fmt.Errorf("integration %s is a %s integration, not GitHub", in.Mrn, in.Type)
	}
	if opts.InstallationId == nil || *opts.InstallationId == "" {
		return fmt.Errorf("integration %s has no GitHub App installation; finish the installation on GitHub, or manage a token-based integration with mondoo_integration_github", in.Mrn)
	}
	orgID, ok := strings.CutPrefix(Integration{Mrn: in.Mrn}.ScopeMRN(), orgPrefix)
	if !ok {
		return fmt.Errorf("integration %s is not an organization-level integration", in.Mrn)
	}

	m.OrgID = types.StringValue(orgID)
	m.Mrn = types.StringValue(in.Mrn)
	m.Name = types.StringValue(in.Name)
	m.RepositoryAllowList = nullableList(opts.ReposAllowList)
	m.RepositoryDenyList = nullableList(opts.ReposDenyList)
	m.DiscoverTerraform = types.BoolValue(opts.DiscoverTerraform)
	m.DiscoverK8s = types.BoolValue(opts.DiscoverK8sManifests)
	m.EnableCodeScan = types.BoolValue(opts.EnableCodeScan)
	m.EnableSecretScan = types.BoolValue(opts.EnableSecretScan)
	m.EnableVulnScan = types.BoolValue(opts.EnableVulnScan)
	m.EnableFixes = types.BoolValue(opts.EnableFixes)
	m.InstallationID = types.StringValue(*opts.InstallationId)
	m.Type = types.StringValue(opts.Type)
	m.Owner = types.StringValue(opts.Owner)
	m.Organization = types.StringValue(opts.Organization)
	return nil
}

// nullableList keeps an unset list null, so an attribute left out of the
// configuration does not plan a change from null to [].
func nullableList(in []string) types.List {
	if len(in) == 0 {
		return types.ListNull(types.StringType)
	}
	return ConvertListValue(in)
}

// stringListPtr sends an empty list for a null one, which clears it.
func stringListPtr(list types.List) *[]mondoov1.String {
	out := ConvertSliceStrings(list)
	if out == nil {
		out = []mondoov1.String{}
	}
	return &out
}
