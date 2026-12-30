// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// integrationCredential describes how an integration resource authenticates:
// with a stored credential (credential_mrn), or with an inline secret.
//
// The API stores most inline secrets as a credential of their own. It can point
// such an integration at another credential, but not one that keeps its secret
// itself. An inline secret sent to an integration that uses a stored credential
// is written into that credential.
type integrationCredential struct {
	// resources are the accepted credentials, as mondoo_credential_<name>.
	resources []string
	// secret is the inline secret.
	secret path.Path
	// owned are the attributes that a stored credential has its own value for.
	owned []credentialOwnedAttribute
	// replaceNote says what else is lost when the integration is replaced.
	replaceNote string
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
		secret:    path.Root("token"),
		owned:     []credentialOwnedAttribute{{name: "organization", tolerated: true}},
	}
	integrationGoogleWorkspaceCredential = integrationCredential{
		resources: []string{"gcp_service_account"},
		secret:    path.Root("service_account"),
	}
	integrationAzureDevopsCredential = integrationCredential{
		resources: []string{"entra_client_secret", "entra_certificate"},
		secret:    path.Root("client_secret"),
		owned: []credentialOwnedAttribute{
			{name: "tenant_id", required: true, tolerated: true},
			{name: "service_principal_id", required: true, tolerated: true},
		},
		replaceNote: "Open cases lose the link to their Azure DevOps work items.",
	}
	integrationSlackCredential = integrationCredential{
		resources: []string{"slack"},
		secret:    path.Root("slack_token"),
	}
	integrationShodanCredential = integrationCredential{
		resources: []string{"shodan_api_key"},
		secret:    path.Root("credentials").AtName("token"),
	}
	integrationGithubCredential = integrationCredential{
		resources: []string{"github_pat"},
		secret:    path.Root("credentials").AtName("token"),
	}
	integrationGitlabCredential = integrationCredential{
		resources: []string{"gitlab_token"},
		secret:    path.Root("credentials").AtName("token"),
		owned:     []credentialOwnedAttribute{{name: "base_url"}},
	}
)

var _ resource.ConfigValidator = integrationCredential{}

// inline is the attribute that holds the inline secret: the secret itself or
// the object around it.
func (c integrationCredential) inline() string {
	name, _, _ := strings.Cut(c.secret.String(), ".")
	return name
}

// resourceNames lists the accepted credential resources for a sentence.
func (c integrationCredential) resourceNames() string {
	names := make([]string, len(c.resources))
	for i, name := range c.resources {
		names[i] = "`mondoo_credential_" + name + "`"
	}
	return strings.Join(names, " or ")
}

// attribute is the credential_mrn attribute of the integration.
func (c integrationCredential) attribute() schema.StringAttribute {
	description := fmt.Sprintf("MRN of the stored credential to authenticate with: the `mrn` of a %s. "+
		"It has to belong to the same organization or space as the integration. Set either this or `%s`.",
		c.resourceNames(), c.inline())
	if len(c.owned) > 0 {
		names := make([]string, len(c.owned))
		for i, o := range c.owned {
			names[i] = "`" + o.name + "`"
		}
		description += fmt.Sprintf(" Leave out %s, which the credential has its own value for.", strings.Join(names, " and "))
	}
	return schema.StringAttribute{
		MarkdownDescription: description,
		Optional:            true,
	}
}

// description is what the integration adds to its own description.
func (c integrationCredential) description() string {
	return fmt.Sprintf("\n\nWe recommend a stored credential (`credential_mrn`) over an inline secret (`%[1]s`): "+
		"several integrations can share it, and you can change it in one place.\n\n"+
		"Moving an existing integration from `%[1]s` to `credential_mrn` updates it in place if Mondoo already keeps the inline secret "+
		"as a stored credential, which is the case for newer integrations. Otherwise it replaces the integration. The plan shows which. "+
		"After an update in place, the credential that Mondoo made from the inline secret is still there, but unused. "+
		"To go back from `credential_mrn` to `%[1]s`, you have to recreate the integration, for example with `terraform taint`.", c.inline())
}

func (c integrationCredential) Description(ctx context.Context) string {
	return c.MarkdownDescription(ctx)
}

func (c integrationCredential) MarkdownDescription(_ context.Context) string {
	return fmt.Sprintf("Set either `credential_mrn` or `%s`.", c.inline())
}

func (c integrationCredential) ValidateResource(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	resp.Diagnostics.Append(c.validate(ctx, req.Config, false)...)
}

// credentialIsSet reports whether the API sees a value: it takes an empty
// string as none.
func credentialIsSet(v types.String) bool {
	return v.IsUnknown() || v.ValueString() != ""
}

