// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package provider

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	mondoov1 "go.mondoo.com/mondoo-go"
)

var (
	_ resource.Resource                = (*githubRemediationRepositoryResource)(nil)
	_ resource.ResourceWithConfigure   = (*githubRemediationRepositoryResource)(nil)
	_ resource.ResourceWithImportState = (*githubRemediationRepositoryResource)(nil)
)

// githubFullNameRegexp matches a repository full name, owner/name.
var githubFullNameRegexp = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*/[A-Za-z0-9._-]+$`)

func NewGithubRemediationRepositoryResource() resource.Resource {
	return &githubRemediationRepositoryResource{}
}

// githubRemediationRepositoryResource sets a repository up for remediation pull
// requests through a GitHub App integration. Setup is idempotent on the server,
// so create and update are the same call.
type githubRemediationRepositoryResource struct {
	client *ExtendedGqlClient
}

type githubRemediationRepositoryModel struct {
	IntegrationMrn   types.String `tfsdk:"integration_mrn"`
	Repository       types.String `tfsdk:"repository"`
	SpaceID          types.String `tfsdk:"space_id"`
	KeyMode          types.String `tfsdk:"key_mode"`
	ConfirmOverwrite types.Bool   `tfsdk:"confirm_overwrite"`

	GithubRepoID      types.String `tfsdk:"github_repo_id"`
	PublicKey         types.String `tfsdk:"public_key"`
	ServiceAccountMrn types.String `tfsdk:"service_account_mrn"`
	SetUpAt           types.String `tfsdk:"set_up_at"`
}

type githubRemediationRepositoryPayload struct {
	FullName          string
	GithubRepoId      string
	SpaceMrn          string
	KeyMode           string
	PublicKey         *string
	ServiceAccountMrn *string
	SetUpAt           *string
}

func (c *ExtendedGqlClient) setupGithubRemediationRepository(ctx context.Context, in mondoov1.SetupGithubRemediationRepositoryInput) (*githubRemediationRepositoryPayload, error) {
	var m struct {
		Setup struct {
			Repository githubRemediationRepositoryPayload
		} `graphql:"setupGithubRemediationRepository(input: $input)"`
	}
	if err := c.Mutate(ctx, &m, in, nil); err != nil {
		return nil, err
	}
	return &m.Setup.Repository, nil
}

// getGithubRemediationRepository returns nil when the integration has no record
// of the repository. GitHub names are case-insensitive.
func (c *ExtendedGqlClient) getGithubRemediationRepository(ctx context.Context, integrationMrn, repository string) (*githubRemediationRepositoryPayload, error) {
	var q struct {
		Repos []githubRemediationRepositoryPayload `graphql:"githubRemediationRepositories(integrationMrn: $integrationMrn)"`
	}
	if err := c.Query(ctx, &q, map[string]any{"integrationMrn": mondoov1.String(integrationMrn)}); err != nil {
		return nil, err
	}
	for i := range q.Repos {
		if strings.EqualFold(q.Repos[i].FullName, repository) {
			return &q.Repos[i], nil
		}
	}
	return nil, nil
}

func (c *ExtendedGqlClient) removeGithubRemediationRepository(ctx context.Context, integrationMrn, repository string) error {
	var m struct {
		Removed bool `graphql:"removeGithubRemediationRepository(input: $input)"`
	}
	return c.Mutate(ctx, &m, mondoov1.GithubRemediationRepositoryInput{
		IntegrationMrn: mondoov1.String(integrationMrn),
		Repository:     mondoov1.String(repository),
	}, nil)
}

func (r *githubRemediationRepositoryResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_github_remediation_repository"
}

func (r *githubRemediationRepositoryResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	computed := func(desc string) schema.StringAttribute {
		return schema.StringAttribute{MarkdownDescription: desc, Computed: true}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: `Sets a GitHub repository up for remediation pull requests through a GitHub App integration (` + "`mondoo_integration_github_app`" + `).

Setup pushes the Ansible remediation template unless the repository already has one, creates a service account that reports the repository's hosts into a space, and stores it in the repository's ` + "`MONDOO_CONFIG_BASE64`" + ` secret. With ` + "`key_mode = \"MONDOO_PROVISIONED\"`" + ` it also stores a new SSH private key as the ` + "`SSH_KEY`" + ` secret, keeps no copy of it, and returns the public key the hosts must trust.

The App installation must be able to reach the repository. If the installation is limited to selected repositories, grant access first, for example with the GitHub provider's ` + "`github_app_installation_repository`" + `.

Destroying this resource only makes Mondoo forget the repository. The repository, its secrets and the service account stay as they are.`,
		Attributes: map[string]schema.Attribute{
			"integration_mrn": schema.StringAttribute{
				MarkdownDescription: "MRN of the GitHub App integration.",
				Required:            true,
				PlanModifiers:       replace,
			},
			"repository": schema.StringAttribute{
				MarkdownDescription: "The repository, as `owner/name`.",
				Required:            true,
				PlanModifiers:       replace,
				Validators:          []validator.String{stringvalidator.RegexMatches(githubFullNameRegexp, "must be owner/name")},
			},
			"space_id": schema.StringAttribute{
				MarkdownDescription: "The space the repository's service account reports hosts into: a space of the integration's organization. Changing it sets the repository up again for the new space.",
				Required:            true,
				PlanModifiers:       replace,
			},
			"key_mode": schema.StringAttribute{
				MarkdownDescription: "Who handles the repository's SSH key: `MONDOO_PROVISIONED` (Mondoo generates it) or `CUSTOMER_MANAGED` (you set the `SSH_KEY` secret).",
				Required:            true,
				Validators: []validator.String{stringvalidator.OneOf(
					string(mondoov1.GithubRemediationKeyModeMondooProvisioned),
					string(mondoov1.GithubRemediationKeyModeCustomerManaged))},
			},
			"confirm_overwrite": schema.BoolAttribute{
				MarkdownDescription: "Required to switch `key_mode` from `CUSTOMER_MANAGED` to `MONDOO_PROVISIONED`, which overwrites the `SSH_KEY` secret you set.",
				Optional:            true,
			},
			"github_repo_id":      computed("GitHub's numeric repository ID, stable across renames."),
			"public_key":          computed("The SSH public key the hosts must trust. Set only for `MONDOO_PROVISIONED`."),
			"service_account_mrn": computed("The service account stored in the repository's `MONDOO_CONFIG_BASE64` secret."),
			"set_up_at":           computed("When setup finished."),
		},
	}
}

