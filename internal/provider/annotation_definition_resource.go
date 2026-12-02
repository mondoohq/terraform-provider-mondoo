// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package provider

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	mondoov1 "go.mondoo.com/mondoo-go"
)

var (
	_ resource.Resource                   = (*AnnotationDefinitionResource)(nil)
	_ resource.ResourceWithConfigure      = (*AnnotationDefinitionResource)(nil)
	_ resource.ResourceWithImportState    = (*AnnotationDefinitionResource)(nil)
	_ resource.ResourceWithValidateConfig = (*AnnotationDefinitionResource)(nil)
)

func NewAnnotationDefinitionResource() resource.Resource {
	return &AnnotationDefinitionResource{}
}

// AnnotationDefinitionResource manages one asset annotation key the platform
// or an organization defines.
type AnnotationDefinitionResource struct {
	client *ExtendedGqlClient
}

type AnnotationDefinitionResourceModel struct {
	ScopeMrn      types.String `tfsdk:"scope_mrn"`
	Key           types.String `tfsdk:"key"`
	Description   types.String `tfsdk:"description"`
	AllowedValues types.List   `tfsdk:"allowed_values"`
}

// The API's limits on a definition.
const (
	annotationKeyMaxLength      = 128
	annotationValueMaxLength    = 256
	annotationMaxAllowedValues  = 1000
	annotationSystemKeyPrefix   = "mondoo.com/"
	annotationScopeMrnHelp      = "The platform MRN (`//platform.api.mondoo.app`) or an organization MRN, such as `//captain.api.mondoo.app/organizations/my-org-123456`."
	annotationRuleScopeRequired = "must be the platform MRN or an organization MRN"
)

var annotationRuleScopeRegexp = regexp.MustCompile(`^(//platform\.api\.mondoo\.app|//captain\.api\.mondoo\.app/organizations/[^/\s]+)$`)

func (r *AnnotationDefinitionResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_annotation_definition"
}

func (r *AnnotationDefinitionResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: `Defines one asset annotation key for the platform or an organization, and optionally the values it accepts.

Every space in an organization uses the platform's definitions and its organization's. When the platform and an organization define the same key, the platform's definition applies. An organization can't define a key the platform already defines.

Definitions alone change nothing on assets. What happens to an annotation the definitions don't allow depends on the scope's enforcement mode; see ` + "`mondoo_annotation_enforcement`" + `. Destroying a definition doesn't remove the annotation from assets that already have it.

Managing this resource requires permission to change the scope's annotation definitions, which the organization's Owner, Editor, and Annotation Definitions Manager roles grant.`,

		Attributes: map[string]schema.Attribute{
			"scope_mrn": schema.StringAttribute{
				MarkdownDescription: "The scope that owns the definition. " + annotationScopeMrnHelp,
				Required:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
				Validators: []validator.String{
					stringvalidator.RegexMatches(annotationRuleScopeRegexp, annotationRuleScopeRequired),
				},
			},
			"key": schema.StringAttribute{
				MarkdownDescription: fmt.Sprintf("The annotation key, in lowercase, 1 to %d characters. Asset annotations match it without regard to case. Keys starting with `%s` are reserved.", annotationKeyMaxLength, annotationSystemKeyPrefix),
				Required:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
				Validators: []validator.String{
					stringvalidator.LengthBetween(1, annotationKeyMaxLength),
				},
			},
			"description": schema.StringAttribute{
				MarkdownDescription: "What the key is for, shown to people who set it.",
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString(""),
			},
			"allowed_values": schema.ListAttribute{
				MarkdownDescription: fmt.Sprintf("The values the key accepts, at most %d, each up to %d characters. Asset annotations match them without regard to case and are stored with the spelling given here. Omit to accept any value.", annotationMaxAllowedValues, annotationValueMaxLength),
				ElementType:         types.StringType,
				Optional:            true,
				Validators: []validator.List{
					listvalidator.SizeBetween(1, annotationMaxAllowedValues),
					listvalidator.ValueStringsAre(stringvalidator.LengthBetween(1, annotationValueMaxLength)),
				},
			},
		},
	}
}

