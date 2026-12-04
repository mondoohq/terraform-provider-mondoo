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
)

var (
	_ resource.Resource                = (*ContactChannelResource)(nil)
	_ resource.ResourceWithImportState = (*ContactChannelResource)(nil)
)

func NewContactChannelResource() resource.Resource {
	return &ContactChannelResource{}
}

// ContactChannelResource manages one email channel of a team or a person.
type ContactChannelResource struct {
	client *ExtendedGqlClient
}

type ContactChannelResourceModel struct {
	Mrn        types.String `tfsdk:"mrn"`
	SubjectMrn types.String `tfsdk:"subject_mrn"`
	Email      types.String `tfsdk:"email"`
	Verified   types.Bool   `tfsdk:"verified"`
	DoNotUse   types.Bool   `tfsdk:"do_not_use"`
}

// contactChannelsSegment separates a channel's subject from its id in the
// channel's MRN: <subject MRN>/contactchannels/<id>.
const contactChannelsSegment = "/contactchannels/"

func (r *ContactChannelResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_contact_channel"
}

func (r *ContactChannelResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: `Manages an email address a team or a person is reached at, in addition to their own email.

Mondoo sends ownership messages, such as escalations of a finding to its owners, to a team's or a person's channels. Unless the instance skips consent, Mondoo emails a new address to verify it and sends nothing else there until it is verified, and an address that unsubscribed gets nothing again.

A team's own email and a person's primary email are channels too, but they are managed on the team (` + "`mondoo_team`" + `) or come from the person's record, not here.

Managing channels needs a role on the organization or the platform, also for the channels of a space's team.`,

		Attributes: map[string]schema.Attribute{
			"mrn": schema.StringAttribute{
				MarkdownDescription: "MRN of the channel.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"subject_mrn": schema.StringAttribute{
				MarkdownDescription: "MRN of the team (`mondoo_team`) or the person (`mondoo_person`) the channel belongs to.",
				Required:            true,
				Validators: []validator.String{
					stringvalidator.RegexMatches(regexp.MustCompile(`^//captain\.api\.mondoo\.app/`), "must be a team or person MRN"),
				},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"email": schema.StringAttribute{
				MarkdownDescription: "The email address. Compared without case: Mondoo stores it lowercased.",
				Required:            true,
				Validators: []validator.String{
					stringvalidator.RegexMatches(regexp.MustCompile(`^[^@\s]+@[^@\s]+$`), "must be an email address"),
				},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplaceIf(emailChanged, "Another address is another channel.", "Another address is another channel.")},
			},
			"verified": schema.BoolAttribute{
				MarkdownDescription: "Whether the address was verified. For a person, verifying is also their consent to the organization's messages.",
				Computed:            true,
			},
			"do_not_use": schema.BoolAttribute{
				MarkdownDescription: "Whether the address unsubscribed. Nobody in the organization can undo it.",
				Computed:            true,
			},
		},
	}
}

func (r *ContactChannelResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

// emailChanged replaces the channel only for another address, not for another
// spelling of the same one.
func emailChanged(_ context.Context, req planmodifier.StringRequest, resp *stringplanmodifier.RequiresReplaceIfFuncResponse) {
	resp.RequiresReplace = !strings.EqualFold(req.StateValue.ValueString(), req.PlanValue.ValueString())
}

// setFromPayload copies the channel into the model. The configured email is
// kept when it differs from the stored one only in case.
func (m *ContactChannelResourceModel) setFromPayload(ch ContactChannelPayload) {
	m.Mrn = types.StringValue(string(ch.Mrn))
	stored := string(ch.Target.EmailTarget.Address)
	if m.Email.IsNull() || m.Email.IsUnknown() || !strings.EqualFold(m.Email.ValueString(), stored) {
		m.Email = types.StringValue(stored)
	}
	m.Verified = types.BoolValue(bool(ch.Verified))
	m.DoNotUse = types.BoolValue(bool(ch.DoNotUse))
}

func (r *ContactChannelResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data ContactChannelResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ch, err := r.client.AddContactChannel(ctx, data.SubjectMrn.ValueString(), data.Email.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Failed to add contact channel", err.Error())
		return
	}
	data.setFromPayload(ch)
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *ContactChannelResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data ContactChannelResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ch, err := r.client.GetContactChannel(ctx, data.SubjectMrn.ValueString(), data.Mrn.ValueString())
	if err != nil {
		if isNotFoundError(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Failed to read contact channel", err.Error())
		return
	}
	if ch == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	data.setFromPayload(*ch)
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

// Update only takes another spelling of the same address into the state: any
// other change replaces the channel.
func (r *ContactChannelResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data ContactChannelResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ch, err := r.client.GetContactChannel(ctx, data.SubjectMrn.ValueString(), data.Mrn.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Failed to read contact channel", err.Error())
		return
	}
	if ch == nil {
		resp.Diagnostics.AddError("Contact channel not found", fmt.Sprintf("%s was removed outside Terraform", data.Mrn.ValueString()))
		return
	}
	data.setFromPayload(*ch)
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *ContactChannelResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data ContactChannelResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.DeleteContactChannel(ctx, data.Mrn.ValueString()); err != nil && !isNotFoundError(err) {
		resp.Diagnostics.AddError("Failed to remove contact channel", err.Error())
	}
}

// ImportState takes the channel's MRN; its subject is the part before
// /contactchannels/.
func (r *ContactChannelResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	subject, ok := channelSubject(req.ID)
	if !ok {
		resp.Diagnostics.AddError("Invalid import ID", fmt.Sprintf("%q is not a contact channel MRN (<team or person MRN>/contactchannels/<id>)", req.ID))
		return
	}
	ch, err := r.client.GetContactChannel(ctx, subject, req.ID)
	if err != nil {
		resp.Diagnostics.AddError("Failed to read contact channel", err.Error())
		return
	}
	if ch == nil {
		resp.Diagnostics.AddError("Contact channel not found", fmt.Sprintf("%s has no channel %s", subject, req.ID))
		return
	}
	if ch.Primary {
		resp.Diagnostics.AddError("Cannot import a primary email", fmt.Sprintf("%s is the subject's own email, which cannot be removed here. Manage a team's email with mondoo_team.", req.ID))
		return
	}
	data := ContactChannelResourceModel{SubjectMrn: types.StringValue(subject), Email: types.StringNull()}
	data.setFromPayload(*ch)
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func channelSubject(channelMrn string) (string, bool) {
	i := strings.LastIndex(channelMrn, contactChannelsSegment)
	if i <= 0 || i+len(contactChannelsSegment) == len(channelMrn) {
		return "", false
	}
	return channelMrn[:i], true
}
