// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package provider

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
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

var (
	_ resource.Resource                   = (*OwnersResource)(nil)
	_ resource.ResourceWithImportState    = (*OwnersResource)(nil)
	_ resource.ResourceWithValidateConfig = (*OwnersResource)(nil)
)

func NewOwnersResource() resource.Resource {
	return &OwnersResource{}
}

// OwnersResource manages the owners of one resource: the teams and people
// responsible for it. It is authoritative for the owners set through the API.
type OwnersResource struct {
	client *ExtendedGqlClient
}

type OwnersResourceModel struct {
	ResourceType types.String `tfsdk:"resource_type"`
	ResourceMrn  types.String `tfsdk:"resource_mrn"`
	ScopeMrn     types.String `tfsdk:"scope_mrn"`
	Teams        types.Set    `tfsdk:"teams"`
	People       types.Set    `tfsdk:"people"`
}

// ownedResourceTypes are the resource types this resource manages. A case's
// owners belong to the case's workflow, not to configuration.
var ownedResourceTypes = []string{
	string(mondoov1.OwnedResourceTypePlatform),
	string(mondoov1.OwnedResourceTypeOrganization),
	string(mondoov1.OwnedResourceTypeSpace),
	string(mondoov1.OwnedResourceTypeWorkspace),
	string(mondoov1.OwnedResourceTypeAsset),
	string(mondoov1.OwnedResourceTypeFinding),
}

const (
	// ownerSourceManual marks an owner set through the API or the console.
	ownerSourceManual = "MANUAL"
	// ownerSourceAnnotation marks an owner set by an asset's
	// mondoo.com/owners annotation. While an asset has one, the API does not
	// return the owners set through it.
	ownerSourceAnnotation = "ANNOTATION"
)

func (r *OwnersResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_owners"
}

