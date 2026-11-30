// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package provider

import (
	"context"
	"fmt"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	mondoov1 "go.mondoo.com/mondoo-go"
)

// Ensure provider defined types fully satisfy framework interfaces.
var _ resource.Resource = &TeamExternalGroupMappingResource{}
var _ resource.ResourceWithImportState = &TeamExternalGroupMappingResource{}

func NewTeamExternalGroupMappingResource() resource.Resource {
	return &TeamExternalGroupMappingResource{}
}

// TeamExternalGroupMappingResource defines the resource implementation.
type TeamExternalGroupMappingResource struct {
	client *ExtendedGqlClient
}

// TeamExternalGroupMappingResourceModel describes the resource data model.
type TeamExternalGroupMappingResourceModel struct {
	Mrn          types.String `tfsdk:"mrn"`
	TeamMrn      types.String `tfsdk:"team_mrn"`
	ExternalId   types.String `tfsdk:"external_id"`
	ExternalLink types.String `tfsdk:"external_link"`
	CreatedAt    types.String `tfsdk:"created_at"`
}

// setFromPayload copies what the API returned into the model.
func (m *TeamExternalGroupMappingResourceModel) setFromPayload(p TeamExternalGroupMappingPayload) {
	m.Mrn = types.StringValue(string(p.Mrn))
	m.TeamMrn = types.StringValue(string(p.Team.Mrn))
	m.ExternalId = types.StringValue(string(p.ExternalId))
	m.ExternalLink = storedExternalLink(p)
	m.CreatedAt = types.StringValue(string(p.CreatedAt))
}

// storedExternalLink is the link stored on the mapping, or null when none is
// stored. A link Mondoo generated from the external ID is not configuration,
// so it stays out of the state: an unset external_link shows no change.
func storedExternalLink(p TeamExternalGroupMappingPayload) types.String {
	if p.ExternalLinkDerived || p.ExternalLink == nil || *p.ExternalLink == "" {
		return types.StringNull()
	}
	return types.StringValue(string(*p.ExternalLink))
}

// externalLinkInput is the configured link as an API input, nil when unset.
func externalLinkInput(link types.String) *mondoov1.String {
	if link.IsNull() || link.IsUnknown() {
		return nil
	}
	return mondoov1.NewStringPtr(mondoov1.String(link.ValueString()))
}

func (r *TeamExternalGroupMappingResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_team_external_group_mapping"
}

func (r *TeamExternalGroupMappingResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: `This resource manages external group mappings for Mondoo teams. External group mappings link OIDC group claims to teams, enabling automatic team membership based on identity provider group membership.`,

		Attributes: map[string]schema.Attribute{
			"mrn": schema.StringAttribute{
				MarkdownDescription: "Mondoo Resource Name (MRN) of the team external group mapping.",
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"team_mrn": schema.StringAttribute{
				MarkdownDescription: "MRN of the team to map the external group to.",
				Required:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"external_id": schema.StringAttribute{
				MarkdownDescription: "External group ID from the OIDC provider (e.g., group name or UUID).",
				Required:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"external_link": schema.StringAttribute{
				MarkdownDescription: "Link to this group in the identity provider's admin console, shown on the team unless the team has an `external_link` of its own. Optional: when it is not set, Mondoo generates a link for a Microsoft Entra ID group from its object ID (the group's member list in the Azure portal), and none for other identity providers. Must be an `http://` or `https://` URL. Setting it requires platform administrator permission, as creating the mapping does.",
				Optional:            true,
				Validators: []validator.String{
					stringvalidator.LengthBetween(1, 2048),
					// The scheme only; the API checks the rest of the URL.
					stringvalidator.RegexMatches(regexp.MustCompile(`(?i)^https?://`), "must be an http:// or https:// URL"),
				},
			},
			"created_at": schema.StringAttribute{
				MarkdownDescription: "RFC 3339 timestamp when the team external group mapping was created.",
				Computed:            true,
			},
		},
	}
}

func (r *TeamExternalGroupMappingResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	// Prevent panic if the provider has not been configured.
	if req.ProviderData == nil {
		return
	}

	client, ok := req.ProviderData.(*ExtendedGqlClient)

	if !ok {
		resp.Diagnostics.AddError(
			"Unexpected Resource Configure Type",
			fmt.Sprintf("Expected *ExtendedGqlClient, got: %T. Please report this issue to the provider developers.", req.ProviderData),
		)

		return
	}

	r.client = client
}

func (r *TeamExternalGroupMappingResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data TeamExternalGroupMappingResourceModel

	// Read Terraform plan data into the model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	// Create the team external group mapping
	input := AddTeamExternalGroupMappingInput{
		TeamMrn:      mondoov1.String(data.TeamMrn.ValueString()),
		ExternalId:   mondoov1.String(data.ExternalId.ValueString()),
		ExternalLink: externalLinkInput(data.ExternalLink),
	}

	payload, err := r.client.AddTeamExternalGroupMapping(ctx, input)
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to create team external group mapping, got error: %s", err))
		return
	}

	// Map response back to schema
	data.setFromPayload(payload)

	// Save data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *TeamExternalGroupMappingResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data TeamExternalGroupMappingResourceModel

	// Read Terraform prior state data into the model
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	// Get the team external group mapping from the API
	payload, err := r.client.GetTeamExternalGroupMapping(ctx, data.Mrn.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to read team external group mapping, got error: %s", err))
		return
	}

	// Map response back to schema
	data.setFromPayload(payload)

	// Save updated data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

// Update changes only external_link: team_mrn and external_id replace the
// mapping. A removed external_link clears the stored link, so Mondoo generates
// one again where it can.
func (r *TeamExternalGroupMappingResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state TeamExternalGroupMappingResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	payload, err := r.client.SetTeamExternalGroupMappingLink(ctx, SetTeamExternalGroupMappingLinkInput{
		Mrn:          mondoov1.String(state.Mrn.ValueString()),
		ExternalLink: externalLinkInput(plan.ExternalLink),
	})
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to set the link of team external group mapping, got error: %s", err))
		return
	}

	plan.setFromPayload(payload)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *TeamExternalGroupMappingResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data TeamExternalGroupMappingResourceModel

	// Read Terraform prior state data into the model
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	// Delete the team external group mapping
	err := r.client.RemoveTeamExternalGroupMapping(ctx, data.Mrn.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to delete team external group mapping, got error: %s", err))
		return
	}
}

func (r *TeamExternalGroupMappingResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("mrn"), req, resp)
}
