// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package provider

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// integrationCredential describes how an integration resource authenticates:
// with a stored credential (credential_mrn), or inline, with what its own
// configuration has.
//
// The API stores most inline secrets as a credential of their own. It can point
// such an integration at another credential, but not one that keeps its secret
// itself. An inline secret sent to an integration that uses a stored credential
// is written into that credential.
//
// To let another integration use stored credentials, describe it here, call
// attribute, description and modifyPlan from the resource, return the
// integrationCredential from its ConfigValidators, and add it to
// integrationCredentialCases, which every test of this file runs through.
type integrationCredential struct {
	// resources are the accepted credentials, as mondoo_credential_<name>.
	resources []string
	// inline are the ways to authenticate without a stored credential. A
	// configuration has to set one of them.
	inline []inlineCredential
	// owned are the attributes that a stored credential has its own value for.
	owned []credentialOwnedAttribute
	// sameKind is set if the API can't switch the integration to a credential of
	// another kind.
	sameKind bool
	// alwaysInPlace is set if the API can also switch an integration that keeps
	// its secret itself.
	alwaysInPlace bool
	// replaceNote says what else is lost when the integration is replaced.
	replaceNote string
}

// inlineCredential is an attribute, or an object with several of them.
type inlineCredential struct {
	path path.Path
	// secrets are the values that a stored credential can replace. An option
	// that needs no secret, such as workload identity federation, has none.
	secrets []path.Path
	// kept is set if the integration keeps the secret itself, because the API
	// doesn't store this one as a credential.
	kept bool
}

// inlineSecret is an attribute that is itself the secret.
func inlineSecret(secret path.Path) []inlineCredential {
	return []inlineCredential{{path: secret, secrets: []path.Path{secret}}}
}

// inlineObject is an object that holds the secrets.
func inlineObject(object path.Path, secrets ...string) []inlineCredential {
	option := inlineCredential{path: object}
	for _, name := range secrets {
		option.secrets = append(option.secrets, object.AtName(name))
	}
	return []inlineCredential{option}
}

type credentialOwnedAttribute struct {
	name string
	// required together with the inline secret.
	required bool
	// tolerated next to credential_mrn, with a warning, because released
	// versions of the resource accepted or even required it there.
	tolerated bool
}

