// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
)

var (
	_ resource.Resource                = (*AnnotationEnforcementResource)(nil)
	_ resource.ResourceWithConfigure   = (*AnnotationEnforcementResource)(nil)
	_ resource.ResourceWithImportState = (*AnnotationEnforcementResource)(nil)
)

func NewAnnotationEnforcementResource() resource.Resource {
	return &AnnotationEnforcementResource{}
}

// AnnotationEnforcementResource manages the enforcement mode of the
// platform's or an organization's annotation definitions. A scope has one.
type AnnotationEnforcementResource struct {
	client *ExtendedGqlClient
}

type AnnotationEnforcementResourceModel struct {
	ScopeMrn types.String `tfsdk:"scope_mrn"`
	Mode     types.String `tfsdk:"mode"`
}

func (r *AnnotationEnforcementResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_annotation_enforcement"
}

func (r *AnnotationEnforcementResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: `Sets how strictly the platform's or an organization's annotation definitions are enforced on asset annotations. See ` + "`mondoo_annotation_definition`" + `.

An annotation breaks the rules when its value isn't one its definition allows, or when its key isn't defined while the platform or the organization defines any key. Annotations whose keys start with ` + "`mondoo.com/`" + ` never do. What happens then depends on the mode:

- ` + "`OFF`" + `: nothing is checked. This is the default for every scope.
- ` + "`WARN`" + `: the annotation is stored as sent, and the violation is recorded.
- ` + "`DROP`" + `: a scan stores the asset without the annotation, and cnspec prints a warning. Setting it in the console or the API is refused.
- ` + "`FAIL`" + `: the scan fails. Setting it in the console or the API is refused.

Every violation, in every mode but ` + "`OFF`" + `, is recorded where the organization's and the platform's admins can review it. A value an asset already has, sent again unchanged, is never a violation, so changing the rules doesn't affect what assets already store.

When the platform and an organization both set a mode, the stricter one applies: an organization can tighten the platform's mode but not loosen it.

This is an **authoritative** resource: there can be only one per scope. Destroying it sets the mode back to ` + "`OFF`" + `.

Managing this resource requires permission to change the scope's annotation definitions, which the organization's Owner, Editor, and Annotation Definitions Manager roles grant.`,

		Attributes: map[string]schema.Attribute{
			"scope_mrn": schema.StringAttribute{
				MarkdownDescription: "The scope whose mode to set. " + annotationScopeMrnHelp,
				Required:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
				Validators: []validator.String{
					stringvalidator.RegexMatches(annotationRuleScopeRegexp, annotationRuleScopeRequired),
				},
			},
			"mode": schema.StringAttribute{
				MarkdownDescription: "The enforcement mode: `OFF`, `WARN`, `DROP` or `FAIL`.",
				Required:            true,
				Validators: []validator.String{
					stringvalidator.OneOf(annotationEnforcementModes...),
				},
			},
		},
	}
}

func (r *AnnotationEnforcementResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *AnnotationEnforcementResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data AnnotationEnforcementResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if _, err := r.client.SetAnnotationEnforcementMode(ctx, data.ScopeMrn.ValueString(), data.Mode.ValueString()); err != nil {
		resp.Diagnostics.AddError("Failed to set annotation enforcement mode", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *AnnotationEnforcementResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data AnnotationEnforcementResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	set, err := r.client.GetAnnotationDefinitions(ctx, data.ScopeMrn.ValueString())
	if err != nil {
		if isNotFoundError(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Failed to read annotation enforcement mode", err.Error())
		return
	}
	data.Mode = types.StringValue(ownAnnotationEnforcementMode(set))
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *AnnotationEnforcementResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data AnnotationEnforcementResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if _, err := r.client.SetAnnotationEnforcementMode(ctx, data.ScopeMrn.ValueString(), data.Mode.ValueString()); err != nil {
		resp.Diagnostics.AddError("Failed to update annotation enforcement mode", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

// Delete sets the mode back to OFF, the default.
func (r *AnnotationEnforcementResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data AnnotationEnforcementResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	tflog.Debug(ctx, "setting annotation enforcement mode to OFF", map[string]interface{}{
		"scopeMrn": data.ScopeMrn.ValueString(),
	})
	if _, err := r.client.SetAnnotationEnforcementMode(ctx, data.ScopeMrn.ValueString(), annotationEnforcementModeOff); err != nil && !isNotFoundError(err) {
		resp.Diagnostics.AddError("Failed to turn off annotation enforcement", err.Error())
	}
}

// ImportState takes the scope MRN.
func (r *AnnotationEnforcementResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if err := annotationRuleScope(req.ID); err != nil {
		resp.Diagnostics.AddError("Invalid import ID", err.Error())
		return
	}
	set, err := r.client.GetAnnotationDefinitions(ctx, req.ID)
	if err != nil {
		resp.Diagnostics.AddError("Failed to import annotation enforcement mode", err.Error())
		return
	}
	data := AnnotationEnforcementResourceModel{
		ScopeMrn: types.StringValue(req.ID),
		Mode:     types.StringValue(ownAnnotationEnforcementMode(set)),
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

// ownAnnotationEnforcementMode is the mode the listed scope sets itself; a
// scope that sets none is OFF.
func ownAnnotationEnforcementMode(set *AnnotationDefinitionSetPayload) string {
	if set == nil || set.OwnEnforcementMode == nil || *set.OwnEnforcementMode == "" {
		return annotationEnforcementModeOff
	}
	return *set.OwnEnforcementMode
}