func (r *AnnotationDefinitionResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

// ValidateConfig rejects what the API would store differently than written,
// which would show as a change on every plan: a key that is not lowercase or
// has surrounding spaces, a reserved key, and allowed values that repeat
// without regard to case.
func (r *AnnotationDefinitionResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var data AnnotationDefinitionResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if !data.Key.IsNull() && !data.Key.IsUnknown() {
		key := data.Key.ValueString()
		switch {
		case key != strings.ToLower(strings.TrimSpace(key)):
			resp.Diagnostics.AddAttributeError(path.Root("key"), "Invalid annotation key",
				fmt.Sprintf("The key must be lowercase without surrounding spaces, such as %q; Mondoo stores keys that way.", strings.ToLower(strings.TrimSpace(key))))
		case strings.HasPrefix(key, annotationSystemKeyPrefix):
			resp.Diagnostics.AddAttributeError(path.Root("key"), "Reserved annotation key",
				fmt.Sprintf("Keys starting with %q are written by Mondoo and can't be defined.", annotationSystemKeyPrefix))
		}
	}

	if data.AllowedValues.IsNull() || data.AllowedValues.IsUnknown() {
		return
	}
	var values []types.String
	resp.Diagnostics.Append(data.AllowedValues.ElementsAs(ctx, &values, false)...)
	seen := make(map[string]string, len(values))
	for _, v := range values {
		if v.IsNull() || v.IsUnknown() {
			continue
		}
		folded := strings.ToLower(v.ValueString())
		if first, ok := seen[folded]; ok {
			resp.Diagnostics.AddAttributeError(path.Root("allowed_values"), "Duplicate allowed value",
				fmt.Sprintf("%q and %q are the same value: allowed values match without regard to case.", first, v.ValueString()))
			continue
		}
		seen[folded] = v.ValueString()
	}
}

func (r *AnnotationDefinitionResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data AnnotationDefinitionResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !r.set(ctx, &data, &resp.Diagnostics, "create") {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *AnnotationDefinitionResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data AnnotationDefinitionResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !r.set(ctx, &data, &resp.Diagnostics, "update") {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

// set writes the whole definition, as the API replaces it on every set.
func (r *AnnotationDefinitionResource) set(ctx context.Context, data *AnnotationDefinitionResourceModel, diags *diag.Diagnostics, verb string) bool {
	input := SetAnnotationDefinitionInput{
		ScopeMrn:    mondoov1.String(data.ScopeMrn.ValueString()),
		Key:         mondoov1.String(data.Key.ValueString()),
		Description: mondoov1.NewStringPtr(mondoov1.String(data.Description.ValueString())),
	}
	if !data.AllowedValues.IsNull() {
		var values []string
		diags.Append(data.AllowedValues.ElementsAs(ctx, &values, false)...)
		if diags.HasError() {
			return false
		}
		allowed := make([]mondoov1.String, len(values))
		for i, v := range values {
			allowed[i] = mondoov1.String(v)
		}
		input.AllowedValues = &allowed
	}

	tflog.Debug(ctx, "setting annotation definition", map[string]interface{}{
		"scopeMrn": data.ScopeMrn.ValueString(),
		"key":      data.Key.ValueString(),
	})
	if _, err := r.client.SetAnnotationDefinition(ctx, input); err != nil {
		diags.AddError(fmt.Sprintf("Failed to %s annotation definition", verb), err.Error())
		return false
	}
	return true
}

func (r *AnnotationDefinitionResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data AnnotationDefinitionResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	def, err := r.client.GetAnnotationDefinition(ctx, data.ScopeMrn.ValueString(), data.Key.ValueString())
	if err != nil {
		if isNotFoundError(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Failed to read annotation definition", err.Error())
		return
	}
	// Deleted outside of Terraform: the next plan creates it again.
	if def == nil {
		tflog.Warn(ctx, "annotation definition no longer exists, removing from state", map[string]interface{}{
			"scopeMrn": data.ScopeMrn.ValueString(),
			"key":      data.Key.ValueString(),
		})
		resp.State.RemoveResource(ctx)
		return
	}

	resp.Diagnostics.Append(flattenAnnotationDefinition(ctx, def, &data)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *AnnotationDefinitionResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data AnnotationDefinitionResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// Deleting a definition that is already gone is not an error on the API
	// side.
	if err := r.client.DeleteAnnotationDefinition(ctx, data.ScopeMrn.ValueString(), data.Key.ValueString()); err != nil && !isNotFoundError(err) {
		resp.Diagnostics.AddError("Failed to delete annotation definition", err.Error())
	}
}

// ImportState takes "<scope_mrn>/<key>".
func (r *AnnotationDefinitionResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	scopeMrn, key, err := splitAnnotationDefinitionImportID(req.ID)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import ID", err.Error())
		return
	}
	def, err := r.client.GetAnnotationDefinition(ctx, scopeMrn, key)
	if err != nil {
		resp.Diagnostics.AddError("Failed to import annotation definition", err.Error())
		return
	}
	if def == nil {
		resp.Diagnostics.AddError("No annotation definition to import",
			fmt.Sprintf("%s doesn't define the annotation key %q.", scopeMrn, key))
		return
	}

	data := AnnotationDefinitionResourceModel{ScopeMrn: types.StringValue(scopeMrn)}
	resp.Diagnostics.Append(flattenAnnotationDefinition(ctx, def, &data)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

// flattenAnnotationDefinition copies a definition into the model. No allowed
// values reads as null, which is how a definition that accepts any value is
// written.
func flattenAnnotationDefinition(ctx context.Context, def *AnnotationDefinitionPayload, data *AnnotationDefinitionResourceModel) diag.Diagnostics {
	data.Key = types.StringValue(def.Key)
	data.Description = types.StringValue(def.Description)
	if len(def.AllowedValues) == 0 {
		data.AllowedValues = types.ListNull(types.StringType)
		return nil
	}
	values, diags := types.ListValueFrom(ctx, types.StringType, def.AllowedValues)
	data.AllowedValues = values
	return diags
}
