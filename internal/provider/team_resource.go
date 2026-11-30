// Copyright Mondoo, Inc. 2024, 2026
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
	"go.mondoo.com/terraform-provider-mondoo/internal/mondoovalidator"
)

// Ensure provider defined types fully satisfy framework interfaces.
var _ resource.Resource = &TeamResource{}

func NewTeamResource() resource.Resource {
	return &TeamResource{}
}

// TeamResource defines the resource implementation.
type TeamResource struct {
	client *ExtendedGqlClient
}

// TeamResourceModel describes the resource data model.
type TeamResourceModel struct {
	Id           types.String `tfsdk:"id"`
	Mrn          types.String `tfsdk:"mrn"`
	Name         types.String `tfsdk:"name"`
	Description  types.String `tfsdk:"description"`
	Email        types.String `tfsdk:"email"`
	ExternalLink types.String `tfsdk:"external_link"`
	ScopeMrn     types.String `tfsdk:"scope_mrn"`
}

func (r *TeamResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_team"
}

func (r *TeamResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: `
This resource manages Mondoo teams.

## Example Usage

` + "```hcl" + `
resource "mondoo_team" "security_team" {
  name        = "security-team"
  description = "Team responsible for security policies and compliance"
  scope_mrn   = data.mondoo_organization.current.mrn
}

# Grant team permissions using existing IAM binding resource
resource "mondoo_iam_binding" "security_team_permissions" {
  identity_mrn = mondoo_team.security_team.mrn
  resource_mrn = mondoo_space.production.mrn
  roles        = ["//iam.api.mondoo.app/roles/editor"]
}
` + "```",

		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "ID of the team. If not provided, it will be auto-generated.",
				Optional:            true,
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
					stringplanmodifier.RequiresReplace(),
				},
				Validators: []validator.String{
					mondoovalidator.Id(),
				},
			},
			"mrn": schema.StringAttribute{
				MarkdownDescription: "Mondoo Resource Name (MRN) of the team.",
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Name of the team.",
				Required:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
				Validators: []validator.String{
					mondoovalidator.Name(),
				},
			},
			"description": schema.StringAttribute{
				MarkdownDescription: "Description of the team.",
				Optional:            true,
				Computed:            true,
			},
			"email": schema.StringAttribute{
				MarkdownDescription: "Contact email for the team.",
				Optional:            true,
			},
			"external_link": schema.StringAttribute{
				MarkdownDescription: "Link to the team, such as its member list in the identity provider, a request portal or a wiki. Optional. When set, Mondoo shows it instead of the links of the team's external group mappings. Must be an `http://` or `https://` URL. Removing it clears the link.",
				Optional:            true,
				Validators: []validator.String{
					stringvalidator.LengthBetween(1, 2048),
					// The scheme only; the API checks the rest of the URL.
					stringvalidator.RegexMatches(regexp.MustCompile(`(?i)^https?://`), "must be an http:// or https:// URL"),
				},
			},
			"scope_mrn": schema.StringAttribute{
				MarkdownDescription: "MRN of the scope (organization or space) that owns this team.",
				Required:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
		},
	}
}