var (
	integrationOktaCredential = integrationCredential{
		resources: []string{"okta_api_token"},
		inline:    inlineSecret(path.Root("token")),
		owned:     []credentialOwnedAttribute{{name: "organization", required: true, tolerated: true}},
	}
	integrationGoogleWorkspaceCredential = integrationCredential{
		resources: []string{"gcp_service_account"},
		inline:    inlineSecret(path.Root("service_account")),
	}
	integrationAzureDevopsCredential = integrationCredential{
		resources: []string{"entra_client_secret", "entra_certificate"},
		inline:    inlineSecret(path.Root("client_secret")),
		owned: []credentialOwnedAttribute{
			{name: "tenant_id", required: true, tolerated: true},
			{name: "service_principal_id", required: true, tolerated: true},
		},
		replaceNote: "Open cases lose the link to their Azure DevOps work items.",
	}
	integrationSlackCredential = integrationCredential{
		resources: []string{"slack"},
		inline:    inlineSecret(path.Root("slack_token")),
	}
	integrationShodanCredential = integrationCredential{
		resources: []string{"shodan_api_key"},
		inline:    inlineObject(path.Root("credentials"), "token"),
	}
	integrationGithubCredential = integrationCredential{
		resources: []string{"github_pat"},
		inline:    inlineObject(path.Root("credentials"), "token"),
	}
	integrationGitlabCredential = integrationCredential{
		resources: []string{"gitlab_token"},
		inline:    inlineObject(path.Root("credentials"), "token"),
		owned:     []credentialOwnedAttribute{{name: "base_url"}},
	}
	exportBigQueryCredential = integrationCredential{
		resources: []string{"gcp_service_account"},
		inline:    append(inlineSecret(path.Root("service_account_key")), inlineWif),
	}
	exportGcsBucketCredential = integrationCredential{
		resources: []string{"gcp_service_account"},
		inline:    append(inlineSecret(path.Root("credentials").AtName("private_key")), inlineWif),
	}
	exportGoogleSccCredential = integrationCredential{
		resources: []string{"gcp_service_account"},
		inline:    append(inlineSecret(path.Root("credentials").AtName("private_key")), inlineWif),
	}
	integrationAuditLogExportCredential = integrationCredential{
		resources: []string{"gcp_service_account"},
		inline:    append(inlineSecret(path.Root("service_account_json")), inlineCredential{path: path.Root("wif_audience")}),
	}
	exportS3Credential = integrationCredential{
		resources: []string{"aws"},
		inline: []inlineCredential{{path: path.Root("credentials"), secrets: []path.Path{
			path.Root("credentials").AtName("key").AtName("secret_key"),
			path.Root("credentials").AtName("key").AtName("access_key"),
		}}},
	}
	exportAwsSecurityHubCredential = integrationCredential{
		resources: []string{"aws"},
		inline:    inlineObject(path.Root("credentials"), "secret_key", "access_key"),
	}
	integrationAwsCredential = integrationCredential{
		resources: []string{"aws"},
		inline: append(inlineObject(path.Root("credentials").AtName("key"), "secret_key", "access_key"),
			inlineCredential{path: path.Root("credentials").AtName("role")}, inlineWif),
	}
	integrationGcpCredential = integrationCredential{
		resources: []string{"gcp_service_account"},
		inline:    append(inlineSecret(path.Root("credentials").AtName("private_key")), inlineWif),
	}
	integrationAzureCredential = integrationCredential{
		resources: []string{"entra_certificate", "entra_client_secret"},
		inline:    append(inlineObject(path.Root("credentials"), "pem_file"), inlineCredential{path: path.Root("use_wif")}),
		owned:     entraApp,
		sameKind:  true,
	}
	integrationMs365Credential = integrationCredential{
		resources: []string{"entra_certificate", "entra_client_secret"},
		inline:    inlineObject(path.Root("credentials"), "pem_file"),
		owned:     entraApp,
		sameKind:  true,
	}
	integrationMsIntuneCredential = integrationCredential{
		resources: []string{"entra_client_secret", "entra_certificate"},
		inline:    inlineObject(path.Root("credentials"), "client_secret"),
		owned:     entraApp,
		sameKind:  true,
	}
	integrationMsDefenderCredential = integrationCredential{
		resources: []string{"entra_certificate", "entra_client_secret"},
		inline: []inlineCredential{{
			path:    path.Root("credentials"),
			secrets: []path.Path{path.Root("credentials").AtName("pem_file")},
			kept:    true,
		}},
		owned:    entraApp,
		sameKind: true,
	}
	integrationSentinelOneCredential = integrationCredential{
		resources: []string{"sentinelone"},
		inline:    inlineObject(path.Root("credentials"), "client_secret", "certificate"),
		owned:     []credentialOwnedAttribute{{name: "host", required: true}},
	}
	integrationCrowdstrikeCredential = integrationCredential{
		resources:     []string{"crowdstrike"},
		inline:        inlineSecret(path.Root("client_secret")),
		owned:         []credentialOwnedAttribute{{name: "client_id", required: true}, {name: "cloud"}},
		alwaysInPlace: true,
	}
	integrationOciTenantCredential = integrationCredential{
		resources: []string{"oci_api_key"},
		inline:    inlineObject(path.Root("credentials"), "private_key"),
		owned: []credentialOwnedAttribute{
			{name: "tenancy", required: true}, {name: "user", required: true}, {name: "region", required: true},
		},
	}
	integrationJiraCredential = integrationCredential{
		resources:   []string{"jira", "jira_data_center_basic", "jira_data_center_pat"},
		inline:      inlineObject(path.Root("credentials"), "token"),
		owned:       []credentialOwnedAttribute{{name: "host", required: true}, {name: "email", required: true}},
		replaceNote: "Open cases lose the link to their Jira issues.",
	}
)

// inlineWif is workload identity federation, where it is one of several options
// in the credentials object.
var inlineWif = inlineCredential{path: path.Root("credentials").AtName("wif")}

// entraApp are the attributes of a Microsoft Entra ID app registration.
var entraApp = []credentialOwnedAttribute{{name: "tenant_id", required: true}, {name: "client_id", required: true}}

var _ resource.ConfigValidator = integrationCredential{}

// inlineNames lists the attributes to set for an inline credential, for a
// sentence.
func (c integrationCredential) inlineNames() string {
	return c.namesAfter(nil, "or")
}

