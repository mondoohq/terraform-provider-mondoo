// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package provider

import (
	"context"
	"fmt"
	"hash/crc32"
	"os"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
)

// Ensure provider defined types fully satisfy framework interfaces.
var (
	_ resource.Resource               = (*customPolicyResource)(nil)
	_ resource.ResourceWithModifyPlan = (*customPolicyResource)(nil)
)

func NewCustomPolicyResource() resource.Resource {
	return &customPolicyResource{}
}

// customPolicyResource defines the resource implementation.
type customPolicyResource struct {
	client *ExtendedGqlClient
}

// customPolicyResourceModel describes the resource data model.
type customPolicyResourceModel struct {
	// scope
	SpaceID types.String `tfsdk:"space_id"`

	// Provide the scope MRN if the space is not set
	ScopeMrn types.String `tfsdk:"scope_mrn"`

	// policy MRNs
	Mrns      types.List `tfsdk:"mrns"`
	Overwrite types.Bool `tfsdk:"overwrite"`

	// the content of the policy can be defined as a file path or as plain text content
	Source  types.String `tfsdk:"source"`
	Content types.String `tfsdk:"content"`

	// the crc32c hash of the content
	Crc32Checksum types.String `tfsdk:"crc32c"`
}

func (r *customPolicyResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_custom_policy"
}

func (r *customPolicyResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Custom policy resource.",
		Attributes: map[string]schema.Attribute{
			"space_id": schema.StringAttribute{
				MarkdownDescription: "Mondoo space identifier. If there is no space ID, the provider space is used.",
				Optional:            true,
			},
			"scope_mrn": schema.StringAttribute{
				MarkdownDescription: "Mondoo scope MRN. Provide this if not uploading to a space.",
				Optional:            true,
				Validators: []validator.String{
					stringvalidator.ConflictsWith(path.MatchRoot("space_id")),
				},
			},
			"mrns": schema.ListAttribute{
				MarkdownDescription: "The Mondoo Resource Name (MRN) of the created policies.",
				ElementType:         types.StringType,
				Computed:            true,
				PlanModifiers: []planmodifier.List{
					listplanmodifier.UseStateForUnknown(),
				},
			},
			"content": schema.StringAttribute{
				MarkdownDescription: "Data as string to be uploaded. Must be defined if source is not. Note: The content field is marked as sensitive. To view the raw contents of the object, please define an output.",
				Computed:            true,
				Sensitive:           true,
				Optional:            true,
				Validators: []validator.String{
					// Validate only this attribute or other_attr is configured.
					stringvalidator.ExactlyOneOf(path.Expressions{
						path.MatchRoot("source"),
					}...),
				},
			},
			"source": schema.StringAttribute{
				MarkdownDescription: "A path to the data you want to upload. Must be defined if content is not.",
				Computed:            false,
				Optional:            true,
				Validators: []validator.String{
					// Validate only this attribute or other_attr is configured.
					stringvalidator.ExactlyOneOf(path.Expressions{
						path.MatchRoot("content"),
					}...),
				},
			},
			"overwrite": schema.BoolAttribute{
				MarkdownDescription: "If set to true, existing policies are overwritten.",
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(true),
			},
			"crc32c": schema.StringAttribute{
				MarkdownDescription: "Base64 CRC32 hash of the uploaded data.",
				Computed:            true,
			},
		},
	}
}

func (r *customPolicyResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	// Prevent panic if the provider has not been configured.
	if req.ProviderData == nil {
		return
	}

	client, ok := req.ProviderData.(*ExtendedGqlClient)

	if !ok {
		resp.Diagnostics.AddError(
			"Unexpected Resource Configure Type",
			fmt.Sprintf(
				"Expected *ExtendedGqlClient. Got: %T. Please report this issue to the provider developers.",
				req.ProviderData,
			),
		)

		return
	}

	r.client = client
}

// newCrc32Checksum generates a crc32 checksum for a given content.
func newCrc32Checksum(data []byte) string {
	checksum := crc32.Checksum(data, crc32.MakeTable(crc32.Castagnoli))
	// encode as hex string
	return fmt.Sprintf("%x", checksum)
}

// sourceChanged reports whether the file at source differs from the content
// whose checksum the state recorded at the last upload. It is false when no
// source is configured.
func sourceChanged(source, uploadedChecksum types.String) (bool, error) {
	if source.IsNull() || source.IsUnknown() {
		return false, nil
	}
	data, err := os.ReadFile(source.ValueString())
	if err != nil {
		return false, err
	}
	return newCrc32Checksum(data) != uploadedChecksum.ValueString(), nil
}

func (r *customPolicyResource) getContent(data customPolicyResourceModel) ([]byte, string, error) {
	var policyBundleData []byte
	// source and content are mutually exclusive (ExactlyOneOf), so a known
	// source means the data comes from that file; content is computed then.
	if !data.Source.IsNull() && !data.Source.IsUnknown() {
		// load content from file
		content, err := os.ReadFile(data.Source.ValueString())
		if err != nil {
			return nil, "", err
		}
		policyBundleData = content
	} else {
		// use content
		policyBundleData = []byte(data.Content.ValueString())
	}

	return policyBundleData, newCrc32Checksum(policyBundleData), nil
}

func (r *customPolicyResource) getScope(data *customPolicyResourceModel) string {
	scopeMrn := "//platform.api.mondoo.app"
	if !data.ScopeMrn.IsNull() {
		scopeMrn = data.ScopeMrn.ValueString()
	} else if space, err := r.client.ComputeSpace(data.SpaceID); err == nil {
		// Compute and validate the space
		scopeMrn = space.MRN()
	}
	return scopeMrn
}

