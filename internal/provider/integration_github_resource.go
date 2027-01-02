// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package provider

import (
	"context"
	"fmt"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	mondoov1 "go.mondoo.com/mondoo-go"
)

// Ensure provider defined types fully satisfy framework interfaces.
var _ resource.Resource = (*integrationGithubResource)(nil)
var _ resource.ResourceWithImportState = (*integrationGithubResource)(nil)
var _ resource.ResourceWithConfigValidators = (*integrationGithubResource)(nil)
var _ resource.ResourceWithModifyPlan = (*integrationGithubResource)(nil)

func NewIntegrationGithubResource() resource.Resource {
	return &integrationGithubResource{}
}

type integrationGithubResource struct {
	client *ExtendedGqlClient
}

type integrationGithubResourceModel struct {
	// scope
	OrgID   types.String `tfsdk:"org_id"`
	SpaceID types.String `tfsdk:"space_id"`

	// integration details
	Mrn  types.String `tfsdk:"mrn"`
	Name types.String `tfsdk:"name"`

	// any change to this value replaces the integration
	ForceReplace types.Bool `tfsdk:"force_replace"`

	Owner      types.String `tfsdk:"owner"`
	Repository types.String `tfsdk:"repository"`

	RepositoryAllowList types.List `tfsdk:"repository_allow_list"`
	RepositoryDenyList  types.List `tfsdk:"repository_deny_list"`

	Discovery *integrationGithubDiscoveryModel `tfsdk:"discovery"`

	// Scans. Unset in the configuration means Terraform does not manage them:
	// an update sends back what the integration has stored.
	EnableCodeScan   types.Bool `tfsdk:"enable_code_scan"`
	EnableSecretScan types.Bool `tfsdk:"enable_secret_scan"`
	EnableVulnScan   types.Bool `tfsdk:"enable_vuln_scan"`

	// credentials
	CredentialMrn types.String                      `tfsdk:"credential_mrn"`
	Credential    *integrationGithubCredentialModel `tfsdk:"credentials"`
}

type integrationGithubDiscoveryModel struct {
	// Discover Terraform files in the repositories. (Optional.)
	Terraform types.Bool `tfsdk:"terraform"`
	// Discover k8s manifests in the repositories. (Optional.)
	K8sManifests types.Bool `tfsdk:"k8s_manifests"`
}

type integrationGithubCredentialModel struct {
	Token types.String `tfsdk:"token"`
}

func (m integrationGithubResourceModel) GetConfigurationOptions() *mondoov1.GithubConfigurationOptionsInput {
	opts := &mondoov1.GithubConfigurationOptionsInput{
		Owner:        mondoov1.NewStringPtr(mondoov1.String(m.Owner.ValueString())),
		Organization: mondoov1.NewStringPtr(mondoov1.String(m.Owner.ValueString())),
	}

	repository := m.Repository.ValueString()
	if repository != "" {
		opts.Type = mondoov1.GithubIntegrationTypeRepo
		opts.Repository = mondoov1.NewStringPtr(mondoov1.String(repository))
	} else {
		opts.Type = mondoov1.GithubIntegrationTypeOrg
	}

	opts.CredentialMrn = OptionalString(m.CredentialMrn)
	if m.Credential != nil && m.Credential.Token.ValueString() != "" {
		opts.Token = OptionalString(m.Credential.Token)
	}

	if m.Discovery != nil {
		opts.DiscoverTerraform = mondoov1.NewBooleanPtr(mondoov1.Boolean(m.Discovery.Terraform.ValueBool()))
		opts.DiscoverK8sManifests = mondoov1.NewBooleanPtr(mondoov1.Boolean(m.Discovery.K8sManifests.ValueBool()))
	}

	ctx := context.Background()
	var listAllow []mondoov1.String
	allowlist, _ := m.RepositoryAllowList.ToListValue(ctx)
	allowlist.ElementsAs(ctx, &listAllow, true)

	var listDeny []mondoov1.String
	denylist, _ := m.RepositoryDenyList.ToListValue(ctx)
	denylist.ElementsAs(ctx, &listDeny, true)

	opts.ReposAllowList = &listAllow
	opts.ReposDenyList = &listDeny

	// Always sent: the API may take an omitted value as false.
	opts.EnableCodeScan = mondoov1.NewBooleanPtr(mondoov1.Boolean(m.EnableCodeScan.ValueBool()))
	opts.EnableSecretScan = mondoov1.NewBooleanPtr(mondoov1.Boolean(m.EnableSecretScan.ValueBool()))
	opts.EnableVulnScan = mondoov1.NewBooleanPtr(mondoov1.Boolean(m.EnableVulnScan.ValueBool()))

	return opts
}