// namesAfter is inlineNames with something else before it.
func (c integrationCredential) namesAfter(names []string, conjunction string) string {
	for _, option := range c.inline {
		root, _, _ := strings.Cut(option.path.String(), ".")
		if name := "`" + root + "`"; !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return joinNames(names, conjunction)
}

// optionNames lists the inline options that match, for a sentence.
func (c integrationCredential) optionNames(match func(inlineCredential) bool) string {
	var names []string
	for _, option := range c.inline {
		if match(option) {
			names = append(names, "`"+option.path.String()+"`")
		}
	}
	return joinNames(names, "or")
}

func joinNames(names []string, conjunction string) string {
	if len(names) < 3 {
		return strings.Join(names, " "+conjunction+" ")
	}
	last := len(names) - 1
	return strings.Join(names[:last], ", ") + " " + conjunction + " " + names[last]
}

// resourceNames lists the accepted credential resources for a sentence.
func (c integrationCredential) resourceNames() string {
	names := make([]string, len(c.resources))
	for i, name := range c.resources {
		names[i] = "`mondoo_credential_" + name + "`"
	}
	return joinNames(names, "or")
}

// attribute is the credential_mrn attribute of the integration.
func (c integrationCredential) attribute() schema.StringAttribute {
	description := fmt.Sprintf("MRN of the stored credential to authenticate with: the `mrn` of a %s. "+
		"It has to belong to exactly the same organization or space as the integration: "+
		"a credential of the organization doesn't work for an integration in one of its spaces. Set either %s.",
		c.resourceNames(), c.namesAfter([]string{"this"}, "or"))
	if len(c.owned) > 0 {
		names := make([]string, len(c.owned))
		for i, o := range c.owned {
			names[i] = "`" + o.name + "`"
		}
		description += fmt.Sprintf(" Leave out %s, which the credential has its own value for.", joinNames(names, "and"))
	}
	return schema.StringAttribute{
		MarkdownDescription: description,
		Optional:            true,
	}
}

// description is what the integration adds to its own description.
func (c integrationCredential) description() string {
	secrets := c.optionNames(func(o inlineCredential) bool { return len(o.secrets) > 0 })
	stored := c.optionNames(func(o inlineCredential) bool { return len(o.secrets) > 0 && !o.kept })
	notStored := c.optionNames(func(o inlineCredential) bool { return len(o.secrets) == 0 || o.kept })

	moving := ""
	switch {
	case c.alwaysInPlace:
		moving = fmt.Sprintf("Moving an existing integration from %s to `credential_mrn` updates it in place. ", stored)
	case stored != "":
		moving = fmt.Sprintf("Moving an existing integration from %s to `credential_mrn` updates it in place if Mondoo already keeps the inline secret "+
			"as a stored credential, which is the case for newer integrations. Otherwise it replaces the integration. The plan shows which. ", stored)
	}
	if stored != "" {
		moving += "After an update in place, the credential that Mondoo made from the inline secret is still there, but unused. "
	}
	if notStored != "" {
		moving += fmt.Sprintf("Moving from %s to `credential_mrn` always replaces the integration. ", notStored)
	}
	if c.sameKind {
		moving += fmt.Sprintf("Switching between a %s always replaces the integration. If the plan can't tell yet, because the same apply creates the credential, "+
			"that apply fails, and the next one replaces the integration. ", strings.ReplaceAll(c.resourceNames(), " or ", " and a "))
	}
	return fmt.Sprintf("\n\nWe recommend a stored credential (`credential_mrn`) over an inline secret (%s): "+
		"several integrations can share it, and you can change it in one place.\n\n"+
		"%sTo go back from `credential_mrn` to %s, you have to recreate the integration, for example with `terraform taint`.",
		secrets, moving, c.inlineNames())
}

func (c integrationCredential) Description(ctx context.Context) string {
	return c.MarkdownDescription(ctx)
}

func (c integrationCredential) MarkdownDescription(_ context.Context) string {
	return fmt.Sprintf("Set only one of %s.", c.namesAfter([]string{"`credential_mrn`"}, "and"))
}

func (c integrationCredential) ValidateResource(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	resp.Diagnostics.Append(c.validate(ctx, req.Config, false)...)
}

// credentialIsSet reports whether the API sees a value: it takes an empty
// string as none.
func credentialIsSet(v attr.Value) bool {
	if s, ok := v.(types.String); ok && !s.IsUnknown() {
		return s.ValueString() != ""
	}
	return !v.IsNull()
}

// validate refuses what the API refuses, and values that it would ignore.
//
// Before the plan, an unknown value may still turn out to be null, and is
// skipped. In the plan it counts as set: that is a value from a resource that
// the same apply creates, and the apply would fail halfway.
//
// No message points at an inline secret, or at an object that has one: Terraform
// prints the source of what a message points at, also if it is sensitive.
func (c integrationCredential) validate(ctx context.Context, config attributeGetter, planning bool) (diags diag.Diagnostics) {
	// The framework reads an attribute of an unknown object as null.
	value := func(p path.Path) (v attr.Value) {
		diags.Append(config.GetAttribute(ctx, path.Empty().AtName(p.Steps()[0].String()), &v)...)
		if !diags.HasError() && !v.IsUnknown() {
			diags.Append(config.GetAttribute(ctx, p, &v)...)
		}
		// An option that is switched off is the same as one that is left out.
		if b, ok := v.(types.Bool); ok && !b.IsUnknown() && !b.ValueBool() {
			return types.BoolNull()
		}
		return v
	}
	ref := value(path.Root("credential_mrn"))
	options := make([]attr.Value, len(c.inline))
	for i, option := range c.inline {
		options[i] = value(option.path)
	}
	owned := make([]attr.Value, len(c.owned))
	for i, o := range c.owned {
		owned[i] = value(path.Root(o.name))
	}
	if diags.HasError() {
		return diags
	}
	counts := func(v attr.Value) bool {
		return credentialIsSet(v) && (planning || !v.IsUnknown())
	}

	if !credentialIsSet(ref) && !slices.ContainsFunc(options, func(v attr.Value) bool { return !v.IsNull() }) {
		diags.AddError("Missing Credential", fmt.Sprintf("Set `credential_mrn` to the `mrn` of a %s, or set %s.", c.resourceNames(), c.inlineNames()))
		return diags
	}

	var known []path.Path
	for i, option := range c.inline {
		if counts(ref) && counts(options[i]) {
			diags.AddAttributeError(path.Root("credential_mrn"), "Conflicting Credentials", fmt.Sprintf("Set only one of %s.", c.namesAfter([]string{"`credential_mrn`"}, "and")))
			break
		}
		if credentialIsSet(options[i]) && !options[i].IsUnknown() {
			known = append(known, option.path)
		}
	}
	if !counts(ref) && len(known) > 1 {
		diags.AddAttributeError(path.Root("credential_mrn"), "Conflicting Credentials", fmt.Sprintf("Set either `%s` or `%s`, not both.", known[0], known[1]))
	}

	if counts(ref) && scopeAttribute(ctx, config, "scope_mrn").ValueString() == platformMrn {
		diags.AddAttributeError(path.Root("credential_mrn"), "No Stored Credentials at Platform Scope",
			fmt.Sprintf("A stored credential belongs to an organization or a space, so an integration of the platform can't use one. Set %s instead.", c.inlineNames()))
	}

	if !planning && ref.IsUnknown() {
		return diags
	}
	for i, o := range c.owned {
		attribute := path.Root(o.name)
		if !credentialIsSet(ref) {
			if o.required && owned[i].IsNull() {
				diags.AddAttributeError(attribute, "Missing Attribute", fmt.Sprintf("`%s` is required together with %s.", o.name, c.inlineNames()))
			}
			continue
		}
		if !counts(owned[i]) {
			continue
		}
		detail := fmt.Sprintf("The credential in `credential_mrn` has its own value for `%[1]s`, and the integration uses that one. Remove `%[1]s`.", o.name)
		if !o.tolerated {
			diags.AddAttributeError(attribute, "Conflicting Attribute", detail)
		} else if planning {
			diags.AddAttributeWarning(attribute, "Attribute Has No Effect", detail)
		}
	}
	return diags
}

// changedSecret returns the first inline secret that is set in the plan and
// differs from the state. Without a state, that is any secret.
func (c integrationCredential) changedSecret(ctx context.Context, plan attributeGetter, state attributeGetter) (changed *path.Path, diags diag.Diagnostics) {
	for _, option := range c.inline {
		for _, secret := range option.secrets {
			var planned, prior types.String
			diags.Append(plan.GetAttribute(ctx, secret, &planned)...)
			if state != nil {
				diags.Append(state.GetAttribute(ctx, secret, &prior)...)
			}
			if changed == nil && credentialIsSet(planned) && !planned.Equal(prior) {
				changed = &secret
			}
		}
	}
	return changed, diags
}

// modifyPlan plans what the API can do when the integration changes between an
// inline secret and a stored credential.
func (c integrationCredential) modifyPlan(ctx context.Context, client *ExtendedGqlClient, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	resp.Diagnostics.Append(c.validate(ctx, req.Config, true)...)

	if req.State.Raw.IsNull() {
		secret, diags := c.changedSecret(ctx, req.Plan, nil)
		resp.Diagnostics.Append(diags...)
		if secret != nil {
			resp.Diagnostics.AddAttributeWarning(path.Root("credential_mrn"), "Stored Credential Recommended",
				fmt.Sprintf("Instead of `%s`, you can create a %s and set `credential_mrn` to its `mrn`. "+
					"Several integrations can share a stored credential, and you can change it in one place.", secret, c.resourceNames()))
		}
		return
	}

	var ref, oldRef, mrn types.String
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("credential_mrn"), &ref)...)
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("credential_mrn"), &oldRef)...)
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("mrn"), &mrn)...)
	secret, diags := c.changedSecret(ctx, req.Plan, req.State)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	switch {
	case credentialIsSet(oldRef) && !credentialIsSet(ref):
		effect := "keep using it"
		if secret != nil {
			effect = fmt.Sprintf("write `%s` into it", secret)
		}
		resp.Diagnostics.AddAttributeError(path.Root("credential_mrn"), "Can't Go Back to an Inline Credential",
			c.withReplaceNote(fmt.Sprintf("The integration uses the stored credential %s. Without `credential_mrn`, Mondoo would %s. "+
				"Set `credential_mrn` again, or recreate the integration: run `terraform taint` for it, and then apply.", oldRef.ValueString(), effect)))

	case credentialIsSet(ref) && !ref.Equal(oldRef):
		reason, err := c.replaceReason(ctx, client, mrn.ValueString(), oldRef, ref)
		if err != nil {
			// Never replace a working integration on a guess.
			resp.Diagnostics.AddAttributeWarning(path.Root("credential_mrn"), "Unable to Check the Integration",
				fmt.Sprintf("Terraform plans to update the integration in place, but can't tell whether Mondoo allows that. "+
					"If the apply fails because Mondoo can't switch the integration to this credential, recreate it: run `terraform taint` for it, and then apply. Got error: %s", err))
			return
		}
		if reason == "" {
			return
		}
		if _, applying := client.createdCredentials.Load(ref.ValueString()); applying {
			// The plan was to update, and Terraform doesn't let the apply replace.
			resp.Diagnostics.AddAttributeError(path.Root("credential_mrn"), "Can't Switch the Integration in Place",
				c.withReplaceNote(reason+" Terraform couldn't tell before it created the credential. Apply again to replace the integration."))
			return
		}
		if refusal := c.refusal(ctx, client, req, ref); refusal != "" {
			resp.Diagnostics.AddAttributeError(path.Root("credential_mrn"), "Can't Replace the Integration",
				refusal+" "+reason+" Terraform would have to delete it before it creates a new one with this credential.")
			return
		}
		resp.RequiresReplace = append(resp.RequiresReplace, path.Root("credential_mrn"))
		resp.Diagnostics.AddAttributeWarning(path.Root("credential_mrn"), "Integration Will Be Replaced",
			c.withReplaceNote(reason+" Terraform deletes it and creates a new one."))

	case !credentialIsSet(ref) && secret != nil:
		// This is only a hint, so a failed lookup doesn't matter.
		if inUse, err := credentialInUse(ctx, client, mrn.ValueString()); err == nil && inUse != "" {
			inPlace := "to `credential_mrn` in place"
			if c.sameKind {
				inPlace = "in place to another credential of the same type"
			}
			resp.Diagnostics.AddAttributeWarning(path.Root("credential_mrn"), "Stored Credential Recommended",
				fmt.Sprintf("The integration uses the stored credential %s, and this change writes `%s` into it. "+
					"If that credential is managed elsewhere, for example by a %s, set `credential_mrn` instead. "+
					"Mondoo can switch this integration %s.", inUse, secret, c.resourceNames(), inPlace))
		}
	}
}

