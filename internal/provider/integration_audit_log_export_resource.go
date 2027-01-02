// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/resourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	mondoov1 "go.mondoo.com/mondoo-go"
)

var _ resource.Resource = (*integrationAuditLogExportResource)(nil)
var _ resource.ResourceWithImportState = (*integrationAuditLogExportResource)(nil)
var _ resource.ResourceWithConfigValidators = (*integrationAuditLogExportResource)(nil)
var _ resource.ResourceWithModifyPlan = (*integrationAuditLogExportResource)(nil)

func NewIntegrationAuditLogExportResource() resource.Resource {
	return &integrationAuditLogExportResource{}
}

type integrationAuditLogExportResource struct {
	client *ExtendedGqlClient
}

type integrationAuditLogExportResourceModel struct {
	// scope
	OrgID    types.String `tfsdk:"org_id"`
	ScopeMrn types.String `tfsdk:"scope_mrn"`

	// integration details
	Mrn  types.String `tfsdk:"mrn"`
	Name types.String `tfsdk:"name"`

	// configuration
	Bucket            types.String `tfsdk:"bucket"`
	IncludeHistorical types.Bool   `tfsdk:"include_historical"`

	// credentials
	CredentialMrn      types.String `tfsdk:"credential_mrn"`
	ServiceAccountJSON types.String `tfsdk:"service_account_json"`
	WifAudience        types.String `tfsdk:"wif_audience"`
	WifSAEmail         types.String `tfsdk:"wif_service_account_email"`
}

func (m integrationAuditLogExportResourceModel) GetConfigurationOptions() mondoov1.ClientIntegrationConfigurationInput {
	opts := &mondoov1.AuditLogExportConfigurationOptionsInput{
		Bucket:        mondoov1.String(m.Bucket.ValueString()),
		CredentialMrn: OptionalString(m.CredentialMrn),
	}

	if !m.IncludeHistorical.IsNull() && !m.IncludeHistorical.IsUnknown() {
		opts.IncludeHistorical = mondoov1.NewBooleanPtr(mondoov1.Boolean(m.IncludeHistorical.ValueBool()))
	}

	if sa := m.ServiceAccountJSON.ValueString(); sa != "" {
		opts.ServiceAccountJson = mondoov1.NewStringPtr(mondoov1.String(sa))
	}

	if aud := m.WifAudience.ValueString(); aud != "" {
		opts.WifAudience = mondoov1.NewStringPtr(mondoov1.String(aud))
	}

	if email := m.WifSAEmail.ValueString(); email != "" {
		opts.WifServiceAccountEmail = mondoov1.NewStringPtr(mondoov1.String(email))
	}

	return mondoov1.ClientIntegrationConfigurationInput{
		AuditLogExportConfigurationOptions: opts,
	}
}

// clearUnknown sets what the plan left open: the API doesn't compute the WIF
// attributes, so they are null unless they are configured.
func (m *integrationAuditLogExportResourceModel) clearUnknown() {
	if m.WifAudience.IsUnknown() {
		m.WifAudience = types.StringNull()
	}
	if m.WifSAEmail.IsUnknown() {
		m.WifSAEmail = types.StringNull()
	}
}

func (r *integrationAuditLogExportResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_integration_audit_log_export"
}

func (r *integrationAuditLogExportResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Export Mondoo audit logs to a GCS bucket in OCSF format for ingestion by third-party SIEM systems." + integrationAuditLogExportCredential.description(),
		Attributes: map[string]schema.Attribute{
			"org_id": schema.StringAttribute{
				MarkdownDescription: "Mondoo organization identifier. Use this for org-scoped integrations. Conflicts with `scope_mrn`.",
				Optional:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
				Validators: []validator.String{
					stringvalidator.ConflictsWith(path.MatchRoot("scope_mrn")),
				},
			},
			"scope_mrn": schema.StringAttribute{
				MarkdownDescription: "Scope MRN for the integration. Use `//platform.api.mondoo.app` for platform-level exports, which can't use `credential_mrn`. Conflicts with `org_id`.",
				Optional:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
				Validators: []validator.String{
					stringvalidator.ConflictsWith(path.MatchRoot("org_id")),
				},
			},
			"mrn": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Integration identifier.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Name of the integration.",
				Required:            true,
				Validators: []validator.String{
					stringvalidator.LengthAtMost(250),
				},
			},
			"bucket": schema.StringAttribute{
				MarkdownDescription: "GCS bucket name for audit log export.",
				Required:            true,
			},
			"include_historical": schema.BoolAttribute{
				MarkdownDescription: "Whether to include historical audit logs on first export. Default false.",
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
			},
			"credential_mrn": integrationAuditLogExportCredential.attribute(),
			"service_account_json": schema.StringAttribute{
				MarkdownDescription: "GCS service account JSON credentials. Mutually exclusive with `credential_mrn` and the WIF credentials.",
				Optional:            true,
				Sensitive:           true,
			},
			"wif_audience": schema.StringAttribute{
				MarkdownDescription: "WIF audience URL for GCP workload identity federation.",
				Optional:            true,
				Computed:            true,
			},
			"wif_service_account_email": schema.StringAttribute{
				MarkdownDescription: "GCP service account email for WIF service account impersonation.",
				Optional:            true,
				Computed:            true,
			},
		},
	}
}