// githubScanSettings is what this resource reads back. It is a query of its own
// so that it asks for nothing but these fields, and so that they do not join the
// query every integration resource runs.
type githubScanSettings struct {
	EnableCodeScan   bool
	EnableSecretScan bool
	EnableVulnScan   bool
}

func (c *ExtendedGqlClient) getGithubScanSettings(ctx context.Context, mrn string) (githubScanSettings, error) {
	var q struct {
		ClientIntegration struct {
			Integration struct {
				ConfigurationOptions struct {
					Github githubScanSettings `graphql:"... on GithubConfigurationOptions"`
				} `graphql:"configurationOptions"`
			}
		} `graphql:"clientIntegration(input: {mrn: $mrn})"`
	}
	if err := c.Query(ctx, &q, map[string]any{"mrn": mondoov1.String(mrn)}); err != nil {
		return githubScanSettings{}, err
	}
	return q.ClientIntegration.Integration.ConfigurationOptions.Github, nil
}

func (m *integrationGithubResourceModel) setScanSettings(s githubScanSettings) {
	m.EnableCodeScan = types.BoolValue(s.EnableCodeScan)
	m.EnableSecretScan = types.BoolValue(s.EnableSecretScan)
	m.EnableVulnScan = types.BoolValue(s.EnableVulnScan)
}

func (r *integrationGithubResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_integration_github"
}

func (r *integrationGithubResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	// Computed without a default: a default would turn off a scan that was
	// enabled outside Terraform. UseNonNullStateForUnknown, so that a null
	// value in state is filled in instead of being planned as staying null.
	scanAttribute := func(desc string) schema.BoolAttribute {
		return schema.BoolAttribute{
			MarkdownDescription: desc + " If unset, a new integration, including one made by `force_replace`, " +
				"has this scan turned off, and updates keep the integration's current setting.",
			Optional:      true,
			Computed:      true,
			PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseNonNullStateForUnknown()},
		}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: `Continuously scan GitHub organizations and repositories for misconfigurations.` + " " + orgScopedIntegrationDescription + integrationGithubCredential.description(),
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
			"force_replace": schema.BoolAttribute{
				MarkdownDescription: "Set to true to force replacement on next apply. Any change to this value, including back to `false`, " +
					"creates a new integration, where scans enabled outside Terraform are off unless set here. " +
					"Rotating the token does not need it: a new token is applied in place.",
				Optional: true,
				Computed: true,
				Default:  booldefault.StaticBool(false),
				PlanModifiers: []planmodifier.Bool{
					boolplanmodifier.RequiresReplace(),
				},
			},
			"owner": schema.StringAttribute{
				MarkdownDescription: "GitHub owner.",
				Required:            true,
			},
			"repository": schema.StringAttribute{
				MarkdownDescription: "GitHub repository.",
				Optional:            true,
			},
			"repository_allow_list": schema.ListAttribute{
				MarkdownDescription: "List of GitHub repositories to scan.",
				Optional:            true,
				ElementType:         types.StringType,
				Validators: []validator.List{
					// Validate only this attribute or other_attr is configured.
					listvalidator.ConflictsWith(path.Expressions{
						path.MatchRoot("repository_deny_list"),
					}...),
				},
			},
			"repository_deny_list": schema.ListAttribute{
				MarkdownDescription: "List of GitHub repositories to exclude from scanning.",
				Optional:            true,
				ElementType:         types.StringType,
				Validators: []validator.List{
					// Validate only this attribute or other_attr is configured.
					listvalidator.ConflictsWith(path.Expressions{
						path.MatchRoot("repository_allow_list"),
					}...),
				},
			},
			"discovery": schema.SingleNestedAttribute{
				Optional: true,
				Attributes: map[string]schema.Attribute{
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
			"enable_code_scan":   scanAttribute("Scan the repository source for code issues (SAST)."),
			"enable_secret_scan": scanAttribute("Detect secrets in the repositories."),
			"enable_vuln_scan":   scanAttribute("Scan the repositories' dependencies for vulnerabilities (SCA)."),
			"credential_mrn":     integrationGithubCredential.attribute(),
			"credentials": schema.SingleNestedAttribute{
				MarkdownDescription: "Inline secret. Set either this or `credential_mrn`.",
				Optional:            true,
				Attributes: map[string]schema.Attribute{
					"token": schema.StringAttribute{
						MarkdownDescription: "Token for GitHub integration.",
						Required:            true,
						Sensitive:           true,
						Validators: []validator.String{
							stringvalidator.RegexMatches(
								regexp.MustCompile(`^(ghp_[a-zA-Z0-9]{36}|github_pat_[a-zA-Z0-9]{22}_[a-zA-Z0-9]{59})$`),
								"must be a valid classic GitHub token with 40 characters in length, with a prefix of ghp_ or a fine-grained GitHub token with 93 characters in length, with a prefix of github_pat_",
							),
						},
					},
				},
			},
		},
	}
}

