// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	mondoov1 "go.mondoo.com/mondoo-go"
)

var _ resource.Resource = &ExportGoogleSccResource{}
var _ resource.ResourceWithConfigValidators = &ExportGoogleSccResource{}
var _ resource.ResourceWithModifyPlan = &ExportGoogleSccResource{}
var _ resource.ResourceWithImportState = &ExportGoogleSccResource{}

func NewExportGoogleSccResource() resource.Resource {
	return &ExportGoogleSccResource{}
}

type ExportGoogleSccResource struct {
	client *ExtendedGqlClient
}

type ExportGoogleSccResourceModel struct {
	ScopeMrn types.String `tfsdk:"scope_mrn"`

	Mrn        types.String `tfsdk:"mrn"`
	Name       types.String `tfsdk:"name"`
	SourceName types.String `tfsdk:"source_name"`
	WifSubject types.String `tfsdk:"wif_subject"`

	CredentialMrn types.String                    `tfsdk:"credential_mrn"`
	Credential    *exportGoogleSccCredentialModel `tfsdk:"credentials"`
}

type exportGoogleSccCredentialModel struct {
	PrivateKey types.String           `tfsdk:"private_key"`
	Wif        *gcpWifCredentialModel `tfsdk:"wif"`
}

func (m ExportGoogleSccResourceModel) GetConfigurationOptions() *mondoov1.GoogleSccExportConfigurationOptionsInput {
	opts := &mondoov1.GoogleSccExportConfigurationOptionsInput{
		SourceName:    mondoov1.String(m.SourceName.ValueString()),
		CredentialMrn: OptionalString(m.CredentialMrn),
	}

	if m.Credential != nil {
		opts.ServiceAccount = OptionalString(m.Credential.PrivateKey)
		if wif := m.Credential.Wif; wif != nil {
			opts.WifAudience = mondoov1.NewStringPtr(mondoov1.String(wif.Audience.ValueString()))
			opts.WifServiceAccountEmail = OptionalString(wif.ServiceAccountEmail)
		}
	}

	return opts
}

func (r *ExportGoogleSccResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_export_google_scc"
}

func (r *ExportGoogleSccResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Export vulnerability findings to Google Security Command Center (SCC). At organization scope the export sends the findings of every space in the organization to one SCC source, once a day. At space scope it sends that space's findings when you run it." + exportGoogleSccCredential.description(),
		Attributes: map[string]schema.Attribute{
			"scope_mrn": schema.StringAttribute{
				MarkdownDescription: "The MRN of the organization or space the export belongs to. Defaults to the provider space.",
				Optional:            true,
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
					stringplanmodifier.RequiresReplace(),
				},
			},
			"mrn": schema.StringAttribute{
				MarkdownDescription: "Mondoo resource name (MRN) of the integration.",
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Name of the export integration.",
				Required:            true,
			},
			"source_name": schema.StringAttribute{
				MarkdownDescription: "SCC source to write findings under, such as `organizations/123/sources/456`.",
				Required:            true,
			},
			"wif_subject": schema.StringAttribute{
				MarkdownDescription: "OIDC subject Mondoo presents when it requests a WIF token for this integration. Configure the workload identity pool provider to accept it.",
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"credential_mrn": exportGoogleSccCredential.attribute(),
			"credentials": schema.SingleNestedAttribute{
				MarkdownDescription: "Inline credentials for SCC. Provide either a service account `private_key` or a `wif` block for workload identity federation. Set either this or `credential_mrn`.",
				Optional:            true,
				Attributes: map[string]schema.Attribute{
					"private_key": schema.StringAttribute{
						MarkdownDescription: "Private key of the service account, in JSON format. Mutually exclusive with `credential_mrn` and `wif`.",
						Optional:            true,
						Sensitive:           true,
					},
					"wif": schema.SingleNestedAttribute{
						MarkdownDescription: "Workload identity federation configuration. Mutually exclusive with `credential_mrn` and `private_key`.",
						Optional:            true,
						Attributes: map[string]schema.Attribute{
							"audience": schema.StringAttribute{
								MarkdownDescription: "WIF audience URL for GCP workload identity federation.",
								Required:            true,
							},
							"service_account_email": schema.StringAttribute{
								MarkdownDescription: "GCP service account email to impersonate via workload identity federation. SCC requires it.",
								Required:            true,
							},
						},
					},
				},
			},
		},
	}
}

func (r *ExportGoogleSccResource) ConfigValidators(_ context.Context) []resource.ConfigValidator {
	return []resource.ConfigValidator{exportGoogleSccCredential}
}

