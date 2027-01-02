// Copyright Mondoo, Inc. 2024, 2027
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

var _ resource.Resource = &ExportAwsSecurityHubResource{}
var _ resource.ResourceWithImportState = &ExportAwsSecurityHubResource{}
var _ resource.ResourceWithConfigValidators = &ExportAwsSecurityHubResource{}
var _ resource.ResourceWithModifyPlan = &ExportAwsSecurityHubResource{}

func NewExportAwsSecurityHubResource() resource.Resource {
	return &ExportAwsSecurityHubResource{}
}

type ExportAwsSecurityHubResource struct {
	client *ExtendedGqlClient
}

type ExportAwsSecurityHubResourceModel struct {
	ScopeMrn types.String `tfsdk:"scope_mrn"`

	Mrn          types.String `tfsdk:"mrn"`
	Name         types.String `tfsdk:"name"`
	Region       types.String `tfsdk:"region"`
	AwsAccountID types.String `tfsdk:"aws_account_id"`
	ProductArn   types.String `tfsdk:"product_arn"`

	CredentialMrn types.String                         `tfsdk:"credential_mrn"`
	Credentials   *exportAwsSecurityHubCredentialModel `tfsdk:"credentials"`
}

type exportAwsSecurityHubCredentialModel struct {
	AccessKey types.String `tfsdk:"access_key"`
	SecretKey types.String `tfsdk:"secret_key"`
}

func (m ExportAwsSecurityHubResourceModel) GetConfigurationOptions() *mondoov1.AwsSecurityHubExportConfigurationOptionsInput {
	opts := &mondoov1.AwsSecurityHubExportConfigurationOptionsInput{
		Region:        mondoov1.String(m.Region.ValueString()),
		AwsAccountId:  mondoov1.String(m.AwsAccountID.ValueString()),
		ProductArn:    mondoov1.String(m.ProductArn.ValueString()),
		CredentialMrn: OptionalString(m.CredentialMrn),
	}
	if m.Credentials != nil {
		opts.AccessKey = OptionalString(m.Credentials.AccessKey)
		opts.SecretAccessKey = OptionalString(m.Credentials.SecretKey)
	}
	return opts
}

// exportScopeMrn returns the scope to create an export in: scope_mrn when it is
// set, else the provider space.
func exportScopeMrn(client *ExtendedGqlClient, scopeMrn types.String) (string, error) {
	if mrn := scopeMrn.ValueString(); mrn != "" {
		return mrn, nil
	}
	space, err := client.ComputeSpace(types.StringNull())
	if err != nil {
		return "", err
	}
	return space.MRN(), nil
}

func (r *ExportAwsSecurityHubResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_export_aws_security_hub"
}

func (r *ExportAwsSecurityHubResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Export vulnerability findings to AWS Security Hub. At organization scope the export sends the findings of every space in the organization to one Security Hub, once a day. At space scope it sends that space's findings when you run it." + exportAwsSecurityHubCredential.description(),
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
			"region": schema.StringAttribute{
				MarkdownDescription: "AWS region whose Security Hub receives the findings.",
				Required:            true,
			},
			"aws_account_id": schema.StringAttribute{
				MarkdownDescription: "AWS account ID the findings are imported into.",
				Required:            true,
			},
			"product_arn": schema.StringAttribute{
				MarkdownDescription: "ARN of the Mondoo product subscription in Security Hub for that account and region.",
				Required:            true,
			},
			"credential_mrn": exportAwsSecurityHubCredential.attribute(),
			"credentials": schema.SingleNestedAttribute{
				MarkdownDescription: "Inline AWS access key pair that is allowed to call `securityhub:BatchImportFindings`. Set either this or `credential_mrn`.",
				Optional:            true,
				Attributes: map[string]schema.Attribute{
					"access_key": schema.StringAttribute{
						MarkdownDescription: "AWS access key ID.",
						Required:            true,
						Sensitive:           true,
					},
					"secret_key": schema.StringAttribute{
						MarkdownDescription: "AWS secret access key.",
						Required:            true,
						Sensitive:           true,
					},
				},
			},
		},
	}
}

func (r *ExportAwsSecurityHubResource) ConfigValidators(_ context.Context) []resource.ConfigValidator {
	return []resource.ConfigValidator{exportAwsSecurityHubCredential}
}

func (r *ExportAwsSecurityHubResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	exportAwsSecurityHubCredential.modifyPlan(ctx, r.client, req, resp)
}

func (r *ExportAwsSecurityHubResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *ExportAwsSecurityHubResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data ExportAwsSecurityHubResourceModel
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
		mondoov1.ClientIntegrationTypeAwsSecurityHubExport,
		mondoov1.ClientIntegrationConfigurationInput{
			AwsSecurityHubExportConfigurationOptions: data.GetConfigurationOptions(),
		})
	if err != nil {
		resp.Diagnostics.AddError("Error creating AWS Security Hub export integration", err.Error())
		return
	}

	_, err = r.client.TriggerAction(ctx, string(integration.Mrn), mondoov1.ActionTypeRunExport)
	if err != nil {
		resp.Diagnostics.AddWarning("Client Error",
			fmt.Sprintf("Unable to trigger export for integration. Got error: %s", err))
	}

	data.Mrn = types.StringValue(string(integration.Mrn))
	data.Name = types.StringValue(string(integration.Name))
	data.ScopeMrn = types.StringValue(scopeMrn)

	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *ExportAwsSecurityHubResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data ExportAwsSecurityHubResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	integration, err := r.client.GetClientIntegration(ctx, data.Mrn.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Error reading AWS Security Hub export integration", err.Error())
		return
	}
	opts := integration.ConfigurationOptions.AwsSecurityHubExportConfigurationOptions
	data.Name = types.StringValue(integration.Name)
	data.Region = types.StringValue(opts.Region)
	data.AwsAccountID = types.StringValue(opts.AwsAccountId)
	data.ProductArn = types.StringValue(opts.ProductArn)

	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *ExportAwsSecurityHubResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data ExportAwsSecurityHubResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	_, err := r.client.UpdateIntegration(ctx,
		data.Mrn.ValueString(),
		data.Name.ValueString(),
		mondoov1.ClientIntegrationTypeAwsSecurityHubExport,
		mondoov1.ClientIntegrationConfigurationInput{
			AwsSecurityHubExportConfigurationOptions: data.GetConfigurationOptions(),
		})
	if err != nil {
		resp.Diagnostics.AddError("Error updating AWS Security Hub export integration", err.Error())
		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *ExportAwsSecurityHubResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data ExportAwsSecurityHubResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	_, err := r.client.DeleteIntegration(ctx, data.Mrn.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Error deleting AWS Security Hub export integration", err.Error())
		return
	}
}

func (r *ExportAwsSecurityHubResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	integration, ok := r.client.ImportIntegration(ctx, req, resp)
	if !ok {
		return
	}

	opts := integration.ConfigurationOptions.AwsSecurityHubExportConfigurationOptions
	model := ExportAwsSecurityHubResourceModel{
		Mrn:          types.StringValue(integration.Mrn),
		Name:         types.StringValue(integration.Name),
		ScopeMrn:     types.StringValue(integration.ScopeMRN()),
		Region:       types.StringValue(opts.Region),
		AwsAccountID: types.StringValue(opts.AwsAccountId),
		ProductArn:   types.StringValue(opts.ProductArn),
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}
