// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	mondoov1 "go.mondoo.com/mondoo-go"
)

var _ resource.Resource = (*credentialResource)(nil)
var _ resource.ResourceWithConfigure = (*credentialResource)(nil)
var _ resource.ResourceWithImportState = (*credentialResource)(nil)

// credentialDescription is what every credential resource adds to its own
// description.
const credentialDescription = "Integrations that accept a `credential_mrn` authenticate with the credential through its `mrn`. " +
	"The credential has to belong to the same organization or space as the integration. " +
	"Mondoo checks the credential with its vendor when you create it or change its values, and refuses it if the vendor does.\n\n" +
	"A credential that an integration uses can't be deleted. Changing `org_id` or `space_id` replaces the credential, " +
	"so that isn't possible either while an integration uses it.\n\n" +
	"To swap a credential for another one, point the integration at the new credential and remove the old one in a second apply. " +
	"Doing both in one apply fails, unless `create_before_destroy` was already applied in the `lifecycle` block of the old credential."

// credentialResource implements every mondoo_credential_* resource. The kinds
// differ only in their fields, which the spec describes.
type credentialResource struct {
	spec   credentialSpec
	client *ExtendedGqlClient
}

// credentialResources returns one resource per entry of credentialSpecs.
func credentialResources() []func() resource.Resource {
	resources := make([]func() resource.Resource, 0, len(credentialSpecs))
	for _, spec := range credentialSpecs {
		resources = append(resources, func() resource.Resource {
			return &credentialResource{spec: spec}
		})
	}
	return resources
}

// credentialValues holds the attributes of a credential resource by name.
type credentialValues map[string]types.String

func (v credentialValues) required(name string) mondoov1.String {
	return mondoov1.String(v[name].ValueString())
}

func (v credentialValues) optional(name string) *mondoov1.String {
	return OptionalString(v[name])
}

// credentialPayload is a credential as the API returns it. FieldValues has the
// fields that are set and not secret.
type credentialPayload struct {
	Mrn         string
	OwnerMrn    string
	Name        string
	Kind        mondoov1.CredentialV2Kind
	FieldValues []struct {
		Name  string
		Value string
	}
}

func (r *credentialResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_credential_" + r.spec.suffix
}

func (r *credentialResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	attributes := map[string]schema.Attribute{
		"org_id": schema.StringAttribute{
			MarkdownDescription: "Mondoo organization identifier. Set this to create the credential in the organization. Conflicts with `space_id`.",
			Optional:            true,
			PlanModifiers: []planmodifier.String{
				stringplanmodifier.RequiresReplace(),
			},
			Validators: []validator.String{
				stringvalidator.ConflictsWith(path.MatchRoot("space_id")),
			},
		},
		"space_id": schema.StringAttribute{
			MarkdownDescription: "Mondoo space identifier. If neither `space_id` nor `org_id` is set, the provider space is used.",
			Optional:            true,
			Computed:            true,
			PlanModifiers: []planmodifier.String{
				stringplanmodifier.UseStateForUnknown(),
				stringplanmodifier.RequiresReplace(),
			},
		},
		"mrn": schema.StringAttribute{
			MarkdownDescription: "Credential identifier.",
			Computed:            true,
			PlanModifiers: []planmodifier.String{
				stringplanmodifier.UseStateForUnknown(),
			},
		},
		"name": schema.StringAttribute{
			MarkdownDescription: "Name of the credential. Must be unique in its organization or space.",
			Required:            true,
			Validators: []validator.String{
				stringvalidator.LengthBetween(1, 250),
			},
		},
	}
	for _, field := range r.spec.fields {
		attributes[field.name] = schema.StringAttribute{
			MarkdownDescription: field.description,
			Required:            !field.optional,
			Optional:            field.optional,
			Sensitive:           field.secret,
			Validators:          append([]validator.String{stringvalidator.LengthAtLeast(1)}, field.validators...),
		}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: r.spec.description + " " + credentialDescription,
		Attributes:          attributes,
	}
}

func (r *credentialResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	// Prevent panic if the provider has not been configured.
	if req.ProviderData == nil {
		return
	}

	client, ok := req.ProviderData.(*ExtendedGqlClient)
	if !ok {
		resp.Diagnostics.AddError("Unexpected Resource Configure Type",
			fmt.Sprintf("Expected *ExtendedGqlClient. Got: %T. Please report this issue to the provider developers.", req.ProviderData),
		)
		return
	}
	r.client = client
}

// attributeGetter is a configuration, a plan or a state.
type attributeGetter interface {
	GetAttribute(context.Context, path.Path, any) diag.Diagnostics
}

func (r *credentialResource) values(ctx context.Context, from attributeGetter, diags *diag.Diagnostics) credentialValues {
	names := []string{"org_id", "space_id", "mrn", "name"}
	for _, field := range r.spec.fields {
		names = append(names, field.name)
	}
	values := make(credentialValues, len(names))
	for _, name := range names {
		var value types.String
		diags.Append(from.GetAttribute(ctx, path.Root(name), &value)...)
		values[name] = value
	}
	return values
}

