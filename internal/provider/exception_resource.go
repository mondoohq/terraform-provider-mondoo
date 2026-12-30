// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package provider

import (
	"context"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	mondoov1 "go.mondoo.com/mondoo-go"
)

var (
	_ resource.Resource               = (*exceptionResource)(nil)
	_ resource.ResourceWithModifyPlan = (*exceptionResource)(nil)
)

func NewExceptionResource() resource.Resource {
	return &exceptionResource{}
}

// parseDate parses a date string in the format "YYYY-MM-DD" and returns the year, month, and day as integers.
func parseDate(dateStr string) (int, time.Month, int, error) {
	t, err := time.Parse("2006-01-02", dateStr)
	if err != nil {
		return 0, 0, 0, err
	}
	return t.Year(), t.Month(), t.Day(), nil
}

type exceptionResource struct {
	client *ExtendedGqlClient
}

type exceptionResourceModel struct {
	ScopeMrn          types.String `tfsdk:"scope_mrn"`
	ValidUntil        types.String `tfsdk:"valid_until"`
	Justification     types.String `tfsdk:"justification"`
	Action            types.String `tfsdk:"action"`
	CheckMrns         types.List   `tfsdk:"check_mrns"`
	VulnerabilityMrns types.List   `tfsdk:"vulnerability_mrns"`
	FindingMrns       types.List   `tfsdk:"finding_mrns"`
	ExceptionId       types.String `tfsdk:"exception_id"`
}

func (r *exceptionResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_exception"
}

// exceptionOptions is what the API needs to create an exception, read from the
// plan or the configuration.
type exceptionOptions struct {
	scopeMrn        string
	checks          []string
	vulnerabilities []string
	findings        []string
	// validUntil is nil when valid_until is not set: the exception has no end
	// date, as "Indefinitely" in the Mondoo console.
	validUntil *string
}

func (r *exceptionResource) exceptionOptions(ctx context.Context, data *exceptionResourceModel) (exceptionOptions, diag.Diagnostics) {
	var diags diag.Diagnostics
	opts := exceptionOptions{
		scopeMrn:        data.ScopeMrn.ValueString(),
		checks:          []string{},
		vulnerabilities: []string{},
		findings:        []string{},
	}
	if opts.scopeMrn == "" {
		opts.scopeMrn = r.client.space.MRN()
	}

	diags.Append(data.CheckMrns.ElementsAs(ctx, &opts.checks, false)...)
	diags.Append(data.VulnerabilityMrns.ElementsAs(ctx, &opts.vulnerabilities, false)...)
	diags.Append(data.FindingMrns.ElementsAs(ctx, &opts.findings, false)...)

	validUntil, err := validUntilTimestamp(data.ValidUntil.ValueString(), time.Now())
	if err != nil {
		diags.AddAttributeError(path.Root("valid_until"), "Invalid valid_until", err.Error())
	}
	opts.validUntil = validUntil

	return opts, diags
}

// validUntilTimestamp converts valid_until (YYYY-MM-DD) into the RFC 3339
// timestamp the API expects, at the current time of day in UTC. An empty date
// returns nil: the API then stores no end date. The space's setting for
// exceptions without an end date decides whether the API accepts that.
func validUntilTimestamp(date string, now time.Time) (*string, error) {
	if date == "" {
		return nil, nil
	}
	year, month, day, err := parseDate(date)
	if err != nil {
		return nil, err
	}
	now = now.UTC()
	ts := time.Date(year, month, day, now.Hour(), now.Minute(), now.Second(), now.Nanosecond(), time.UTC).Format(time.RFC3339Nano)
	return &ts, nil
}

// spaceMrnForScope returns the MRN of the space that an exception's scope
// belongs to. The API deletes exceptions by ID within a space, so an exception
// scoped to an asset (//assets.api.mondoo.app/spaces/<id>/assets/<id>) is
// deleted in that asset's space, not with the asset MRN.
func spaceMrnForScope(scopeMrn string) (string, error) {
	rest, ok := strings.CutPrefix(scopeMrn, "//")
	if ok {
		// rest is <host>/<collection>/<id>/..., so collections start at index 1.
		segments := strings.Split(rest, "/")
		for i := 1; i+1 < len(segments); i++ {
			if segments[i] == "spaces" && segments[i+1] != "" {
				return Space(segments[i+1]).MRN(), nil
			}
		}
	}
	return "", fmt.Errorf("cannot determine the space of the exception scope %q", scopeMrn)
}