// refusal says why the API wouldn't create the integration with the credential
// ref, or returns an empty string if nothing is known to be wrong. Terraform
// deletes the old integration first, so the plan has to find out. It can't tell
// for a credential that the same apply creates.
func (c integrationCredential) refusal(ctx context.Context, client *ExtendedGqlClient, req resource.ModifyPlanRequest, ref types.String) string {
	if ref.IsUnknown() {
		return ""
	}
	mrn := ref.ValueString()
	scope := plannedScope(ctx, client, req)
	if owner, _, ok := strings.Cut(mrn, "/credentials/"); ok && scope != "" && owner != scope {
		return fmt.Sprintf("The credential %s belongs to %s, but the integration to %s. Both have to belong to exactly the same organization or space.", mrn, owner, scope)
	}
	credential, err := findCredential(ctx, client, mrn)
	if err != nil {
		return fmt.Sprintf("Unable to check the credential. Got error: %s.", err)
	}
	if credential == nil {
		return fmt.Sprintf("The credential %s doesn't exist.", mrn)
	}
	if !slices.ContainsFunc(credentialSpecs, func(spec credentialSpec) bool {
		return spec.kind == credential.Kind && slices.Contains(c.resources, spec.suffix)
	}) {
		return fmt.Sprintf("The credential %s is a %s, but the integration needs a %s.", mrn, credentialResourceName(credential.Kind), c.resourceNames())
	}
	return ""
}