func (r *integrationGithubResource) ConfigValidators(_ context.Context) []resource.ConfigValidator {
	return []resource.ConfigValidator{integrationGithubCredential}
}

func (r *integrationGithubResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	integrationGithubCredential.modifyPlan(ctx, r.client, req, resp)
}

func (r *integrationGithubResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *integrationGithubResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {

	var data integrationGithubResourceModel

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

	// An unset scan is unknown here. It is sent and stored as off.
	data.setScanSettings(githubScanSettings{
		EnableCodeScan:   data.EnableCodeScan.ValueBool(),
		EnableSecretScan: data.EnableSecretScan.ValueBool(),
		EnableVulnScan:   data.EnableVulnScan.ValueBool(),
	})

	// Do GraphQL request to API to create the resource.
	tflog.Debug(ctx, "Creating integration")
	integration, err := r.client.CreateScopedIntegration(ctx,
		scopeMrn,
		data.Name.ValueString(),
		mondoov1.ClientIntegrationTypeGithub,
		mondoov1.ClientIntegrationConfigurationInput{
			GithubConfigurationOptions: data.GetConfigurationOptions(),
		})
	if err != nil {
		resp.Diagnostics.
			AddError("Client Error",
				fmt.Sprintf("Unable to create GitHub integration. Got error: %s", err),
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

func (r *integrationGithubResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data integrationGithubResourceModel

	// Read Terraform prior state data into the model
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	// Only the scan settings are refreshed.
	settings, err := r.client.getGithubScanSettings(ctx, data.Mrn.ValueString())
	if isNotFoundError(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to read GitHub integration. Got error: %s", err))
		return
	}
	data.setScanSettings(settings)

	// State from an import, or older than the attribute, has no force_replace.
	// The plan defaults it to false, and null to false would replace.
	if data.ForceReplace.IsNull() {
		data.ForceReplace = types.BoolValue(false)
	}

	// Save updated data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *integrationGithubResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data, config integrationGithubResourceModel

	// Read Terraform plan data into the model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	// The configuration tells which scans Terraform manages; the plan does not.
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)

	if resp.Diagnostics.HasError() {
		return
	}

	// An update replaces the whole configuration, so a scan that is not
	// configured goes back as it is stored now, not as Terraform last saw it.
	send := data
	if config.EnableCodeScan.IsNull() || config.EnableSecretScan.IsNull() || config.EnableVulnScan.IsNull() {
		stored, err := r.client.getGithubScanSettings(ctx, data.Mrn.ValueString())
		if err != nil {
			resp.Diagnostics.AddError("Client Error",
				fmt.Sprintf("Unable to read GitHub integration before updating it. Got error: %s", err))
			return
		}
		keep := func(configured types.Bool, planned, sent *types.Bool, current bool) {
			if !configured.IsNull() {
				return
			}
			*sent = types.BoolValue(current)
			// A known planned value must be stored as planned; the next
			// refresh picks up a change made since the plan.
			if planned.IsUnknown() {
				*planned = *sent
			}
		}
		keep(config.EnableCodeScan, &data.EnableCodeScan, &send.EnableCodeScan, stored.EnableCodeScan)
		keep(config.EnableSecretScan, &data.EnableSecretScan, &send.EnableSecretScan, stored.EnableSecretScan)
		keep(config.EnableVulnScan, &data.EnableVulnScan, &send.EnableVulnScan, stored.EnableVulnScan)
	}

	// Do GraphQL request to API to update the resource.
	opts := mondoov1.ClientIntegrationConfigurationInput{
		GithubConfigurationOptions: send.GetConfigurationOptions(),
	}

	_, err := r.client.UpdateIntegration(ctx,
		data.Mrn.ValueString(),
		data.Name.ValueString(),
		mondoov1.ClientIntegrationTypeGithub,
		opts,
	)
	if err != nil {
		resp.Diagnostics.
			AddError("Client Error",
				fmt.Sprintf("Unable to update GitHub integration. Got error: %s", err),
			)
		return
	}

	// Save updated data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *integrationGithubResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data integrationGithubResourceModel

	// Read Terraform prior state data into the model
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	// Do GraphQL request to API to delete the resource.
	_, err := r.client.DeleteIntegration(ctx, data.Mrn.ValueString())
	if err != nil {
		resp.Diagnostics.
			AddError("Client Error",
				fmt.Sprintf("Unable to delete GitHub integration. Got error: %s", err),
			)
		return
	}
}

func (r *integrationGithubResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	integration, ok := r.client.ImportIntegration(ctx, req, resp)
	if !ok {
		return
	}

	allowList := ConvertListValue(integration.ConfigurationOptions.GithubConfigurationOptions.ReposAllowList)
	denyList := ConvertListValue(integration.ConfigurationOptions.GithubConfigurationOptions.ReposDenyList)

	model := integrationGithubResourceModel{
		Mrn:                 types.StringValue(integration.Mrn),
		ForceReplace:        types.BoolValue(false),
		Name:                types.StringValue(integration.Name),
		Owner:               types.StringValue(integration.ConfigurationOptions.GithubConfigurationOptions.Owner),
		Repository:          types.StringValue(integration.ConfigurationOptions.GithubConfigurationOptions.Repository),
		RepositoryAllowList: allowList,
		RepositoryDenyList:  denyList,
		Discovery: &integrationGithubDiscoveryModel{
			Terraform:    types.BoolValue(integration.ConfigurationOptions.GithubConfigurationOptions.DiscoverTerraform),
			K8sManifests: types.BoolValue(integration.ConfigurationOptions.GithubConfigurationOptions.DiscoverK8sManifests),
		},
		Credential: &integrationGithubCredentialModel{
			Token: types.StringPointerValue(nil),
		},
	}

	if model.Owner.ValueString() == "" {
		model.Owner = types.StringValue(integration.ConfigurationOptions.GithubConfigurationOptions.Organization)
	}

	model.OrgID, model.SpaceID = integrationScope(*integration)

	settings, err := r.client.getGithubScanSettings(ctx, integration.Mrn)
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to get integration. Got error: %s", err))
		return
	}
	model.setScanSettings(settings)

	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}