func (r *githubRemediationRepositoryResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *githubRemediationRepositoryResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data githubRemediationRepositoryModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	r.setup(ctx, &data, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *githubRemediationRepositoryResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data githubRemediationRepositoryModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	r.setup(ctx, &data, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *githubRemediationRepositoryResource) setup(ctx context.Context, data *githubRemediationRepositoryModel, diags interface{ AddError(string, string) }) {
	in := mondoov1.SetupGithubRemediationRepositoryInput{
		IntegrationMrn: mondoov1.String(data.IntegrationMrn.ValueString()),
		Repository:     mondoov1.String(data.Repository.ValueString()),
		SpaceMrn:       mondoov1.String(spacePrefix + data.SpaceID.ValueString()),
		KeyMode:        mondoov1.GithubRemediationKeyMode(data.KeyMode.ValueString()),
	}
	if data.ConfirmOverwrite.ValueBool() {
		in.ConfirmOverwrite = mondoov1.NewBooleanPtr(true)
	}
	repo, err := r.client.setupGithubRemediationRepository(ctx, in)
	if err != nil {
		diags.AddError("Client Error", fmt.Sprintf("Unable to set up remediation repository %s. Got error: %s", data.Repository.ValueString(), err))
		return
	}
	data.fromAPI(repo)
}

func (r *githubRemediationRepositoryResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data githubRemediationRepositoryModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	repo, err := r.client.getGithubRemediationRepository(ctx, data.IntegrationMrn.ValueString(), data.Repository.ValueString())
	if isNotFoundError(err) || (err == nil && repo == nil) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to read remediation repository. Got error: %s", err))
		return
	}
	data.fromAPI(repo)
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *githubRemediationRepositoryResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data githubRemediationRepositoryModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.client.removeGithubRemediationRepository(ctx, data.IntegrationMrn.ValueString(), data.Repository.ValueString())
	if err != nil && !isNotFoundError(err) {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to remove remediation repository. Got error: %s", err))
	}
}

// ImportState takes "<integration MRN>/<owner>/<name>": the repository is the
// last two path segments, the integration MRN everything before them.
func (r *githubRemediationRepositoryResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	integrationMrn, repository, ok := splitRemediationRepositoryID(req.ID)
	if !ok {
		resp.Diagnostics.AddError("Invalid import ID",
			fmt.Sprintf("expected <integration MRN>/<owner>/<name>, got %q", req.ID))
		return
	}
	repo, err := r.client.getGithubRemediationRepository(ctx, integrationMrn, repository)
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to read remediation repository. Got error: %s", err))
		return
	}
	if repo == nil {
		resp.Diagnostics.AddError("Not found", fmt.Sprintf("integration %s has no remediation repository %s", integrationMrn, repository))
		return
	}
	data := githubRemediationRepositoryModel{
		IntegrationMrn:   types.StringValue(integrationMrn),
		ConfirmOverwrite: types.BoolNull(),
	}
	data.fromAPI(repo)
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func splitRemediationRepositoryID(id string) (integrationMrn, repository string, ok bool) {
	parts := strings.Split(id, "/")
	if len(parts) < 3 {
		return "", "", false
	}
	n := len(parts)
	integrationMrn = strings.Join(parts[:n-2], "/")
	repository = parts[n-2] + "/" + parts[n-1]
	if !IsValidIntegrationMrn(integrationMrn) || !githubFullNameRegexp.MatchString(repository) {
		return "", "", false
	}
	return integrationMrn, repository, true
}

func (m *githubRemediationRepositoryModel) fromAPI(in *githubRemediationRepositoryPayload) {
	// GitHub names are case-insensitive. Keep the configured spelling when only
	// the case differs, or `repository`'s RequiresReplace would plan a replace.
	if !strings.EqualFold(m.Repository.ValueString(), in.FullName) {
		m.Repository = types.StringValue(in.FullName)
	}
	m.SpaceID = types.StringValue(strings.TrimPrefix(in.SpaceMrn, spacePrefix))
	m.KeyMode = types.StringValue(in.KeyMode)
	m.GithubRepoID = types.StringValue(in.GithubRepoId)
	m.PublicKey = types.StringPointerValue(in.PublicKey)
	m.ServiceAccountMrn = types.StringPointerValue(in.ServiceAccountMrn)
	m.SetUpAt = types.StringPointerValue(in.SetUpAt)
}