func (r *integrationAuditLogExportResource) ConfigValidators(_ context.Context) []resource.ConfigValidator {
	return []resource.ConfigValidator{
		integrationAuditLogExportCredential,
		resourcevalidator.RequiredTogether(
			path.MatchRoot("wif_audience"),
			path.MatchRoot("wif_service_account_email"),
		),
	}
}

func (r *integrationAuditLogExportResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	integrationAuditLogExportCredential.modifyPlan(ctx, r.client, req, resp)
}

func (r *integrationAuditLogExportResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}

	client, ok := req.ProviderData.(*ExtendedGqlClient)
	if !ok {
		resp.Diagnostics.AddError(
			"Unexpected Resource Configure Type",
			fmt.Sprintf("Expected *ExtendedGqlClient. Got: %T.", req.ProviderData),
		)
		return
	}

	r.client = client
}

func (r *integrationAuditLogExportResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data integrationAuditLogExportResourceModel

	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	data.clearUnknown()

	scopeMrn := data.ScopeMrn.ValueString()
	if scopeMrn == "" {
		if data.OrgID.ValueString() == "" {
			resp.Diagnostics.AddError("Configuration Error", "Either org_id or scope_mrn must be provided.")
			return
		}
		scopeMrn = orgPrefix + data.OrgID.ValueString()
	}
	ctx = tflog.SetField(ctx, "scope_mrn", scopeMrn)

	tflog.Debug(ctx, "Creating audit log export integration")
	integration, err := r.client.CreateIntegration(ctx,
		scopeMrn,
		data.Name.ValueString(),
		mondoov1.ClientIntegrationTypeAuditLogExport,
		data.GetConfigurationOptions(),
	)
	if err != nil {
		resp.Diagnostics.AddError("Client Error",
			fmt.Sprintf("Unable to create audit log export integration: %s", err),
		)
		return
	}

	data.Mrn = types.StringValue(string(integration.Mrn))
	data.Name = types.StringValue(string(integration.Name))

	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *integrationAuditLogExportResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data integrationAuditLogExportResourceModel

	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	integration, err := r.client.GetClientIntegration(ctx, data.Mrn.ValueString())
	if err != nil {
		if isNotFoundError(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Client Error",
			fmt.Sprintf("Unable to read audit log export integration: %s", err),
		)
		return
	}

	// Preserve write-only fields from prior state (API does not return credentials)
	priorSAJSON := data.ServiceAccountJSON

	data.Mrn = types.StringValue(integration.Mrn)
	data.Name = types.StringValue(integration.Name)

	opts := integration.ConfigurationOptions.AuditLogExportConfigurationOptions
	data.Bucket = types.StringValue(opts.Bucket)
	data.IncludeHistorical = types.BoolValue(opts.IncludeHistorical)
	data.WifAudience = types.StringPointerValue(opts.WifAudience)
	data.WifSAEmail = types.StringPointerValue(opts.WifServiceAccountEmail)
	data.ServiceAccountJSON = priorSAJSON

	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *integrationAuditLogExportResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data integrationAuditLogExportResourceModel

	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	data.clearUnknown()

	_, err := r.client.UpdateIntegration(ctx,
		data.Mrn.ValueString(),
		data.Name.ValueString(),
		mondoov1.ClientIntegrationTypeAuditLogExport,
		data.GetConfigurationOptions(),
	)
	if err != nil {
		resp.Diagnostics.AddError("Client Error",
			fmt.Sprintf("Unable to update audit log export integration: %s", err),
		)
		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *integrationAuditLogExportResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data integrationAuditLogExportResourceModel

	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	_, err := r.client.DeleteIntegration(ctx, data.Mrn.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Client Error",
			fmt.Sprintf("Unable to delete audit log export integration: %s", err),
		)
		return
	}
}

func (r *integrationAuditLogExportResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	integration, ok := r.client.ImportIntegration(ctx, req, resp)
	if !ok {
		return
	}

	opts := integration.ConfigurationOptions.AuditLogExportConfigurationOptions
	scopeMrn := integration.ScopeMRN()

	model := integrationAuditLogExportResourceModel{
		Mrn:               types.StringValue(integration.Mrn),
		Name:              types.StringValue(integration.Name),
		Bucket:            types.StringValue(opts.Bucket),
		IncludeHistorical: types.BoolValue(opts.IncludeHistorical),
		WifAudience:       types.StringPointerValue(opts.WifAudience),
		WifSAEmail:        types.StringPointerValue(opts.WifServiceAccountEmail),
	}

	if orgID, ok := strings.CutPrefix(scopeMrn, orgPrefix); ok {
		model.OrgID = types.StringValue(orgID)
	} else {
		model.ScopeMrn = types.StringValue(scopeMrn)
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}
