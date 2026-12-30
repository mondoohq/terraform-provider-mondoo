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
	mondoov1 "go.mondoo.com/mondoo-go"
)

// Ensure provider defined types fully satisfy framework interfaces.
var _ resource.Resource = &integrationOciTenantResource{}
var _ resource.ResourceWithImportState = &integrationOciTenantResource{}
var _ resource.ResourceWithConfigValidators = &integrationOciTenantResource{}
var _ resource.ResourceWithModifyPlan = &integrationOciTenantResource{}

func NewIntegrationOciTenantResource() resource.Resource {
	return &integrationOciTenantResource{}
}

// integrationOciTenantResource defines the resource implementation.
type integrationOciTenantResource struct {
	client *ExtendedGqlClient
}

// integrationOciTenantResourceModel describes the resource data model.
type integrationOciTenantResourceModel struct {
	// scope
	OrgID   types.String `tfsdk:"org_id"`
	SpaceID types.String `tfsdk:"space_id"`

	// integration details
	Mrn     types.String `tfsdk:"mrn"`
	Name    types.String `tfsdk:"name"`
	Tenancy types.String `tfsdk:"tenancy"`
	Region  types.String `tfsdk:"region"`
	User    types.String `tfsdk:"user"`

	// credentials
	CredentialMrn types.String                   `tfsdk:"credential_mrn"`
	Credential    *integrationOciCredentialModel `tfsdk:"credentials"`
}

type integrationOciCredentialModel struct {
	Fingerprint types.String `tfsdk:"fingerprint"`
	PrivateKey  types.String `tfsdk:"private_key"`
}

func (m integrationOciTenantResourceModel) GetConfigurationOptions() *mondoov1.OciConfigurationOptionsInput {
	opts := &mondoov1.OciConfigurationOptionsInput{
		TenancyOcid:   OptionalString(m.Tenancy),
		UserOcid:      OptionalString(m.User),
		Region:        OptionalString(m.Region),
		CredentialMrn: OptionalString(m.CredentialMrn),
	}
	if m.Credential != nil {
		opts.Fingerprint = OptionalString(m.Credential.Fingerprint)
		opts.PrivateKey = OptionalString(m.Credential.PrivateKey)
	}
	return opts
}

func (r *integrationOciTenantResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_integration_oci_tenant"
}

func (r *integrationOciTenantResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		// This description is used by the documentation generator and the language server.
		MarkdownDescription: "Continuously monitor OCI tenancies and resources for misconfigurations and vulnerabilities." + " " + orgScopedIntegrationDescription + integrationOciTenantCredential.description(),

		Attributes: map[string]schema.Attribute{
			"org_id":   integrationOrgIDAttribute(),
			"space_id": integrationSpaceIDAttribute(),
			"mrn": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Integration identifier.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Name of the integration.",
				Optional:            true,
				Validators: []validator.String{
					stringvalidator.LengthAtMost(250),
				},
			},
			"tenancy": schema.StringAttribute{
				MarkdownDescription: "OCI tenancy. Required unless `credential_mrn` is set.",
				Optional:            true,
			},
			"region": schema.StringAttribute{
				MarkdownDescription: "OCI region. Required unless `credential_mrn` is set.",
				Optional:            true,
			},
			"user": schema.StringAttribute{
				MarkdownDescription: "OCI user. Required unless `credential_mrn` is set.",
				Optional:            true,
			},
			"credential_mrn": integrationOciTenantCredential.attribute(),
			"credentials": schema.SingleNestedAttribute{
				MarkdownDescription: "Inline secret. Set either this or `credential_mrn`.",
				Optional:            true,
				Attributes: map[string]schema.Attribute{
					"fingerprint": schema.StringAttribute{
						Required: true,
					},
					"private_key": schema.StringAttribute{
						Required:  true,
						Sensitive: true,
					},
				},
			},
		},
	}
}

func (r *integrationOciTenantResource) ConfigValidators(_ context.Context) []resource.ConfigValidator {
	return []resource.ConfigValidator{integrationOciTenantCredential}
}

func (r *integrationOciTenantResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	integrationOciTenantCredential.modifyPlan(ctx, r.client, req, resp)
}

func (r *integrationOciTenantResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *integrationOciTenantResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data integrationOciTenantResourceModel

	// Read Terraform plan data into the model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	// Compute and validate the scope: the organization or a space
	scopeMrn, spaceID, err := integrationScopeMrn(r.client, data.OrgID, data.SpaceID)
	if err != nil {
		resp.Diagnostics.AddError("Invalid Configuration", err.Error())
		return
	}
	ctx = tflog.SetField(ctx, "scope_mrn", scopeMrn)

	// Do GraphQL request to API to create the resource.
	tflog.Debug(ctx, "Creating integration")
	integration, err := r.client.CreateScopedIntegration(ctx,
		scopeMrn,
		data.Name.ValueString(),
		mondoov1.ClientIntegrationTypeOci,
		mondoov1.ClientIntegrationConfigurationInput{
			OciConfigurationOptions: data.GetConfigurationOptions(),
		})
	if err != nil {
		resp.Diagnostics.
			AddError("Client Error",
				fmt.Sprintf("Unable to create OCI integration. Got error: %s", err),
			)
		return
	}

	// trigger integration to gather results quickly after the first setup
	// NOTE: we ignore the error since the integration state does not depend on it
	_, err = r.client.TriggerAction(ctx, string(integration.Mrn), mondoov1.ActionTypeRunScan)
	if err != nil {
		resp.Diagnostics.
			AddWarning("Client Error",
				fmt.Sprintf("Unable to trigger integration. Got error: %s", err),
			)
		return
	}

	// Save the integration and its scope into the Terraform state.
	data.Mrn = types.StringValue(string(integration.Mrn))
	data.Name = types.StringValue(string(integration.Name))
	data.SpaceID = spaceID

	// Save data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *integrationOciTenantResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data integrationOciTenantResourceModel

	// Read Terraform prior state data into the model
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	// Write logs using the tflog package
	tflog.Trace(ctx, "read an OCI integration resource")

	// Save updated data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *integrationOciTenantResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data integrationOciTenantResourceModel

	// Read Terraform plan data into the model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	opts := mondoov1.ClientIntegrationConfigurationInput{
		OciConfigurationOptions: data.GetConfigurationOptions(),
	}

	// Do GraphQL request to API to update the resource.
	_, err := r.client.UpdateIntegration(ctx,
		data.Mrn.ValueString(),
		data.Name.ValueString(),
		mondoov1.ClientIntegrationTypeOci,
		opts,
	)
	if err != nil {
		resp.Diagnostics.
			AddError("Client Error",
				fmt.Sprintf("Unable to update OCI integration. Got error: %s", err),
			)
		return
	}

	// Save updated data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *integrationOciTenantResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data integrationOciTenantResourceModel

	// Read Terraform prior state data into the model
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	// Do GraphQL request to API to delete the resource.
	_, err := r.client.DeleteIntegration(ctx, data.Mrn.ValueString())
	if err != nil {
		resp.Diagnostics.
			AddError("Client Error",
				fmt.Sprintf("Unable to delete OCI integration. Got error: %s", err),
			)
		return
	}
}

func (r *integrationOciTenantResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	integration, ok := r.client.ImportIntegration(ctx, req, resp)
	if !ok {
		return
	}

	model := integrationOciTenantResourceModel{
		Mrn:  types.StringValue(integration.Mrn),
		Name: types.StringValue(integration.Name),
	}

	model.OrgID, model.SpaceID = integrationScope(*integration)
	resp.State.Set(ctx, &model)
}
