// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package provider

import (
	"context"
	"fmt"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	mondoov1 "go.mondoo.com/mondoo-go"
)

// Ensure provider defined types fully satisfy framework interfaces.
var _ resource.Resource = (*integrationGitlabResource)(nil)
var _ resource.ResourceWithImportState = (*integrationGitlabResource)(nil)
var _ resource.ResourceWithConfigValidators = (*integrationGitlabResource)(nil)
var _ resource.ResourceWithModifyPlan = (*integrationGitlabResource)(nil)

func NewIntegrationGitlabResource() resource.Resource {
	return &integrationGitlabResource{}
}

type integrationGitlabResource struct {
	client *ExtendedGqlClient
}

type integrationGitlabResourceModel struct {
	OrgID   types.String `tfsdk:"org_id"`
	SpaceID types.String `tfsdk:"space_id"`

	// Integration details
	Mrn  types.String `tfsdk:"mrn"`
	Name types.String `tfsdk:"name"`
	// Configuration options
	Group     types.String                     `tfsdk:"group"`
	BaseUrl   types.String                     `tfsdk:"base_url"`
	Discovery *integrationGitlabDiscoveryModel `tfsdk:"discovery"`
	// credentials
	CredentialMrn types.String                      `tfsdk:"credential_mrn"`
	Credential    *integrationGitlabCredentialModel `tfsdk:"credentials"`
}

type integrationGitlabDiscoveryModel struct {
	Groups       types.Bool `tfsdk:"groups"`
	Projects     types.Bool `tfsdk:"projects"`
	Terraform    types.Bool `tfsdk:"terraform"`
	K8sManifests types.Bool `tfsdk:"k8s_manifests"`
}

type integrationGitlabCredentialModel struct {
	Token types.String `tfsdk:"token"`
}

func (r *integrationGitlabResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_integration_gitlab"
}

func (m integrationGitlabResourceModel) GetConfigurationOptions() *mondoov1.GitlabConfigurationOptionsInput {
	opts := &mondoov1.GitlabConfigurationOptionsInput{
		Group:   mondoov1.NewStringPtr(mondoov1.String(m.Group.ValueString())),
		BaseUrl: mondoov1.NewStringPtr(mondoov1.String(m.BaseUrl.ValueString())),
	}

	gitlabType := mondoov1.GitlabIntegrationTypeNone
	if *opts.Group != "" {
		gitlabType = mondoov1.GitlabIntegrationTypeGroup
	}

	opts.Type = gitlabType

	if m.Discovery != nil {
		opts.DiscoverGroups = mondoov1.NewBooleanPtr(mondoov1.Boolean(m.Discovery.Groups.ValueBool()))
		opts.DiscoverProjects = mondoov1.NewBooleanPtr(mondoov1.Boolean(m.Discovery.Projects.ValueBool()))
		opts.DiscoverTerraform = mondoov1.NewBooleanPtr(mondoov1.Boolean(m.Discovery.Terraform.ValueBool()))
		opts.DiscoverK8sManifests = mondoov1.NewBooleanPtr(mondoov1.Boolean(m.Discovery.K8sManifests.ValueBool()))
	}

	opts.CredentialMrn = OptionalString(m.CredentialMrn)
	if m.Credential != nil && m.Credential.Token.ValueString() != "" {
		opts.Token = OptionalString(m.Credential.Token)
	}

	return opts
}

func (r *integrationGitlabResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: `Continuously scan GitLab for misconfigurations.` + " " + orgScopedIntegrationDescription + integrationGitlabCredential.description(),
		Attributes: map[string]schema.Attribute{
			"org_id":   integrationOrgIDAttribute(),
			"space_id": integrationSpaceIDAttribute(),
			"mrn": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Integration identifier.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Name of the integration.",
				Required:            true,
				Validators: []validator.String{
					stringvalidator.LengthAtMost(250),
				},
			},
			"group": schema.StringAttribute{
				MarkdownDescription: "Group to assign the integration to (by default all groups are discovered).",
				Optional:            true,
			},
			"base_url": schema.StringAttribute{
				MarkdownDescription: "Base URL of the GitLab instance (only set this if your instance is self-hosted).",
				Optional:            true,
				Validators: []validator.String{
					stringvalidator.RegexMatches(
						regexp.MustCompile(`^https?:\/\/[a-zA-Z0-9\-._~:\/?#[\]@!$&'()*+,;=%]+$`),
						"must be a valid URL",
					),
				},
			},
			"discovery": schema.SingleNestedAttribute{
				Optional: true,
				Attributes: map[string]schema.Attribute{
					"groups": schema.BoolAttribute{
						MarkdownDescription: "Enable discovery of GitLab groups.",
						Optional:            true,
					},
					"projects": schema.BoolAttribute{
						MarkdownDescription: "Enable discovery of GitLab projects.",
						Optional:            true,
					},
					"terraform": schema.BoolAttribute{
						MarkdownDescription: "Enable discovery of Terraform configurations.",
						Optional:            true,
					},
					"k8s_manifests": schema.BoolAttribute{
						MarkdownDescription: "Enable discovery of Kubernetes manifests.",
						Optional:            true,
					},
				},
			},
			"credential_mrn": integrationGitlabCredential.attribute(),
			"credentials": schema.SingleNestedAttribute{
				MarkdownDescription: "Inline secret. Set either this or `credential_mrn`.",
				Optional:            true,
				Attributes: map[string]schema.Attribute{
					"token": schema.StringAttribute{
						MarkdownDescription: "Token for GitLab integration.",
						Required:            true,
						Sensitive:           true,
					},
				},
			},
		},
	}
}