func (r *customPolicyResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data customPolicyResourceModel

	// Read Terraform plan data into the model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	scopeMrn := r.getScope(&data)
	ctx = tflog.SetField(ctx, "scope_mrn", scopeMrn)

	// Do GraphQL request to API to create the resource
	if data.Content.IsNull() && data.Source.IsNull() {
		resp.Diagnostics.AddError(
			"Either content or source needs to be set",
			"Either content or source needs to be set",
		)
		return
	}

	policyBundleData, checksum, err := r.getContent(data)
	if err != nil {
		resp.Diagnostics.AddError(
			"Unable to read content from file "+data.Source.ValueString(),
			"Unable to read content from file "+data.Source.ValueString(),
		)
		return
	}

	// call graphql api
	tflog.Debug(ctx, "Creating custom policy")
	setCustomPolicy, err := r.client.SetCustomPolicy(ctx,
		scopeMrn,
		data.Overwrite.ValueBoolPointer(),
		policyBundleData,
	)
	if err != nil {
		resp.Diagnostics.
			AddError("Client Error",
				fmt.Sprintf("Unable to store policy. Got error: %s", err),
			)
		return
	}

	// Save data into Terraform state
	data.Content = types.StringValue(string(policyBundleData))
	data.Crc32Checksum = types.StringValue(checksum)
	data.Mrns, _ = types.ListValueFrom(ctx, types.StringType, setCustomPolicy.PolicyMrns)
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)

}

func (r *customPolicyResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data customPolicyResourceModel

	// Read Terraform prior state data into the model
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	// Keep the content and checksum of the last upload. Copying the local
	// file's checksum here made a changed file look uploaded, so the plan
	// showed no change and the policy was never updated. ModifyPlan compares the
	// file with the last upload instead.

	// Save updated data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

// ModifyPlan plans an update when the file in source no longer matches the
// content of the last upload.
func (r *customPolicyResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	// Nothing to compare on create or destroy.
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}

	var plan, state customPolicyResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	changed, err := sourceChanged(plan.Source, state.Crc32Checksum)
	if err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("source"), "Unable to read content from file "+plan.Source.ValueString(), err.Error())
		return
	}
	if !changed {
		return
	}
	resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("content"), types.StringUnknown())...)
	resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("crc32c"), types.StringUnknown())...)
}

func (r *customPolicyResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data customPolicyResourceModel

	// Read Terraform plan data into the model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	scopeMrn := r.getScope(&data)
	ctx = tflog.SetField(ctx, "scope_mrn", scopeMrn)

	//  check if the local content has changed, if so, update the policy
	policyBundleData, checksum, err := r.getContent(data)
	if err != nil {
		resp.Diagnostics.AddError(
			"Unable to read content from file "+data.Source.ValueString(),
			"Unable to read content from file "+data.Source.ValueString(),
		)
		return
	}

	if data.Crc32Checksum.ValueString() != checksum {
		// update the policy

		// call graphql api
		setCustomPolicy, err := r.client.SetCustomPolicy(ctx,
			scopeMrn,
			data.Overwrite.ValueBoolPointer(),
			policyBundleData,
		)
		if err != nil {
			resp.Diagnostics.
				AddError("Client Error",
					fmt.Sprintf("Unable to store policy. Got error: %s", err),
				)
			return
		}

		data.Content = types.StringValue(string(policyBundleData))
		data.Crc32Checksum = types.StringValue(checksum)
		data.Mrns, _ = types.ListValueFrom(ctx, types.StringType, setCustomPolicy.PolicyMrns)
	}

	// Save data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *customPolicyResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data customPolicyResourceModel

	// Read Terraform prior state data into the model
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	// Do GraphQL request to API to create the resource
	policyMrns := []string{}
	data.Mrns.ElementsAs(ctx, &policyMrns, false)

	for _, policyMrn := range policyMrns {
		err := r.client.DeletePolicy(ctx, policyMrn)
		if err != nil {
			resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to delete policy. Got error: %s", err))
			return
		}
	}
}

func (r *customPolicyResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	mrn := req.ID
	spaceID := strings.Split(mrn, "/")[len(strings.Split(mrn, "/"))-3]
	if r.client.Space().ID() != "" && r.client.Space().ID() != spaceID {
		// The provider is configured to manage resources in a different space than the one the resource is
		// currently configured in, we won't allow that
		resp.Diagnostics.AddError(
			"Conflict Error",
			fmt.Sprintf(
				"Unable to import policy, the provider is configured in a different space than the resource. (%s != %s)",
				r.client.Space().ID(), spaceID),
		)
		return
	}

	policy, err := r.client.GetPolicy(ctx, mrn, SpaceFrom(spaceID).MRN())
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to get policy. Got error: %s", err))
		return
	}

	content, err := r.client.DownloadBundle(ctx, string(policy.Mrn))
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to download bundle. Got error: %s", err))
		return
	}

	mrns, _ := types.ListValueFrom(ctx, types.StringType, []string{mrn})

	model := customPolicyResourceModel{
		SpaceID:       types.StringValue(spaceID),
		Mrns:          mrns,
		Overwrite:     types.BoolValue(false),
		Source:        types.StringPointerValue(nil),
		Content:       types.StringValue(content),
		Crc32Checksum: types.StringPointerValue(nil),
	}

	checksum := newCrc32Checksum([]byte(content))

	model.Crc32Checksum = types.StringValue(checksum)

	resp.State.Set(ctx, &model)
}