// ValidUntilActionValidator ensures the "valid_until" attribute is only set when "action" is "SNOOZE", "RISK_ACCEPTED", "WORKAROUND" or "FALSE_POSITIVE".
type ValidUntilActionValidator struct{}

// NewValidUntilActionValidator is a convenience function for creating an instance of the validator.
func NewValidUntilActionValidator() validator.String {
	return &ValidUntilActionValidator{}
}

// ValidateString performs the validation for the "valid_until" attribute.
func (v ValidUntilActionValidator) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	// Retrieve the "action" attribute value from the attribute path
	var actionAttr types.String
	err := req.Config.GetAttribute(ctx, path.Root("action"), &actionAttr)
	if err != nil || actionAttr.IsNull() {
		return // If "action" is not set or there's an error, nothing to validate
	}

	validUntilActions := []string{"RISK_ACCEPTED", "WORKAROUND", "FALSE_POSITIVE", "SNOOZE"}
	if !slices.Contains(validUntilActions, actionAttr.ValueString()) && !req.ConfigValue.IsNull() {
		resp.Diagnostics.AddAttributeError(
			req.Path,
			"'valid_until' Can Only Be Set with 'action' as 'SNOOZE', 'RISK_ACCEPTED', 'WORKAROUND' or 'FALSE_POSITIVE'",
			"To use 'valid_until', the 'action' attribute must be set to one of the above. Either remove 'valid_until' or change 'action'.",
		)
	}
}

// Description returns a plain-text description of the validator's purpose.
func (v ValidUntilActionValidator) Description(ctx context.Context) string {
	return "'valid_until' can only be set if 'action' is set to 'SNOOZE', 'RISK_ACCEPTED', 'WORKAROUND' or 'FALSE_POSITIVE'."
}

// MarkdownDescription returns a markdown-formatted description of the validator's purpose.
func (v ValidUntilActionValidator) MarkdownDescription(ctx context.Context) string {
	return "'valid_until' can only be set if 'action' is set to 'SNOOZE', 'RISK_ACCEPTED', 'WORKAROUND' or 'FALSE_POSITIVE'."
}

func (r *exceptionResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: `Set custom exceptions for a scope.`,
		Attributes: map[string]schema.Attribute{
			"scope_mrn": schema.StringAttribute{
				MarkdownDescription: "The MRN of the scope (either asset MRN or space MRN).",
				Optional:            true,
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"valid_until": schema.StringAttribute{
				MarkdownDescription: "The date when the exception is no longer valid, in the format `YYYY-MM-DD`. Leave it unset for an exception without an end date (\"Indefinitely\" in the Mondoo console); the space's settings must allow exceptions without an end date.",
				Optional:            true,
				Validators: []validator.String{
					stringvalidator.RegexMatches(regexp.MustCompile(`[1-9][0-9][0-9]{2}-([0][1-9]|[1][0-2])-([1-2][0-9]|[0][1-9]|[3][0-1])`), "Date must be in the format 'YYYY-MM-DD'"),
					NewValidUntilActionValidator(),
				},
			},
			"justification": schema.StringAttribute{
				MarkdownDescription: "Description of why the exception is required. Must be set to create or change an exception with the action `RISK_ACCEPTED`, which is the default action, or `SNOOZE`.",
				Optional:            true,
			},
			"action": schema.StringAttribute{
				MarkdownDescription: "The action to perform. Default is `RISK_ACCEPTED`. Other valid values are `WORKAROUND`, `FALSE_POSITIVE`, `ENABLE`, `DISABLE`, `OUT_OF_SCOPE` and `SNOOZE`.",
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString("RISK_ACCEPTED"),
				Validators: []validator.String{
					stringvalidator.OneOf("SNOOZE", "RISK_ACCEPTED", "FALSE_POSITIVE", "WORKAROUND", "ENABLE", "DISABLE", "OUT_OF_SCOPE"),
				},
			},
			"check_mrns": schema.ListAttribute{
				MarkdownDescription: "List of check MRNs to set exceptions for. If set, `vulnerability_mrns` and `finding_mrns` must not be set.",
				ElementType:         types.StringType,
				Optional:            true,
				Validators: []validator.List{
					listvalidator.ConflictsWith(path.Expressions{
						path.MatchRoot("vulnerability_mrns"),
						path.MatchRoot("finding_mrns"),
					}...),
					listvalidator.ExactlyOneOf(path.MatchRoot("check_mrns"), path.MatchRoot("vulnerability_mrns"), path.MatchRoot("finding_mrns")),
				},
			},
			"vulnerability_mrns": schema.ListAttribute{
				MarkdownDescription: "List of vulnerability MRNs to set exceptions for. If set, `check_mrns` and `finding_mrns` must not be set.",
				ElementType:         types.StringType,
				Optional:            true,
				Validators: []validator.List{
					listvalidator.ConflictsWith(path.Expressions{
						path.MatchRoot("check_mrns"),
						path.MatchRoot("finding_mrns"),
					}...),
					listvalidator.ExactlyOneOf(path.MatchRoot("check_mrns"), path.MatchRoot("vulnerability_mrns"), path.MatchRoot("finding_mrns")),
				},
			},
			"finding_mrns": schema.ListAttribute{
				MarkdownDescription: "List of finding MRNs to set exceptions for, such as the web and port scan findings of Attack Surface (`//fex.api.mondoo.app/findings/...`). Each finding must exist in the space. If set, `check_mrns` and `vulnerability_mrns` must not be set.",
				ElementType:         types.StringType,
				Optional:            true,
				Validators: []validator.List{
					listvalidator.ValueStringsAre(stringvalidator.RegexMatches(
						regexp.MustCompile(`^//fex\.api\.mondoo\.app/findings/.+`),
						"must be a finding MRN, //fex.api.mondoo.app/findings/<id>",
					)),
					listvalidator.ConflictsWith(path.Expressions{
						path.MatchRoot("check_mrns"),
						path.MatchRoot("vulnerability_mrns"),
					}...),
					listvalidator.ExactlyOneOf(path.MatchRoot("check_mrns"), path.MatchRoot("vulnerability_mrns"), path.MatchRoot("finding_mrns")),
				},
			},
			"exception_id": schema.StringAttribute{
				// No UseStateForUnknown: an update replaces the exception in
				// Mondoo, so the ID changes whenever the resource changes.
				MarkdownDescription: "The ID of the exception. Mondoo replaces the exception on every change, so the ID changes on update.",
				Optional:            true,
				Computed:            true,
			},
		},
	}
}