func (r *ExportGoogleSccResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	exportGoogleSccCredential.modifyPlan(ctx, r.client, req, resp)
}

func (r *ExportGoogleSccResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *ExportGoogleSccResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data ExportGoogleSccResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	scopeMrn, err := exportScopeMrn(r.client, data.ScopeMrn)
	if err != nil {
		resp.Diagnostics.AddError("Invalid Configuration", err.Error())
		return
	}
	ctx = tflog.SetField(ctx, "scope_mrn", scopeMrn)

	integration, err := r.client.CreateScopedIntegration(ctx,
		scopeMrn,
		data.Name.ValueString(),
		mondoov1.ClientIntegrationTypeGoogleSccExport,
		mondoov1.ClientIntegrationConfigurationInput{
			GoogleSccExportConfigurationOptions: data.GetConfigurationOptions(),
		})
	if err != nil {
		resp.Diagnostics.AddError("Error creating Google SCC export integration", err.Error())
		return
	}

	data.Mrn = types.StringValue(string(integration.Mrn))
	data.Name = types.StringValue(string(integration.Name))
	data.ScopeMrn = types.StringValue(scopeMrn)

	// A WIF export cannot deliver until the pool trusts wif_subject, which is
	// only known now, so the first run is left to the daily job or to the user.
	if data.Credential == nil || data.Credential.Wif == nil {
		_, err = r.client.TriggerAction(ctx, string(integration.Mrn), mondoov1.ActionTypeRunExport)
		if err != nil {
			resp.Diagnostics.AddWarning("Client Error",
				fmt.Sprintf("Unable to trigger export for integration. Got error: %s", err))
		}
	}

	fetched, err := r.client.GetClientIntegration(ctx, string(integration.Mrn))
	if err != nil {
		resp.Diagnostics.AddWarning("Client Warning",
			fmt.Sprintf("Unable to fetch integration after create to populate computed fields. Got error: %s", err))
		data.WifSubject = types.StringNull()
	} else {
		data.WifSubject = stringOrNull(fetched.ConfigurationOptions.GoogleSccExportConfigurationOptions.WifSubject)
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *ExportGoogleSccResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data ExportGoogleSccResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	integration, err := r.client.GetClientIntegration(ctx, data.Mrn.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Error reading Google SCC export integration", err.Error())
		return
	}
	opts := integration.ConfigurationOptions.GoogleSccExportConfigurationOptions
	data.Name = types.StringValue(integration.Name)
	data.SourceName = types.StringValue(opts.SourceName)
	data.WifSubject = stringOrNull(opts.WifSubject)
	if data.Credential != nil && data.Credential.Wif != nil {
		data.Credential.Wif.Audience = types.StringValue(opts.WifAudience)
		data.Credential.Wif.ServiceAccountEmail = stringOrNull(opts.WifServiceAccountEmail)
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *ExportGoogleSccResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data ExportGoogleSccResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	_, err := r.client.UpdateIntegration(ctx,
		data.Mrn.ValueString(),
		data.Name.ValueString(),
		mondoov1.ClientIntegrationTypeGoogleSccExport,
		mondoov1.ClientIntegrationConfigurationInput{
			GoogleSccExportConfigurationOptions: data.GetConfigurationOptions(),
		})
	if err != nil {
		resp.Diagnostics.AddError("Error updating Google SCC export integration", err.Error())
		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *ExportGoogleSccResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data ExportGoogleSccResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	_, err := r.client.DeleteIntegration(ctx, data.Mrn.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Error deleting Google SCC export integration", err.Error())
		return
	}
}

func (r *ExportGoogleSccResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	integration, ok := r.client.ImportIntegration(ctx, req, resp)
	if !ok {
		return
	}

	opts := integration.ConfigurationOptions.GoogleSccExportConfigurationOptions
	model := ExportGoogleSccResourceModel{
		Mrn:        types.StringValue(integration.Mrn),
		Name:       types.StringValue(integration.Name),
		ScopeMrn:   types.StringValue(integration.ScopeMRN()),
		SourceName: types.StringValue(opts.SourceName),
		WifSubject: stringOrNull(opts.WifSubject),
	}
	if opts.WifAudience != "" {
		model.Credential = &exportGoogleSccCredentialModel{
			Wif: &gcpWifCredentialModel{
				Audience:            types.StringValue(opts.WifAudience),
				ServiceAccountEmail: stringOrNull(opts.WifServiceAccountEmail),
			},
		}
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}
