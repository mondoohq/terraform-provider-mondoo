// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var _ datasource.DataSourceWithConfigure = (*annotationDefinitionsDataSource)(nil)

func NewAnnotationDefinitionsDataSource() datasource.DataSource {
	return &annotationDefinitionsDataSource{}
}

// annotationDefinitionsDataSource reads the annotation definitions in force at
// a scope, and its enforcement mode.
type annotationDefinitionsDataSource struct {
	client *ExtendedGqlClient
}

type annotationDefinitionsDataSourceModel struct {
	ScopeMrn                types.String                     `tfsdk:"scope_mrn"`
	EnforcementMode         types.String                     `tfsdk:"enforcement_mode"`
	EnforcementModeSetByMrn types.String                     `tfsdk:"enforcement_mode_set_by_mrn"`
	Definitions             []annotationDefinitionEntryModel `tfsdk:"definitions"`
}

type annotationDefinitionEntryModel struct {
	Key           types.String   `tfsdk:"key"`
	Description   types.String   `tfsdk:"description"`
	AllowedValues []types.String `tfsdk:"allowed_values"`
	Source        types.String   `tfsdk:"source"`
	DefinedAtMrn  types.String   `tfsdk:"defined_at_mrn"`
	Shadowed      types.Bool     `tfsdk:"shadowed"`
}

func (d *annotationDefinitionsDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_annotation_definitions"
}

func (d *annotationDefinitionsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The asset annotation keys in force at a scope, the values each accepts, and the enforcement mode that applies. A space uses the platform's definitions, its organization's, and the keys Mondoo writes itself (`mondoo.com/`).",
		Attributes: map[string]schema.Attribute{
			"scope_mrn": schema.StringAttribute{
				MarkdownDescription: "The scope to read: the platform MRN (`//platform.api.mondoo.app`), an organization MRN, a space MRN or a workspace MRN.",
				Required:            true,
			},
			"enforcement_mode": schema.StringAttribute{
				MarkdownDescription: "The enforcement mode that applies at the scope: `OFF`, `WARN`, `DROP` or `FAIL`. The stricter of the platform's and the organization's.",
				Computed:            true,
			},
			"enforcement_mode_set_by_mrn": schema.StringAttribute{
				MarkdownDescription: "The platform or organization MRN whose mode applies. Null when the mode is `OFF`.",
				Computed:            true,
			},
			"definitions": schema.ListNestedAttribute{
				MarkdownDescription: "The definitions, sorted by key. An organization definition hidden by a platform definition with the same key follows it, with `shadowed` set.",
				Computed:            true,
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"key": schema.StringAttribute{
							MarkdownDescription: "The annotation key.",
							Computed:            true,
						},
						"description": schema.StringAttribute{
							MarkdownDescription: "What the key is for.",
							Computed:            true,
						},
						"allowed_values": schema.ListAttribute{
							MarkdownDescription: "The values the key accepts. Empty means any value.",
							ElementType:         types.StringType,
							Computed:            true,
						},
						"source": schema.StringAttribute{
							MarkdownDescription: "Where the definition comes from: `SYSTEM` (a key Mondoo writes itself), `PLATFORM` or `ORGANIZATION`.",
							Computed:            true,
						},
						"defined_at_mrn": schema.StringAttribute{
							MarkdownDescription: "The platform or organization MRN that owns the definition. Null for a system key.",
							Computed:            true,
						},
						"shadowed": schema.BoolAttribute{
							MarkdownDescription: "True for an organization definition hidden by a platform definition with the same key. A shadowed definition is not applied.",
							Computed:            true,
						},
					},
				},
			},
		},
	}
}

func (d *annotationDefinitionsDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	client, ok := req.ProviderData.(*ExtendedGqlClient)
	if !ok {
		resp.Diagnostics.AddError(
			"Unexpected Data Source Configure Type",
			fmt.Sprintf("Expected *ExtendedGqlClient, got: %T. Please report this issue to the provider developers.", req.ProviderData),
		)
		return
	}
	d.client = client
}

func (d *annotationDefinitionsDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data annotationDefinitionsDataSourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	set, err := d.client.GetAnnotationDefinitions(ctx, data.ScopeMrn.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Failed to read annotation definitions", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, flattenAnnotationDefinitionSet(data.ScopeMrn, set))...)
}

func flattenAnnotationDefinitionSet(scopeMrn types.String, set *AnnotationDefinitionSetPayload) *annotationDefinitionsDataSourceModel {
	out := &annotationDefinitionsDataSourceModel{
		ScopeMrn:                scopeMrn,
		EnforcementMode:         types.StringValue(set.EnforcementMode),
		EnforcementModeSetByMrn: types.StringPointerValue(set.EnforcementModeSetByMrn),
		Definitions:             make([]annotationDefinitionEntryModel, 0, len(set.Definitions)),
	}
	for _, def := range set.Definitions {
		values := make([]types.String, len(def.AllowedValues))
		for i, v := range def.AllowedValues {
			values[i] = types.StringValue(v)
		}
		out.Definitions = append(out.Definitions, annotationDefinitionEntryModel{
			Key:           types.StringValue(def.Key),
			Description:   types.StringValue(def.Description),
			AllowedValues: values,
			Source:        types.StringValue(def.Source),
			DefinedAtMrn:  types.StringPointerValue(def.DefinedAtMrn),
			Shadowed:      types.BoolValue(def.Shadowed),
		})
	}
	return out
}