func (r *exceptionResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

// ModifyPlan rejects accepting a risk without a justification. The deprecated
// SNOOZE counts too: the API stores it as an accepted risk. An update deletes
// the exception before it creates the new one, so a refusal by the API would
// leave no exception at all. Exceptions that don't change are left alone.
func (r *exceptionResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() || req.Plan.Raw.Equal(req.State.Raw) {
		return
	}

	var action, justification types.String
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("action"), &action)...)
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("justification"), &justification)...)
	if resp.Diagnostics.HasError() || justification.IsUnknown() {
		return
	}

	acceptsRisk := action.ValueString() == "RISK_ACCEPTED" || action.ValueString() == "SNOOZE"
	if acceptsRisk && strings.TrimSpace(justification.ValueString()) == "" {
		resp.Diagnostics.AddAttributeError(
			path.Root("justification"),
			"Missing justification",
			"Accepting a risk needs a justification. Set 'justification' to the reason for the exception. 'RISK_ACCEPTED' is the default 'action', and 'SNOOZE' is stored as 'RISK_ACCEPTED'.",
		)
	}
}

func (r *exceptionResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data exceptionResourceModel

	// Read Terraform plan data into the model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)

	if data.Action.ValueString() == "SNOOZE" {
		resp.Diagnostics.AddWarning(
			"use of deprecated exception action",
			`exception action 'SNOOZE' is deprecated, please use 'RISK_ACCEPTED', 'WORKAROUND' or 'FALSE_POSITIVE'`,
		)
	}

	if resp.Diagnostics.HasError() {
		return
	}

	opts, diags := r.exceptionOptions(ctx, &data)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	// Create API call logic
	tflog.Debug(ctx, fmt.Sprintf("Creating exception for scope %s", opts.scopeMrn))
	id, err := r.client.CreateException(ctx, opts.scopeMrn, mondoov1.ExceptionMutationAction(data.Action.ValueString()), opts.checks, []string{}, []string{}, opts.vulnerabilities, opts.findings, data.Justification.ValueStringPointer(), opts.validUntil, (*bool)(mondoov1.NewBooleanPtr(false)))
	if err != nil {
		resp.Diagnostics.AddError("Failed to create exception", err.Error())
		return
	}
	data.ExceptionId = types.StringValue(id)
	data.ScopeMrn = types.StringValue(opts.scopeMrn)

	// Save data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *exceptionResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data exceptionResourceModel

	// Read Terraform prior state data into the model
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	// Read API call logic

	// Save updated data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *exceptionResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data, state exceptionResourceModel

	// The plan holds the exception to create, the prior state the one to replace.
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	opts, diags := r.exceptionOptions(ctx, &data)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	// The exception being replaced lives in the prior state's scope.
	priorScope := state.ScopeMrn.ValueString()
	if priorScope == "" {
		priorScope = opts.scopeMrn
	}

	exceptionId := state.ExceptionId.ValueString()
	if exceptionId == "" {
		tflog.Debug(ctx, "No exception ID found in state, searching for existing exception")
		finding, findingType := getFindingType(state)
		res, err := r.client.FindException(ctx, priorScope, finding, findingType)
		if err != nil {
			resp.Diagnostics.AddError("Failed to find existing exception. Please import the exception.", err.Error())
			return
		}
		tflog.Debug(ctx, fmt.Sprintf("Found exception ID: %s", res.ExceptionID))
		exceptionId = res.ExceptionID
	}

	spaceMrn, err := spaceMrnForScope(priorScope)
	if err != nil {
		resp.Diagnostics.AddError("Failed to replace existing exception", err.Error())
		return
	}
	tflog.Debug(ctx, fmt.Sprintf("Deleting exception %s in space %s", exceptionId, spaceMrn))
	err = r.client.DeleteExceptions(ctx, []string{exceptionId}, spaceMrn)
	if err != nil {
		resp.Diagnostics.AddError("Failed to disable existing exception", err.Error())
		return
	}

	if data.Action.ValueString() == "SNOOZE" {
		resp.Diagnostics.AddWarning(
			"use of deprecated exception action",
			`exception action 'SNOOZE' is deprecated, please use 'RISK_ACCEPTED', 'WORKAROUND' or 'FALSE_POSITIVE'`,
		)
	}

	// Update API call logic
	tflog.Debug(ctx, fmt.Sprintf("Creating exception for scope %s", opts.scopeMrn))
	id, err := r.client.CreateException(ctx, opts.scopeMrn, mondoov1.ExceptionMutationAction(data.Action.ValueString()), opts.checks, []string{}, []string{}, opts.vulnerabilities, opts.findings, data.Justification.ValueStringPointer(), opts.validUntil, (*bool)(mondoov1.NewBooleanPtr(false)))
	if err != nil {
		resp.Diagnostics.AddError("Failed to update exception", err.Error())
		return
	}
	data.ScopeMrn = types.StringValue(opts.scopeMrn)

	// Keep the new exception's ID, so the next change or the destroy acts on
	// the exception that exists. An exception_id set in the configuration has
	// to come back unchanged, so it stays, and the user is told the new ID.
	var configuredId types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("exception_id"), &configuredId)...)
	if configuredId.IsNull() || configuredId.IsUnknown() {
		data.ExceptionId = types.StringValue(id)
	} else if configuredId.ValueString() != id {
		resp.Diagnostics.AddWarning(
			"exception_id no longer matches the exception in Mondoo",
			fmt.Sprintf("Mondoo replaced the exception on update and gave it the ID %q. exception_id is set to %q in the configuration, so the state keeps that value. Set exception_id = %q, or remove exception_id from the configuration.", id, configuredId.ValueString(), id),
		)
	}

	// Save updated data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *exceptionResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data exceptionResourceModel

	// Read Terraform prior state data into the model
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}
	scopeMrn := data.ScopeMrn.ValueString()
	if scopeMrn == "" {
		scopeMrn = r.client.space.MRN()
	}

	exceptionId := data.ExceptionId.ValueString()
	if exceptionId == "" {
		tflog.Debug(ctx, "No exception ID found in state, searching for existing exception")
		// list the exceptions using data from the state
		finding, findingType := getFindingType(data)
		res, err := r.client.FindException(ctx, scopeMrn, finding, findingType)
		if err != nil {
			resp.Diagnostics.AddError("Failed to find existing exception. Please import the exception.", err.Error())
			return
		}
		tflog.Debug(ctx, fmt.Sprintf("Found exception ID: %s", res.ExceptionID))
		exceptionId = res.ExceptionID
	}

	spaceMrn, err := spaceMrnForScope(scopeMrn)
	if err != nil {
		resp.Diagnostics.AddError("Failed to delete exception", err.Error())
		return
	}

	// Delete API call logic
	tflog.Debug(ctx, fmt.Sprintf("Deleting exception %s in space %s", exceptionId, spaceMrn))
	err = r.client.DeleteExceptions(ctx, []string{exceptionId}, spaceMrn)
	if err != nil {
		resp.Diagnostics.AddError("Failed to delete exception", err.Error())
		return
	}
}