// plannedScope returns the MRN of the organization or space that the integration
// is planned in, or an empty string if that isn't known yet.
func plannedScope(ctx context.Context, client *ExtendedGqlClient, req resource.ModifyPlanRequest) string {
	// What is unknown only in the plan isn't configured, and becomes the provider
	// space.
	for _, name := range []string{"scope_mrn", "org_id", "space_id"} {
		if scopeAttribute(ctx, req.Config, name).IsUnknown() {
			return ""
		}
	}
	if mrn := scopeAttribute(ctx, req.Plan, "scope_mrn").ValueString(); mrn != "" {
		return mrn
	}
	scope, _, err := integrationScopeMrn(client, scopeAttribute(ctx, req.Plan, "org_id"), scopeAttribute(ctx, req.Plan, "space_id"))
	if err != nil {
		return ""
	}
	return scope
}

// scopeAttribute returns an attribute that sets the scope of an integration.
// No integration has all of them: one that it doesn't have is null.
func scopeAttribute(ctx context.Context, from attributeGetter, name string) types.String {
	var value types.String
	if diags := from.GetAttribute(ctx, path.Root(name), &value); diags.HasError() {
		return types.StringNull()
	}
	return value
}

// replaceReason says why the API can't switch the integration to the credential
// ref, or returns an empty string if it can.
func (c integrationCredential) replaceReason(ctx context.Context, client *ExtendedGqlClient, mrn string, oldRef, ref types.String) (string, error) {
	if c.alwaysInPlace || (credentialIsSet(oldRef) && !c.sameKind) {
		return "", nil
	}
	inUse, err := credentialInUse(ctx, client, mrn)
	if err != nil {
		return "", err
	}
	if inUse == "" {
		return "The integration doesn't use a stored credential yet, and Mondoo can't switch it to one.", nil
	}
	// The kind of a credential that the same apply creates isn't known yet.
	if !c.sameKind || ref.IsUnknown() || ref.ValueString() == inUse {
		return "", nil
	}
	current, err := findCredential(ctx, client, inUse)
	if err != nil {
		return "", err
	}
	next, err := findCredential(ctx, client, ref.ValueString())
	if err != nil {
		return "", err
	}
	if current == nil || next == nil || current.Kind == next.Kind {
		return "", nil
	}
	return fmt.Sprintf("The integration authenticates with a %s, and Mondoo can't switch it to a %s.",
		credentialResourceName(current.Kind), credentialResourceName(next.Kind)), nil
}

func (c integrationCredential) withReplaceNote(detail string) string {
	if c.replaceNote == "" {
		return detail
	}
	return detail + " " + c.replaceNote
}

// credentialInUse asks the API which stored credential the integration uses.
// State can't tell, because the API doesn't report that it stored an inline
// secret as a credential.
func credentialInUse(ctx context.Context, client *ExtendedGqlClient, mrn string) (string, error) {
	if client == nil {
		return "", fmt.Errorf("the provider is not configured")
	}
	integration, err := client.GetClientIntegration(ctx, mrn)
	if err != nil {
		return "", err
	}
	return integration.CredentialMrn(), nil
}
