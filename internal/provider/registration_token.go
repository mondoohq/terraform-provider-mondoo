// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package provider

import (
	"context"
	"fmt"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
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
var _ resource.Resource = &RegistrationTokenResource{}

func NewRegistrationTokenResource() resource.Resource {
	return &RegistrationTokenResource{}
}

// RegistrationTokenResource defines the resource implementation.
type RegistrationTokenResource struct {
	client *ExtendedGqlClient
}

// RegistrationTokenResourceModel describes the resource data model.
type RegistrationTokenResourceModel struct {
	Mrn types.String `tfsdk:"mrn"`

	// scope
	SpaceID types.String `tfsdk:"space_id"`
	OrgID   types.String `tfsdk:"org_id"`

	// registration token details
	Description  types.String `tfsdk:"description"`
	NoExpiration types.Bool   `tfsdk:"no_expiration"`
	ExpiresIn    types.String `tfsdk:"expires_in"`
	RoutingTag   types.String `tfsdk:"routing_tag"`

	// output
	ExpiresAt types.String `tfsdk:"expires_at"`
	Revoked   types.Bool   `tfsdk:"revoked"`
	Result    types.String `tfsdk:"result"`
}

func (r *RegistrationTokenResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_registration_token"
}

func (r *RegistrationTokenResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Registration token resource",

		Attributes: map[string]schema.Attribute{
			"space_id": schema.StringAttribute{
				MarkdownDescription: "Identifier of the Mondoo space in which to create the token. If there is no space ID, the provider space is used.",
				Optional:            true,
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"org_id": schema.StringAttribute{
				MarkdownDescription: "Identifier of the Mondoo organization in which to create the token. Assets that register with an organization token go to the space an organization routing rule picks. Conflicts with `space_id`.",
				Optional:            true,
				Validators: []validator.String{
					stringvalidator.ConflictsWith(path.MatchRoot("space_id")),
				},
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"routing_tag": routingTagSchemaAttribute(
				"Routing tag that every client registered with this token carries.",
				stringplanmodifier.RequiresReplace(),
			),
			"mrn": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The Mondoo Resource Name (MRN) of the created token.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"description": schema.StringAttribute{
				MarkdownDescription: "Description of the token.",
				Optional:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"no_expiration": schema.BoolAttribute{ // TODO: add check that either no_expiration or expires_in needs to be set
				MarkdownDescription: "If set to true, the token will not expire.",
				Optional:            true,
			},
			"expires_in": schema.StringAttribute{
				MarkdownDescription: "The duration after which the token will expire, such as `30m`, `24h`, or `720h` (30 days). Valid units are `s`, `m` (minutes), and `h`. Days, weeks, and years aren't supported, so use hours instead.",
				Optional:            true,
			},
			"revoked": schema.BoolAttribute{
				MarkdownDescription: "If set to true, the token is revoked.",
				Optional:            true,
				Computed:            true,
			},
			"expires_at": schema.StringAttribute{
				MarkdownDescription: "The date and time when the token will expire.",
				Optional:            true,
				Computed:            true,
			},
			"result": schema.StringAttribute{
				Description: "The generated token.",
				Computed:    true,
				Sensitive:   true,
			},
		},
	}
}

func (r *RegistrationTokenResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *RegistrationTokenResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data RegistrationTokenResourceModel

	// Read Terraform plan data into the model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	// Do GraphQL request to API to create the resource
	description := data.Description.ValueString()

	// An organization token has no space; otherwise compute and validate the space.
	var scopeMrn string
	if orgID := data.OrgID.ValueString(); orgID != "" {
		scopeMrn = orgPrefix + orgID
		data.SpaceID = types.StringNull()
	} else {
		space, err := r.client.ComputeSpace(data.SpaceID)
		if err != nil {
			resp.Diagnostics.AddError("Invalid Configuration", err.Error())
			return
		}
		scopeMrn = space.MRN()
		data.SpaceID = types.StringValue(space.ID())
	}
	ctx = tflog.SetField(ctx, "scope_mrn", scopeMrn)

	var expires_in *mondoov1.Int
	if !data.ExpiresIn.IsNull() {
		duration, err := time.ParseDuration(data.ExpiresIn.ValueString())
		if err != nil {
			resp.Diagnostics.AddError(
				"Invalid expires_in value: "+data.ExpiresIn.ValueString(),
				"Invalid expires_in value: "+data.ExpiresIn.ValueString(),
			)
			return
		}
		expires_in = mondoov1.NewIntPtr(mondoov1.Int(duration.Seconds()))
	}

	var noExpiration *mondoov1.Boolean
	if !data.NoExpiration.IsNull() {
		noExpiration = mondoov1.NewBooleanPtr(mondoov1.Boolean(data.NoExpiration.ValueBool()))
	}

	if expires_in != nil && noExpiration != nil {
		resp.Diagnostics.AddError(
			"Either expires_in or no_expiration must be set",
			"Either expires_in or no_expiration must be set",
		)
		return
	}

	registrationTokenInput := mondoov1.RegistrationTokenInput{
		Description:  mondoov1.NewStringPtr(mondoov1.String(description)),
		ScopeMrn:     mondoov1.NewStringPtr(mondoov1.String(scopeMrn)),
		ExpiresIn:    expires_in,
		NoExpiration: noExpiration,
	}
	if tag := data.RoutingTag.ValueString(); tag != "" {
		registrationTokenInput.RoutingTag = mondoov1.NewStringPtr(mondoov1.String(tag))
	}

	tflog.Trace(ctx, "RegistrationTokenInput", map[string]interface{}{
		"input": fmt.Sprintf("%+v", registrationTokenInput),
	})

	var generateRegistrationToken struct {
		RegistrationToken struct {
			Mrn         mondoov1.String
			Description mondoov1.String
			Token       mondoov1.String
			Revoked     mondoov1.Boolean
			ExpiresAt   mondoov1.String
		} `graphql:"generateRegistrationToken(input: $input)"`
	}

	err := r.client.Mutate(ctx, &generateRegistrationToken, registrationTokenInput, nil)
	if err != nil {
		resp.Diagnostics.
			AddError("Client Error",
				fmt.Sprintf("Unable to create registration token. Got error: %s", err),
			)
		return
	}

	// Save space mrn into the Terraform state.
	data.Mrn = types.StringValue(string(generateRegistrationToken.RegistrationToken.Mrn))
	data.Result = types.StringValue(string(generateRegistrationToken.RegistrationToken.Token))
	data.Revoked = types.BoolValue(bool(generateRegistrationToken.RegistrationToken.Revoked))
	data.ExpiresAt = types.StringValue(string(generateRegistrationToken.RegistrationToken.ExpiresAt))

	// Write logs using the tflog package
	tflog.Trace(ctx, "created a token resource")

	// Save data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *RegistrationTokenResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data RegistrationTokenResourceModel

	// Read Terraform prior state data into the model
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	// nothing to do here, we already have the data in the state

	// Save updated data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *RegistrationTokenResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data RegistrationTokenResourceModel

	// Read Terraform plan data into the model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	// Save updated data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *RegistrationTokenResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data RegistrationTokenResourceModel

	// Read Terraform prior state data into the model
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	// The server stores only tokens that live 24h or longer; a shorter one
	// cannot be revoked and expires on its own.
	if !isLongLivedRegistrationToken(data) {
		tflog.Debug(ctx, "short-lived registration token expires on its own; nothing to revoke")
		return
	}

	// Do GraphQL request to API to revoke the token.
	var revokeMutation struct {
		RevokeRegistrationTokenResponse struct {
			RevokeRegistrationTokenSuccess struct {
				Ok mondoov1.Boolean
			} `graphql:"... on RevokeRegistrationTokenSuccess"`
			RevokeRegistrationTokenFailure struct {
				Message mondoov1.String
				Code    mondoov1.String
			} `graphql:"... on RevokeRegistrationTokenFailure"`
		} `graphql:"revokeRegistrationToken(input: $input)"`
	}

	revokeInput := mondoov1.RevokeRegistrationTokenInput{
		Mrn: mondoov1.String(data.Mrn.ValueString()),
	}
	tflog.Trace(ctx, "RevokeRegistrationTokenInput", map[string]interface{}{
		"input": fmt.Sprintf("%+v", revokeInput),
	})
	err := r.client.Mutate(ctx, &revokeMutation, revokeInput, nil)
	if err != nil {
		resp.Diagnostics.
			AddError("Client Error",
				fmt.Sprintf("Unable to revoke registration token. Got error: %s", err),
			)
		return
	}
	if msg := revokeMutation.RevokeRegistrationTokenResponse.RevokeRegistrationTokenFailure.Message; msg != "" {
		resp.Diagnostics.AddError("Client Error",
			fmt.Sprintf("Unable to revoke registration token. Got error: %s", msg),
		)
	}
}

// isLongLivedRegistrationToken mirrors the server: a token is stored, and can be
// revoked, when it does not expire or lives at least 24h. The API defaults an
// unset expiry to 60 seconds.
func isLongLivedRegistrationToken(data RegistrationTokenResourceModel) bool {
	if data.NoExpiration.ValueBool() {
		return true
	}
	d, err := time.ParseDuration(data.ExpiresIn.ValueString())
	return err == nil && d >= 24*time.Hour
}

// We do not support the import of this resource yet.
//func (r *RegistrationTokenResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
//	resource.ImportStatePassthroughID(ctx, path.Root("mrn"), req, resp)
//}
