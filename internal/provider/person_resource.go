// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package provider

import (
	"context"
	"fmt"
	"regexp"
	"strings"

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

var (
	_ resource.Resource                = (*PersonResource)(nil)
	_ resource.ResourceWithImportState = (*PersonResource)(nil)
)

func NewPersonResource() resource.Resource {
	return &PersonResource{}
}

// PersonResource manages an organization's record of a person.
type PersonResource struct {
	client *ExtendedGqlClient
}

type PersonResourceModel struct {
	Mrn      types.String `tfsdk:"mrn"`
	ScopeMrn types.String `tfsdk:"scope_mrn"`
	Email    types.String `tfsdk:"email"`
	Name     types.String `tfsdk:"name"`
}

func (r *PersonResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_person"
}

func (r *PersonResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: `Manages an organization's record of a person who can own resources. The person need not be a Mondoo user, and the record grants no access.

Use it to give a person a name or more contact channels (` + "`mondoo_contact_channel`" + `). To only make someone an owner, their email in ` + "`mondoo_owners`" + ` is enough: Mondoo adds the person itself.

An organization has one person for each email address. If the person already exists, for example because they were made an owner in the console, this resource takes over that record.

Destroying the resource deletes the person and their contact channels. Mondoo refuses that while the person still owns something, so owners set elsewhere are never lost. To stop managing such a person without deleting them, use a ` + "`removed`" + ` block.

Set ` + "`create_before_destroy`" + ` when ` + "`mondoo_owners`" + ` refers to the person, as in the example. Without it Terraform deletes the person before it updates the owners, and Mondoo refuses.

Unless the instance skips consent, Mondoo emails a new person to verify their address. Managing people needs a role on the organization or the platform.`,

		Attributes: map[string]schema.Attribute{
			"mrn": schema.StringAttribute{
				MarkdownDescription: "MRN of the person.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"scope_mrn": schema.StringAttribute{
				MarkdownDescription: "MRN of the organization the person belongs to. On an instance that skips consent it can also be the platform, `//platform.api.mondoo.app`.",
				Required:            true,
				Validators: []validator.String{
					stringvalidator.RegexMatches(regexp.MustCompile(`^//(captain\.api\.mondoo\.app/organizations/[^/]+|platform\.api\.mondoo\.app)$`), "must be an organization MRN or the platform's"),
				},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"email": schema.StringAttribute{
				MarkdownDescription: "The person's email address. Compared without case: Mondoo stores it lowercased. Another address is another person.",
				Required:            true,
				Validators: []validator.String{
					stringvalidator.RegexMatches(regexp.MustCompile(`^[^@\s]+@[^@\s]+$`), "must be an email address"),
				},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplaceIf(emailChanged, "Another address is another person.", "Another address is another person.")},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "The person's name. When not set, the name Mondoo has stays; an empty string removes it.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *PersonResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

// setFromPayload copies the person into the model. The configured email is
// kept when it differs from the stored one only in case, and a name that
// differs only in surrounding space, which Mondoo trims.
func (m *PersonResourceModel) setFromPayload(p PersonPayload) {
	m.Mrn = types.StringValue(string(p.Mrn))
	m.ScopeMrn = types.StringValue(string(p.ScopeMrn))
	if !strings.EqualFold(m.Email.ValueString(), string(p.Email)) {
		m.Email = types.StringValue(string(p.Email))
	}
	name := ""
	if p.Name != nil {
		name = string(*p.Name)
	}
	switch {
	case !m.Name.IsNull() && !m.Name.IsUnknown() && strings.TrimSpace(m.Name.ValueString()) == name:
	case name == "":
		m.Name = types.StringNull()
	default:
		m.Name = types.StringValue(name)
	}
}

func (r *PersonResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data PersonResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	input := CreatePersonInput{
		ScopeMrn: mondoov1.String(data.ScopeMrn.ValueString()),
		Email:    mondoov1.String(data.Email.ValueString()),
	}
	hasName := !data.Name.IsNull() && !data.Name.IsUnknown()
	if hasName {
		input.Name = mondoov1.NewStringPtr(mondoov1.String(data.Name.ValueString()))
	}
	person, err := r.client.CreatePerson(ctx, input)
	if err != nil {
		resp.Diagnostics.AddError("Failed to create person", err.Error())
		return
	}
	// Creating does not remove the name of a person who already exists.
	if hasName && strings.TrimSpace(data.Name.ValueString()) == "" && person.Name != nil {
		// On an error the next apply finds the person again. Saving them now
		// would taint the resource, and the next apply would delete them.
		if person, err = r.client.UpdatePerson(ctx, UpdatePersonInput{Mrn: person.Mrn}); err != nil {
			resp.Diagnostics.AddError("Failed to remove the person's name", err.Error())
			return
		}
	}
	data.setFromPayload(person)
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *PersonResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data PersonResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	person, err := r.client.GetPerson(ctx, data.Mrn.ValueString())
	if isNotFoundError(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Failed to read person", err.Error())
		return
	}
	data.setFromPayload(person)
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *PersonResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data PersonResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var person PersonPayload
	var err error
	if data.Name.IsNull() || data.Name.IsUnknown() {
		// Only the spelling of the email changed.
		person, err = r.client.GetPerson(ctx, data.Mrn.ValueString())
	} else {
		person, err = r.client.UpdatePerson(ctx, UpdatePersonInput{
			Mrn:  mondoov1.String(data.Mrn.ValueString()),
			Name: mondoov1.String(data.Name.ValueString()),
		})
	}
	if err != nil {
		resp.Diagnostics.AddError("Failed to update person", err.Error())
		return
	}
	data.setFromPayload(person)
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *PersonResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data PersonResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.DeletePerson(ctx, data.Mrn.ValueString()); err != nil && !isNotFoundError(err) {
		resp.Diagnostics.AddError("Failed to delete person", err.Error())
	}
}

// ImportState takes the person's MRN.
func (r *PersonResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("mrn"), req, resp)
}