func (r *integrationGitlabResource) ConfigValidators(_ context.Context) []resource.ConfigValidator {
	return []resource.ConfigValidator{integrationGitlabCredential}
}

func (r *integrationGitlabResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	integrationGitlabCredential.modifyPlan(ctx, r.client, req, resp)
}

func (r *integrationGitlabResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	// Prevent panic if the provider has not been configured.
	if req.ProviderData == nil {
		return
	}

	client, ok := req.ProviderData.(*ExtendedGqlClient)

	if !ok {
		resp.Diagnostics.AddError(
			"Unexpected Resource Configure Type",
			fmt.Sprintf("Expected *ExtendedGqlClient. Got: %T. Please report this issue to the provider developers.", req.ProviderData),
		)

		return
	}

	r.client = client
}

func (r *integrationGitlabResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data integrationGitlabResourceModel

	// Read Terraform plan data into the model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	// Compute and validate the scope: the organization or a space
	scopeMrn, spaceID, err := integrationScopeMrn(r.client, data.OrgID, data.SpaceID)
	if err != nil {
		resp.Diagnostics.AddError("Invalid Configuration", err.Error())
		return
	}
	ctx = tflog.SetField(ctx, "scope_mrn", scopeMrn)

	// Create API call logic
	tflog.Debug(ctx, "Creating integration")
	integration, err := r.client.CreateScopedIntegration(ctx,
		scopeMrn,
		data.Name.ValueString(),
		mondoov1.ClientIntegrationTypeGitlab,
		mondoov1.ClientIntegrationConfigurationInput{
			GitlabConfigurationOptions: data.GetConfigurationOptions(),
		})
	if err != nil {
		resp.Diagnostics.
			AddError("Client Error",
				fmt.Sprintf("Unable to create GitLab integration. Got error: %s", err),
			)
		return
	}

	// trigger integration to gather results quickly after the first setup
	// NOTE: we ignore the error since the integration state does not depend on it
	_, err = r.client.TriggerAction(ctx, string(integration.Mrn), mondoov1.ActionTypeRunScan)
	if err != nil {
		resp.Diagnostics.
			AddWarning("Client Error",
				fmt.Sprintf("Unable to trigger integration. Got error: %s", err),
			)
		return
	}

	// Save the integration and its scope into the Terraform state.
	data.Mrn = types.StringValue(string(integration.Mrn))
	data.Name = types.StringValue(data.Name.ValueString())
	data.SpaceID = spaceID

	// Save data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *integrationGitlabResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data integrationGitlabResourceModel

	// Read Terraform prior state data into the model
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	// Read API call logic

	// Save updated data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *integrationGitlabResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data integrationGitlabResourceModel

	// Read Terraform plan data into the model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	opts := mondoov1.ClientIntegrationConfigurationInput{
		GitlabConfigurationOptions: data.GetConfigurationOptions(),
	}
	// Update API call logic
	_, err := r.client.UpdateIntegration(ctx,
		data.Mrn.ValueString(),
		data.Name.ValueString(),
		mondoov1.ClientIntegrationTypeGitlab,
		opts,
	)
	if err != nil {
		resp.Diagnostics.
			AddError("Client Error",
				fmt.Sprintf("Unable to update GitLab integration. Got error: %s", err),
			)
		return
	}

	// Save updated data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *integrationGitlabResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data integrationGitlabResourceModel

	// Read Terraform prior state data into the model
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	// Delete API call logic
	_, err := r.client.DeleteIntegration(ctx, data.Mrn.ValueString())
	if err != nil {
		resp.Diagnostics.
			AddError("Client Error",
				fmt.Sprintf("Unable to delete GitLab integration. Got error: %s", err),
			)
		return
	}
}

func (r *integrationGitlabResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	integration, ok := r.client.ImportIntegration(ctx, req, resp)
	if !ok {
		return
	}

	model := integrationGitlabResourceModel{
		Mrn:     types.StringValue(integration.Mrn),
		Name:    types.StringValue(integration.Name),
		Group:   types.StringValue(integration.ConfigurationOptions.GitlabConfigurationOptions.Group),
		BaseUrl: types.StringValue(integration.ConfigurationOptions.GitlabConfigurationOptions.BaseUrl),
		Discovery: &integrationGitlabDiscoveryModel{
			Groups:       types.BoolValue(integration.ConfigurationOptions.GitlabConfigurationOptions.DiscoverGroups),
			Projects:     types.BoolValue(integration.ConfigurationOptions.GitlabConfigurationOptions.DiscoverProjects),
			Terraform:    types.BoolValue(integration.ConfigurationOptions.GitlabConfigurationOptions.DiscoverTerraform),
			K8sManifests: types.BoolValue(integration.ConfigurationOptions.GitlabConfigurationOptions.DiscoverK8sManifests),
		},
		Credential: &integrationGitlabCredentialModel{
			Token: types.StringPointerValue(nil),
		},
	}

	model.OrgID, model.SpaceID = integrationScope(*integration)
	resp.State.Set(ctx, &model)
}