func (r *OwnersResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: `Manages the owners of a Mondoo resource: the teams and people responsible for it.

Owners are set on an organization, a space, a workspace, an asset, a finding or the platform. A resource without owners of its own inherits those of its parents: an asset those of its space, a space those of its organization. A finding's owners apply in a scope: an asset, a space, an organization or the platform.

Being an owner grants no permission. To let a team act on a resource, bind it a role with ` + "`mondoo_iam_binding`" + `.

This resource is authoritative: it sets the full list of owners of the resource, and destroying it removes them. Owners set by an asset's ` + "`mondoo.com/owners`" + ` annotation or by an integration are not changed and are not part of the state. An integration's owner applies only while the asset has none set here. While an asset has owners from the annotation, those apply instead of the ones set here, and changes made outside Terraform to the ones set here are not detected.

Do not manage the same resource with ` + "`mondoo_owners`" + ` and ` + "`mondoo_resource_contacts`" + `: ownership replaces resource contacts, and the two can overwrite each other.

A person is named by email, and need not be a Mondoo user: Mondoo keeps a record of each person in the organization. Naming someone who is not one of the organization's people yet adds them, which needs a role on the organization or the platform; a service account with a role on a space only can name people who are already there. Unless the instance skips consent, Mondoo messages a person only at an address they verified.`,

		Attributes: map[string]schema.Attribute{
			"resource_type": schema.StringAttribute{
				MarkdownDescription: "The kind of resource: `ORGANIZATION`, `SPACE`, `WORKSPACE`, `ASSET`, `FINDING` or `PLATFORM`. Owners of the platform are platform teams, and only platform administrators set them.",
				Required:            true,
				Validators: []validator.String{
					stringvalidator.OneOf(ownedResourceTypes...),
				},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"resource_mrn": schema.StringAttribute{
				MarkdownDescription: "MRN of the resource. Required for every type except `PLATFORM`. For `FINDING`, a check, CVE, advisory, software or third-party finding MRN; software is owned across all its versions.",
				Optional:            true,
				Validators: []validator.String{
					stringvalidator.RegexMatches(regexp.MustCompile(`^//`), "must be an MRN"),
				},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"scope_mrn": schema.StringAttribute{
				MarkdownDescription: "For `FINDING` only, and required there: the asset, space, organization or platform MRN the owners apply in.",
				Optional:            true,
				Validators: []validator.String{
					stringvalidator.RegexMatches(regexp.MustCompile(`^//`), "must be an MRN"),
				},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"teams": schema.SetAttribute{
				MarkdownDescription: "MRNs of the teams that own the resource: teams of the resource's organization or of one of its spaces, or platform teams. A space team owns only its own space and what is in it.",
				Optional:            true,
				ElementType:         types.StringType,
				Validators: []validator.Set{
					setvalidator.ValueStringsAre(stringvalidator.RegexMatches(regexp.MustCompile(`^//captain\.api\.mondoo\.app/`), "must be a team MRN")),
				},
			},
			"people": schema.SetAttribute{
				MarkdownDescription: "Email addresses of the people who own the resource. Compared without case.",
				Optional:            true,
				ElementType:         types.StringType,
				Validators: []validator.Set{
					setvalidator.ValueStringsAre(stringvalidator.RegexMatches(regexp.MustCompile(`^[^@\s]+@[^@\s]+$`), "must be an email address")),
				},
			},
		},
	}
}

func (r *OwnersResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var data OwnersResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() || data.ResourceType.IsUnknown() || data.ResourceType.IsNull() {
		return
	}
	rt := data.ResourceType.ValueString()
	hasMrn := !data.ResourceMrn.IsNull()
	hasScope := !data.ScopeMrn.IsNull()

	switch {
	case rt == string(mondoov1.OwnedResourceTypePlatform) && hasMrn:
		resp.Diagnostics.AddAttributeError(path.Root("resource_mrn"), "Unexpected resource_mrn", "PLATFORM takes no resource_mrn.")
	case rt != string(mondoov1.OwnedResourceTypePlatform) && !hasMrn:
		resp.Diagnostics.AddAttributeError(path.Root("resource_mrn"), "Missing resource_mrn", fmt.Sprintf("%s needs resource_mrn.", rt))
	}
	switch {
	case rt == string(mondoov1.OwnedResourceTypeFinding) && !hasScope:
		resp.Diagnostics.AddAttributeError(path.Root("scope_mrn"), "Missing scope_mrn", "FINDING needs scope_mrn: the asset, space, organization or platform the owners apply in.")
	case rt != string(mondoov1.OwnedResourceTypeFinding) && hasScope:
		resp.Diagnostics.AddAttributeError(path.Root("scope_mrn"), "Unexpected scope_mrn", "Only FINDING takes scope_mrn.")
	}
}

func (r *OwnersResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (m OwnersResourceModel) query() ownerQuery {
	return ownerQuery{
		resourceType: mondoov1.OwnedResourceType(m.ResourceType.ValueString()),
		resourceMrn:  m.ResourceMrn.ValueString(),
		scopeMrn:     m.ScopeMrn.ValueString(),
	}
}

// ownerInputs is the configured owners as the API takes them: teams first,
// then people, each sorted so a request is the same for the same config.
func (m OwnersResourceModel) ownerInputs() []mondoov1.OwnerInput {
	out := []mondoov1.OwnerInput{}
	for _, t := range setStrings(m.Teams) {
		out = append(out, mondoov1.OwnerInput{Type: mondoov1.OwnerTypeTeam, Ref: mondoov1.NewStringPtr(mondoov1.String(t))})
	}
	for _, p := range setStrings(m.People) {
		out = append(out, mondoov1.OwnerInput{Type: mondoov1.OwnerTypePerson, Email: mondoov1.NewStringPtr(mondoov1.String(p))})
	}
	return out
}

func setStrings(s types.Set) []string {
	if s.IsNull() || s.IsUnknown() {
		return nil
	}
	out := make([]string, 0, len(s.Elements()))
	for _, v := range s.Elements() {
		if str, ok := v.(types.String); ok && !str.IsNull() && !str.IsUnknown() {
			out = append(out, str.ValueString())
		}
	}
	sort.Strings(out)
	return out
}

// apply sets the configured owners and reads them back into the model.
func (r *OwnersResource) apply(ctx context.Context, data *OwnersResourceModel) diag.Diagnostics {
	var diags diag.Diagnostics
	if err := r.client.SetOwners(ctx, data.query(), data.ownerInputs()); err != nil {
		diags.AddError("Failed to set owners", err.Error())
		return diags
	}
	owners, err := r.client.GetOwners(ctx, data.query())
	if err != nil {
		diags.AddError("Failed to read owners", err.Error())
		return diags
	}
	data.reconcile(owners)
	return diags
}

// reconcile updates teams and people from the owners the API returned.
// Configured spellings are kept: an email that differs only in case is the
// same person, and a set that is null in the config stays null while it has no
// members.
//
// Annotation owners hide the ones set through the API, so when there are any
// the model is left as it is: the API does not tell what is stored.
func (m *OwnersResourceModel) reconcile(owners []OwnerPayload) {
	var teams, people []string
	for _, o := range owners {
		if !bool(o.Direct) {
			continue
		}
		if string(o.Source) == ownerSourceAnnotation {
			return
		}
		if string(o.Source) != ownerSourceManual || o.IntegrationMrn != nil {
			continue
		}
		switch o.Type {
		case mondoov1.OwnerTypeTeam:
			teams = append(teams, string(o.Ref))
		case mondoov1.OwnerTypePerson:
			people = append(people, string(o.Ref))
		}
	}
	m.Teams = reconcileStringSet(m.Teams, teams, false)
	m.People = reconcileStringSet(m.People, people, true)
}

// reconcileStringSet returns the set the server holds, spelled as configured
// where the two agree. With foldCase, values that differ only in case agree.
func reconcileStringSet(configured types.Set, server []string, foldCase bool) types.Set {
	if len(server) == 0 && (configured.IsNull() || configured.IsUnknown()) {
		return types.SetNull(types.StringType)
	}
	key := func(s string) string {
		if foldCase {
			return strings.ToLower(s)
		}
		return s
	}
	spelled := map[string]string{}
	for _, c := range setStrings(configured) {
		spelled[key(c)] = c
	}
	seen := map[string]bool{}
	values := make([]attr.Value, 0, len(server))
	for _, s := range server {
		k := key(s)
		if seen[k] {
			continue
		}
		seen[k] = true
		if c, ok := spelled[k]; ok {
			s = c
		}
		values = append(values, types.StringValue(s))
	}
	return types.SetValueMust(types.StringType, values)
}

func (r *OwnersResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data OwnersResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(r.apply(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *OwnersResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data OwnersResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	owners, err := r.client.GetOwners(ctx, data.query())
	if isNotFoundError(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Failed to read owners", err.Error())
		return
	}
	data.reconcile(owners)
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *OwnersResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data OwnersResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(r.apply(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *OwnersResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data OwnersResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.SetOwners(ctx, data.query(), nil); err != nil && !isNotFoundError(err) {
		resp.Diagnostics.AddError("Failed to remove owners", err.Error())
	}
}

// ImportState takes "<resource_type>|<resource_mrn>", "FINDING|<finding
// MRN>|<scope MRN>", or "PLATFORM".
func (r *OwnersResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	data, err := parseOwnersImportID(req.ID)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import ID", err.Error())
		return
	}
	owners, err := r.client.GetOwners(ctx, data.query())
	if err != nil {
		resp.Diagnostics.AddError("Failed to read owners", err.Error())
		return
	}
	data.reconcile(owners)
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func parseOwnersImportID(id string) (OwnersResourceModel, error) {
	data := OwnersResourceModel{
		ResourceMrn: types.StringNull(),
		ScopeMrn:    types.StringNull(),
		Teams:       types.SetNull(types.StringType),
		People:      types.SetNull(types.StringType),
	}
	parts := strings.Split(id, "|")
	rt := parts[0]
	valid := false
	for _, t := range ownedResourceTypes {
		valid = valid || t == rt
	}
	usage := `use "<resource_type>|<resource_mrn>", "FINDING|<finding MRN>|<scope MRN>" or "PLATFORM"`
	if !valid {
		return data, fmt.Errorf("unknown resource type %q: %s", rt, usage)
	}
	data.ResourceType = types.StringValue(rt)
	switch {
	case rt == string(mondoov1.OwnedResourceTypePlatform) && len(parts) == 1:
	case rt == string(mondoov1.OwnedResourceTypeFinding) && len(parts) == 3 && parts[1] != "" && parts[2] != "":
		data.ResourceMrn = types.StringValue(parts[1])
		data.ScopeMrn = types.StringValue(parts[2])
	case rt != string(mondoov1.OwnedResourceTypePlatform) && rt != string(mondoov1.OwnedResourceTypeFinding) && len(parts) == 2 && parts[1] != "":
		data.ResourceMrn = types.StringValue(parts[1])
	default:
		return data, fmt.Errorf("invalid import ID %q: %s", id, usage)
	}
	return data, nil
}