func (r *TeamResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *TeamResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data TeamResourceModel

	// Read Terraform plan data into the model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// Create the team using GraphQL mutation
	input := CreateTeamInput{
		Name:        mondoov1.String(data.Name.ValueString()),
		Description: mondoov1.String(data.Description.ValueString()),
		ScopeMrn:    mondoov1.String(data.ScopeMrn.ValueString()),
	}

	// Set ID if provided
	if !data.Id.IsNull() && !data.Id.IsUnknown() {
		input.Id = mondoov1.NewStringPtr(mondoov1.String(data.Id.ValueString()))
	}

	if !data.Email.IsNull() && !data.Email.IsUnknown() {
		input.Email = mondoov1.NewStringPtr(mondoov1.String(data.Email.ValueString()))
	}
	if !data.ExternalLink.IsNull() && !data.ExternalLink.IsUnknown() {
		input.ExternalLink = mondoov1.NewStringPtr(mondoov1.String(data.ExternalLink.ValueString()))
	}

	team, err := r.client.CreateTeam(ctx, input)
	if err != nil {
		resp.Diagnostics.AddError(
			"Error creating team",
			fmt.Sprintf("Could not create team: %s", err),
		)
		return
	}

	// Update the model with response data
	data.Id = types.StringValue(string(team.Id))
	data.Mrn = types.StringValue(string(team.Mrn))
	data.Name = types.StringValue(string(team.Name))
	data.Description = types.StringValue(string(team.Description))
	if team.Email != "" {
		data.Email = types.StringValue(string(team.Email))
	}
	data.ExternalLink = teamExternalLink(team)
	data.ScopeMrn = types.StringValue(string(team.ScopeMrn))

	tflog.Trace(ctx, "created team", map[string]interface{}{
		"mrn": data.Mrn.ValueString(),
	})

	// Save data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *TeamResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data TeamResourceModel

	// Read Terraform prior state data into the model
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// Get team from API
	team, err := r.client.GetTeam(ctx, data.Mrn.ValueString())
	if err != nil {
		resp.Diagnostics.AddError(
			"Error reading team",
			fmt.Sprintf("Could not read team %s: %s", data.Mrn.ValueString(), err),
		)
		return
	}

	// Update model with current state
	data.Id = types.StringValue(string(team.Id))
	data.Name = types.StringValue(string(team.Name))
	data.Description = types.StringValue(string(team.Description))
	if team.Email != "" {
		data.Email = types.StringValue(string(team.Email))
	} else {
		data.Email = types.StringNull()
	}
	data.ExternalLink = teamExternalLink(team)
	data.ScopeMrn = types.StringValue(string(team.ScopeMrn))

	// Save updated data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *TeamResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data TeamResourceModel

	// Read Terraform plan data into the model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// Update the team using GraphQL mutation
	updateInput := UpdateTeamInput{
		Mrn:         mondoov1.String(data.Mrn.ValueString()),
		Name:        mondoov1.String(data.Name.ValueString()),
		Description: mondoov1.String(data.Description.ValueString()),
	}
	if !data.Email.IsNull() && !data.Email.IsUnknown() {
		updateInput.Email = mondoov1.NewStringPtr(mondoov1.String(data.Email.ValueString()))
	}
	updateInput.ExternalLink = teamExternalLinkUpdate(data.ExternalLink)
	team, err := r.client.UpdateTeam(ctx, updateInput)
	if err != nil {
		resp.Diagnostics.AddError(
			"Error updating team",
			fmt.Sprintf("Could not update team %s: %s", data.Mrn.ValueString(), err),
		)
		return
	}

	// Update the model with response data
	data.Name = types.StringValue(string(team.Name))
	data.Description = types.StringValue(string(team.Description))
	if team.Email != "" {
		data.Email = types.StringValue(string(team.Email))
	} else {
		data.Email = types.StringNull()
	}
	data.ExternalLink = teamExternalLink(team)

	tflog.Trace(ctx, "updated team", map[string]interface{}{
		"mrn": data.Mrn.ValueString(),
	})

	// Save updated data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *TeamResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data TeamResourceModel

	// Read Terraform prior state data into the model
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// Delete the team using GraphQL mutation
	err := r.client.DeleteTeam(ctx, data.Mrn.ValueString())
	if err != nil {
		resp.Diagnostics.AddError(
			"Error deleting team",
			fmt.Sprintf("Could not delete team %s: %s", data.Mrn.ValueString(), err),
		)
		return
	}

	tflog.Trace(ctx, "deleted team", map[string]interface{}{
		"mrn": data.Mrn.ValueString(),
	})
}

// teamExternalLink is the team's link as state: null when the team has none.
func teamExternalLink(team TeamPayload) types.String {
	if team.ExternalLink == "" {
		return types.StringNull()
	}
	return types.StringValue(string(team.ExternalLink))
}

// teamExternalLinkUpdate is the link an update sends. A link removed from
// the configuration is sent as an empty string, which clears it; an unknown
// one is not sent, which leaves it as it is.
func teamExternalLinkUpdate(link types.String) *mondoov1.String {
	if link.IsUnknown() {
		return nil
	}
	return mondoov1.NewStringPtr(mondoov1.String(link.ValueString()))
}