// validate refuses what the API refuses, and values that it would ignore.
//
// Before the plan, an unknown value may still turn out to be null, and is
// skipped. In the plan it counts as set: that is a value from a resource that
// the same apply creates, and the apply would fail halfway.
func (c integrationCredential) validate(ctx context.Context, config attributeGetter, planning bool) (diags diag.Diagnostics) {
	var ref, secret types.String
	var inline attr.Value
	diags.Append(config.GetAttribute(ctx, path.Root("credential_mrn"), &ref)...)
	diags.Append(config.GetAttribute(ctx, c.secret, &secret)...)
	diags.Append(config.GetAttribute(ctx, path.Root(c.inline()), &inline)...)
	if diags.HasError() {
		return diags
	}

	if ref.IsNull() && inline.IsNull() {
		diags.AddError("Missing Credential", fmt.Sprintf("Set `credential_mrn` to the `mrn` of a %s, or set `%s`.", c.resourceNames(), c.inline()))
		return diags
	}
	if !planning && ref.IsUnknown() {
		return diags
	}

	if !credentialIsSet(ref) {
		for _, o := range c.owned {
			var value types.String
			diags.Append(config.GetAttribute(ctx, path.Root(o.name), &value)...)
			if o.required && value.IsNull() {
				diags.AddAttributeError(path.Root(o.name), "Missing Attribute", fmt.Sprintf("`%s` is required together with `%s`.", o.name, c.inline()))
			}
		}
		return diags
	}

	counts := func(v types.String) bool {
		return credentialIsSet(v) && (planning || !v.IsUnknown())
	}
	if counts(secret) || (planning && inline.IsUnknown()) {
		diags.AddAttributeError(c.secret, "Conflicting Credentials",
			fmt.Sprintf("Set either `credential_mrn` or `%s`, not both.", c.inline()))
	}
	for _, o := range c.owned {
		var value types.String
		diags.Append(config.GetAttribute(ctx, path.Root(o.name), &value)...)
		if !counts(value) {
			continue
		}
		detail := fmt.Sprintf("The credential in `credential_mrn` has its own value for `%[1]s`, and the integration uses that one. Remove `%[1]s`.", o.name)
		if !o.tolerated {
			diags.AddAttributeError(path.Root(o.name), "Conflicting Attribute", detail)
		} else if planning {
			diags.AddAttributeWarning(path.Root(o.name), "Attribute Has No Effect", detail)
		}
	}
	return diags
}

// modifyPlan plans what the API can do when the integration changes between an
// inline secret and a stored credential.
func (c integrationCredential) modifyPlan(ctx context.Context, client *ExtendedGqlClient, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	resp.Diagnostics.Append(c.validate(ctx, req.Config, true)...)

	var ref, secret types.String
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("credential_mrn"), &ref)...)
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, c.secret, &secret)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if req.State.Raw.IsNull() {
		if credentialIsSet(secret) {
			resp.Diagnostics.AddAttributeWarning(c.secret, "Stored Credential Recommended",
				fmt.Sprintf("Instead of `%s`, you can create a %s and set `credential_mrn` to its `mrn`. "+
					"Several integrations can share a stored credential, and you can change it in one place.", c.inline(), c.resourceNames()))
		}
		return
	}

	var mrn, oldRef, oldSecret types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("mrn"), &mrn)...)
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("credential_mrn"), &oldRef)...)
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, c.secret, &oldSecret)...)
	if resp.Diagnostics.HasError() {
		return
	}

	switch {
	case credentialIsSet(oldRef) && !credentialIsSet(ref):
		resp.Diagnostics.AddAttributeError(path.Root("credential_mrn"), "Can't Go Back to an Inline Secret",
			c.withReplaceNote(fmt.Sprintf("The integration uses the stored credential %s. Without `credential_mrn`, Mondoo would write `%s` into that credential. "+
				"Set `credential_mrn` again, or recreate the integration: run `terraform taint` for it, and then apply.", oldRef.ValueString(), c.inline())))

	case !credentialIsSet(oldRef) && credentialIsSet(ref):
		inUse, err := credentialInUse(ctx, client, mrn.ValueString())
		if err != nil {
			// Never replace a working integration on a guess.
			resp.Diagnostics.AddAttributeWarning(path.Root("credential_mrn"), "Unable to Check the Integration",
				fmt.Sprintf("Terraform plans to update the integration in place, but can't tell whether Mondoo allows that. "+
					"If the apply fails because the integration stores its secret directly, recreate it: run `terraform taint` for it, and then apply. Got error: %s", err))
			return
		}
		if inUse == "" {
			resp.RequiresReplace = append(resp.RequiresReplace, path.Root("credential_mrn"))
			resp.Diagnostics.AddAttributeWarning(path.Root("credential_mrn"), "Integration Will Be Replaced",
				c.withReplaceNote("The integration stores its secret directly, and Mondoo can't switch such an integration to a stored credential. "+
					"Terraform deletes it and creates a new one."))
		}

	case !credentialIsSet(ref) && credentialIsSet(secret) && !secret.Equal(oldSecret):
		// This is only a hint, so a failed lookup doesn't matter.
		if inUse, err := credentialInUse(ctx, client, mrn.ValueString()); err == nil && inUse != "" {
			resp.Diagnostics.AddAttributeWarning(c.secret, "Stored Credential Recommended",
				fmt.Sprintf("The integration uses the stored credential %s, and this change writes `%s` into it. "+
					"If that credential is managed elsewhere, for example by a %s, set `credential_mrn` instead. "+
					"Mondoo can switch this integration to `credential_mrn` in place.", inUse, c.inline(), c.resourceNames()))
		}
	}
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