func getFindingType(data exceptionResourceModel) (string, mondoov1.ExceptionType) {
	if len(data.CheckMrns.Elements()) > 0 {
		var checks []string
		data.CheckMrns.ElementsAs(context.Background(), &checks, false)
		if len(checks) > 0 {
			return checks[0], mondoov1.ExceptionTypeSecurity
		}
	}
	if len(data.VulnerabilityMrns.Elements()) > 0 {
		var vulnerabilities []string
		data.VulnerabilityMrns.ElementsAs(context.Background(), &vulnerabilities, false)
		if len(vulnerabilities) > 0 {
			return vulnerabilities[0], mondoov1.ExceptionTypeCve
		}
	}
	if len(data.FindingMrns.Elements()) > 0 {
		var findings []string
		data.FindingMrns.ElementsAs(context.Background(), &findings, false)
		if len(findings) > 0 {
			return findings[0], mondoov1.ExceptionTypeFex
		}
	}
	return "", ""
}
func (r *exceptionResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	var data exceptionResourceModel

	// Read the import ID into the model
	data.ExceptionId = types.StringValue(req.ID)

	exception, ok := r.client.ImportException(ctx, req, resp, r.client.space.MRN())
	if !ok {
		resp.Diagnostics.AddError("Failed to import exception", "Please check the import ID and try again.")
		return
	}
	// set the state with the imported exception data
	data.ScopeMrn = types.StringValue(exception.ScopeMrn)
	if exception.ValidUntil != nil {
		t, _ := time.Parse(time.RFC3339, *exception.ValidUntil)
		st := t.UTC().Format(time.DateOnly) // Ensure the date is parsed correctly
		data.ValidUntil = types.StringValue(st)
	}
	if exception.Justification != nil {
		data.Justification = types.StringValue(*exception.Justification)
	}
	data.Action = types.StringValue(exception.Action)
	checkMrns := make(map[string]bool)
	vulnMrns := make(map[string]bool)
	advisoryMrns := make(map[string]bool)
	findingMrns := make(map[string]bool)
	if len(exception.Exceptions) > 0 {
		for _, mrn := range exception.Exceptions {
			// @vj: I don't understand why the items are being marshalled into both structs,
			// but they seem to be, so I'm filtering by the MRN prefix to ensure we don't double up
			if strings.HasPrefix(mrn.CheckMrns.Mrn, "//policy.api.mondoo.app/queries") {
				checkMrns[mrn.CheckMrns.Mrn] = true
			} else if strings.HasPrefix(mrn.VulnerabilityMrns.Mrn, "//vadvisor.api.mondoo.app/cves") {
				vulnMrns[mrn.VulnerabilityMrns.Mrn] = true
			} else if strings.HasPrefix(mrn.AdvisoryMrns.Mrn, "//vadvisor.api.mondoo.app/advisories") {
				advisoryMrns[mrn.AdvisoryMrns.Mrn] = true
			} else if strings.HasPrefix(mrn.FindingMrns.Mrn, "//fex.api.mondoo.app/findings/") {
				findingMrns[mrn.FindingMrns.Mrn] = true
			}
		}
	}
	if len(checkMrns) > 0 {
		l := slices.Collect(maps.Keys((checkMrns)))
		sort.Strings(l)
		data.CheckMrns = ConvertListValue(l)
	} else {
		data.CheckMrns = ConvertListValue([]string{})
	}
	if len(vulnMrns) > 0 {
		l := slices.Collect(maps.Keys((vulnMrns)))
		sort.Strings(l)
		data.VulnerabilityMrns = ConvertListValue(l)
	} else {
		data.VulnerabilityMrns = ConvertListValue([]string{})
	}

	// finding_mrns stays null unless the exception holds findings, so a
	// configuration that leaves it out matches the imported state.
	if len(findingMrns) > 0 {
		l := slices.Collect(maps.Keys(findingMrns))
		sort.Strings(l)
		data.FindingMrns = ConvertListValue(l)
	} else {
		data.FindingMrns = types.ListNull(types.StringType)
	}

	// Save data into Terraform state
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}