func (r *credentialResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	plan := r.values(ctx, req.Plan, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	scopeMrn, spaceID, err := integrationScopeMrn(r.client, plan["org_id"], plan["space_id"])
	if err != nil {
		resp.Diagnostics.AddError("Invalid Configuration", err.Error())
		return
	}

	var mutation struct {
		CreateCredentialV2 struct {
			Credential struct{ Mrn string }
		} `graphql:"createCredentialV2(input: $input)"`
	}
	input := mondoov1.CreateCredentialV2Input{
		ScopeMrn: mondoov1.ID(scopeMrn),
		Name:     plan.required("name"),
		Secret:   r.spec.secretInput(plan),
	}
	if err := r.client.Mutate(ctx, &mutation, input, nil); err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to create credential. Got error: %s", err))
		return
	}
	r.client.createdCredentials.Store(mutation.CreateCredentialV2.Credential.Mrn, true)

	resp.State.Raw = req.Plan.Raw
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("mrn"), mutation.CreateCredentialV2.Credential.Mrn)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("space_id"), spaceID)...)
}

// findCredential returns the credential, or nil if it doesn't exist. It searches
// the credential's scope, because the API answers a direct read of a missing
// credential with PermissionDenied, as it does when access is missing.
func findCredential(ctx context.Context, client *ExtendedGqlClient, mrn string) (*credentialPayload, error) {
	scopeMrn, _, ok := strings.Cut(mrn, "/credentials/")
	if !ok {
		return nil, fmt.Errorf("%q is not a credential MRN", mrn)
	}

	var query struct {
		CredentialsV2 struct {
			Edges []struct{ Node credentialPayload }
		} `graphql:"credentialsV2(scopeMrn: $scopeMrn, queryTerms: $queryTerms)"`
	}
	variables := map[string]any{
		"scopeMrn":   mondoov1.ID(scopeMrn),
		"queryTerms": []mondoov1.String{mondoov1.String(mrn)},
	}
	if err := client.Query(ctx, &query, variables); err != nil {
		return nil, err
	}
	// The search also matches names, so compare the MRN.
	for _, edge := range query.CredentialsV2.Edges {
		if edge.Node.Mrn == mrn {
			return &edge.Node, nil
		}
	}
	return nil, nil
}

func (r *credentialResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	state := r.values(ctx, req.State, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	credential, err := findCredential(ctx, r.client, state["mrn"].ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to read credential. Got error: %s", err))
		return
	}
	if credential == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	// Only an import can get here with a credential of another kind.
	if credential.Kind != r.spec.kind {
		resp.Diagnostics.AddError("Wrong Credential Kind",
			fmt.Sprintf("The credential %s is of kind %s, but this resource manages kind %s.", credential.Mrn, credential.Kind, r.spec.kind))
		return
	}

	set := func(name string, value types.String) {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(name), value)...)
	}
	set("name", types.StringValue(credential.Name))
	if orgID, ok := strings.CutPrefix(credential.OwnerMrn, orgPrefix); ok {
		set("org_id", types.StringValue(orgID))
		set("space_id", types.StringNull())
	} else {
		set("org_id", types.StringNull())
		set("space_id", types.StringValue(SpaceFrom(credential.OwnerMrn).ID()))
	}

	stored := make(map[string]string, len(credential.FieldValues))
	for _, field := range credential.FieldValues {
		stored[field.Name] = field.Value
	}
	for _, field := range r.spec.fields {
		if field.secret || (field.rewritten && !state[field.name].IsNull()) {
			continue
		}
		if value, ok := stored[field.apiName()]; ok {
			set(field.name, types.StringValue(value))
		} else {
			set(field.name, types.StringNull())
		}
	}
}

func (r *credentialResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	plan := r.values(ctx, req.Plan, &resp.Diagnostics)
	state := r.values(ctx, req.State, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	mrn := mondoov1.ID(state["mrn"].ValueString())

	if !plan["name"].Equal(state["name"]) {
		var mutation struct {
			RenameCredentialV2 struct {
				Credential struct{ Mrn string }
			} `graphql:"renameCredentialV2(input: $input)"`
		}
		input := mondoov1.RenameCredentialV2Input{Mrn: mrn, Name: plan.required("name")}
		if err := r.client.Mutate(ctx, &mutation, input, nil); err != nil {
			resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to update credential. Got error: %s", err))
			return
		}
		// Keep the new name in state even if the rotation below fails.
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), plan["name"])...)
	}

	if r.fieldsChanged(plan, state) {
		var mutation struct {
			RotateCredentialV2 struct {
				Credential struct{ Mrn string }
			} `graphql:"rotateCredentialV2(input: $input)"`
		}
		// A rotation replaces all fields, so it sends the unchanged ones too.
		input := mondoov1.RotateCredentialV2Input{Mrn: mrn, Secret: r.spec.secretInput(plan)}
		if err := r.client.Mutate(ctx, &mutation, input, nil); err != nil {
			resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to update credential. Got error: %s", err))
			return
		}
	}

	resp.State.Raw = req.Plan.Raw
}

func (r *credentialResource) fieldsChanged(plan, state credentialValues) bool {
	for _, field := range r.spec.fields {
		if !plan[field.name].Equal(state[field.name]) {
			return true
		}
	}
	return false
}

func (r *credentialResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	state := r.values(ctx, req.State, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	mrn := state["mrn"].ValueString()

	var mutation struct {
		DeleteCredentialV2 struct{ DeletedMrn string } `graphql:"deleteCredentialV2(input: $input)"`
	}
	err := r.client.Mutate(ctx, &mutation, mondoov1.DeleteCredentialV2Input{Mrn: mondoov1.ID(mrn)}, nil)
	if err == nil {
		return
	}
	// The error doesn't tell whether the credential is already gone.
	if credential, findErr := findCredential(ctx, r.client, mrn); findErr == nil && credential == nil {
		return
	}
	resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to delete credential. Got error: %s", err))
}

func (r *credentialResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("mrn"), req, resp)
}
