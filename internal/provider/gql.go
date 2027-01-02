// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package provider

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	mondoov1 "go.mondoo.com/mondoo-go"
)

const orgPrefix = "//captain.api.mondoo.app/organizations/"

// An AWS integration's MRN has its own shape, aws/{ID} in place of
// integrations/{ID}.
var validIntegrationMRN = regexp.MustCompile(`^(//integration\.api\.mondoo\.app/(spaces|organizations)/[\w-]+/(integrations|aws)/[\w-]+)$`)
var validPlatformIntegrationMRN = regexp.MustCompile(`^(//integration\.api\.mondoo\.app/integrations/[\w-]+)$`)

func IsValidIntegrationMrn(mrn string) bool {
	return validIntegrationMRN.MatchString(mrn) || validPlatformIntegrationMRN.MatchString(mrn)
}

func IsValidPlatformIntegrationMrn(mrn string) bool {
	return validPlatformIntegrationMRN.MatchString(mrn)
}

// The extended GraphQL client allows us to pass additional information to
// resources and data sources, things like the Mondoo space.
type ExtendedGqlClient struct {
	*mondoov1.Client

	// The default space configured at the provider level. If configured, all resources
	// will be managed there unless the resource itself specifies a different space.
	space Space

	// httpClient and endpoint send the GraphQL requests that queryJSON makes. They
	// carry the same credentials and endpoint as the embedded client.
	httpClient *http.Client
	endpoint   string

	// createdCredentials has the MRNs of the credentials that this client created.
	// Terraform configures a new client to apply a plan, so a resource that is
	// planned with one of them is planned again, in the middle of the apply.
	createdCredentials sync.Map
}

// Space returns the space configured into the extended GraphQL client.
func (c *ExtendedGqlClient) Space() Space {
	return c.space
}

// ComputeSpace receives an optional space ID. If it is empty, it tries to return the space
// configured into the extended client, but if both are empty, it returns an error.
func (c *ExtendedGqlClient) ComputeSpace(spaceID types.String) (Space, error) {
	if spaceID.ValueString() != "" {
		return Space(spaceID.ValueString()), nil
	}
	if c.space != "" {
		return c.space, nil
	}
	return c.space, errors.New("no space configured on either resource or provider blocks")
}

// newDataUrl generates a https://tools.ietf.org/html/rfc2397 data URL for the given content.
func newDataUrl(content []byte) string {
	return "data:application/x-yaml;base64," + base64.StdEncoding.EncodeToString(content)
}

type AnnotationPayload struct {
	Key   mondoov1.String
	Value mondoov1.String
}

type ResourceContactPayload struct {
	ContactType mondoov1.ResourceContactType `graphql:"contactType"`
	Identity    mondoov1.String              `graphql:"identity"`
	Email       mondoov1.String              `graphql:"email"`
	Name        mondoov1.String              `graphql:"name"`
}

// ResourceContactTypeLink is not in mondoo-go yet; replace with
// mondoov1.ResourceContactTypeLink after the next schema bump.
const ResourceContactTypeLink mondoov1.ResourceContactType = "LINK"

// ResourceContactInput mirrors mondoov1.ResourceContactInput plus `name`,
// which mondoo-go does not have yet.
type ResourceContactInput struct {
	Identity mondoov1.String  `json:"identity"`
	Name     *mondoov1.String `json:"name,omitempty"`
}

type SetResourceContactsInput struct {
	ResourceMrn mondoov1.String        `json:"resourceMrn"`
	Contacts    []ResourceContactInput `json:"contacts"`
}

func (c *ExtendedGqlClient) SetResourceContacts(ctx context.Context, resourceMrn string, contacts []ResourceContactInput) ([]ResourceContactPayload, error) {
	var mutation struct {
		SetResourceContacts []ResourceContactPayload `graphql:"setResourceContacts(input: $input)"`
	}

	input := SetResourceContactsInput{
		ResourceMrn: mondoov1.String(resourceMrn),
		Contacts:    contacts,
	}

	tflog.Trace(ctx, "SetResourceContacts", map[string]interface{}{
		"input": fmt.Sprintf("%+v", input),
	})

	err := c.Mutate(ctx, &mutation, input, nil)
	return mutation.SetResourceContacts, err
}

// SetOrganizationPlatformPoliciesOptOutInput is not in mondoo-go yet; replace with
// mondoov1.SetOrganizationPlatformPoliciesOptOutInput after the next schema bump.
type SetOrganizationPlatformPoliciesOptOutInput struct {
	OrganizationMrn mondoov1.String  `json:"organizationMrn"`
	OptedOut        mondoov1.Boolean `json:"optedOut"`
}

// SetOrganizationPlatformPoliciesOptOut opts an organization out of platform-level
// policies, or back in. The API allows this for platform admins only.
func (c *ExtendedGqlClient) SetOrganizationPlatformPoliciesOptOut(ctx context.Context, orgMrn string, optedOut bool) error {
	var mutation struct {
		SetOrganizationPlatformPoliciesOptOut bool `graphql:"setOrganizationPlatformPoliciesOptOut(input: $input)"`
	}
	input := SetOrganizationPlatformPoliciesOptOutInput{
		OrganizationMrn: mondoov1.String(orgMrn),
		OptedOut:        mondoov1.Boolean(optedOut),
	}

	tflog.Trace(ctx, "SetOrganizationPlatformPoliciesOptOut", map[string]interface{}{
		"input": fmt.Sprintf("%+v", input),
	})

	return c.Mutate(ctx, &mutation, input, nil)
}

// GetOrganizationPlatformPoliciesOptedOut reads whether an organization is opted
// out of platform-level policies.
func (c *ExtendedGqlClient) GetOrganizationPlatformPoliciesOptedOut(ctx context.Context, orgMrn string) (bool, error) {
	var q struct {
		Organization struct {
			Settings struct {
				PlatformPoliciesOptedOut bool `graphql:"platformPoliciesOptedOut"`
			}
		} `graphql:"organization(mrn: $mrn)"`
	}
	variables := map[string]interface{}{
		"mrn": mondoov1.String(orgMrn),
	}

	if err := c.Query(ctx, &q, variables); err != nil {
		return false, err
	}
	return q.Organization.Settings.PlatformPoliciesOptedOut, nil
}

// GetResourceContacts reads contacts for a resource by MRN using the
// standalone getResourceContacts query.
func (c *ExtendedGqlClient) GetResourceContacts(ctx context.Context, resourceMrn string) ([]ResourceContactPayload, error) {
	var q struct {
		GetResourceContacts []ResourceContactPayload `graphql:"getResourceContacts(resourceMrn: $resourceMrn)"`
	}
	variables := map[string]interface{}{
		"resourceMrn": mondoov1.String(resourceMrn),
	}

	err := c.Query(ctx, &q, variables)
	if err != nil {
		return nil, err
	}
	return q.GetResourceContacts, nil
}

type createSpacePayload struct {
	Id          mondoov1.ID
	Mrn         mondoov1.String
	Name        mondoov1.String
	Description mondoov1.String
	Settings    *MondooSpaceSettingsInput
	Annotations []AnnotationPayload `graphql:"annotations"`
}

func (c *ExtendedGqlClient) CreateSpace(ctx context.Context, input mondoov1.CreateSpaceInput) (createSpacePayload, error) {
	var createMutation struct {
		CreateSpace createSpacePayload `graphql:"createSpace(input: $input)"`
	}

	tflog.Trace(ctx, "CreateSpaceInput", map[string]interface{}{
		"input": fmt.Sprintf("%+v", input),
	})

	err := c.Mutate(ctx, &createMutation, input, nil)
	return createMutation.CreateSpace, err
}

func (c *ExtendedGqlClient) UpdateSpace(ctx context.Context, spaceID, name, description string, settings *mondoov1.SpaceSettingsInput, annotations *[]mondoov1.AnnotationInput) error {
	var updateMutation struct {
		UpdateSpace struct {
			Space struct {
				Mrn         mondoov1.String
				Name        mondoov1.String
				Description mondoov1.String
				Settings    *MondooSpaceSettingsInput
			}
		} `graphql:"updateSpace(input: $input)"`
	}
	updateInput := mondoov1.UpdateSpaceInput{
		Mrn:         mondoov1.String(spacePrefix + spaceID),
		Name:        mondoov1.String(name),
		Description: mondoov1.NewStringPtr(mondoov1.String(description)),
	}

	if settings != nil {
		updateInput.Settings = settings
	}
	if annotations != nil {
		updateInput.Annotations = annotations
	}
	tflog.Trace(ctx, "UpdateSpaceInput", map[string]interface{}{
		"input": fmt.Sprintf("%+v", updateInput),
	})
	return c.Mutate(ctx, &updateMutation, updateInput, nil)
}

func (c *ExtendedGqlClient) DeleteSpace(ctx context.Context, spaceID string) error {
	var deleteMutation struct {
		DeleteSpace mondoov1.String `graphql:"deleteSpace(spaceMrn: $spaceMrn)"`
	}
	variables := map[string]interface{}{
		"spaceMrn": mondoov1.ID(spacePrefix + spaceID),
	}

	tflog.Trace(ctx, "DeleteSpaceInput", map[string]interface{}{
		"input": fmt.Sprintf("%+v", variables),
	})

	return c.Mutate(ctx, &deleteMutation, nil, variables)
}

type spacePayload struct {
	Id           string
	Mrn          string
	Name         string
	Description  string
	Organization orgPayload
	Settings     *MondooSpaceSettingsInput
	Annotations  []AnnotationPayload `graphql:"annotations"`
}

type MondooSpaceSettingsInput struct {
	TerminatedAssetsConfiguration      *mondoov1.TerminatedAssetsConfigurationInput      `graphql:"terminatedAssetsConfiguration"`
	UnusedServiceAccountsConfiguration *mondoov1.UnusedServiceAccountsConfigurationInput `graphql:"unusedServiceAccountsConfiguration"`
	GarbageCollectAssetsConfiguration  *mondoov1.GarbageCollectAssetsConfigurationInput  `graphql:"garbageCollectAssetsConfiguration"`
	PlatformVulnerabilityConfiguration *mondoov1.PlatformVulnerabilityConfigurationInput `graphql:"platformVulnerabilityConfiguration"`
	EolAssetsConfiguration             *mondoov1.EolAssetsConfigurationInput             `graphql:"eolAssetsConfiguration"`
	CasesConfiguration                 *mondoov1.CasesConfigurationInput                 `graphql:"casesConfiguration"`
	ExceptionsConfiguration            *mondoov1.ExceptionsConfigurationInput            `graphql:"exceptionsConfiguration"`
}

type orgPayload struct {
	Id          string
	Mrn         string
	Name        string
	Description string
	Company     string
	Annotations []AnnotationPayload `graphql:"annotations"`
	SpacesCount int
	SpacesList  struct {
		TotalCount int
		Edges      []struct {
			Cursor string
			Node   struct {
				Mrn  string
				Name string
			}
		}
		PageInfo struct {
			StartCursor string
			EndCursor   string
			HasNextPage bool
		}
	} `graphql:"spacesList(after: $after)"`
}

func (o orgPayload) Spaces(ctx context.Context, c *ExtendedGqlClient) ([]string, error) {
	mrns := []string{}
	for _, node := range o.SpacesList.Edges {
		mrns = append(mrns, node.Node.Mrn)
	}

	if o.SpacesList.PageInfo.HasNextPage {
		payload, err := c.GetOrganizationWithCursor(ctx, o.Mrn, o.SpacesList.PageInfo.StartCursor)
		if err != nil {
			return mrns, err
		}
		next, err := payload.Spaces(ctx, c)
		if err != nil {
			return mrns, err
		}
		mrns = append(mrns, next...)
	}

	return mrns, nil
}

func (c *ExtendedGqlClient) GetSpace(ctx context.Context, mrn string) (spacePayload, error) {
	var q struct {
		Space spacePayload `graphql:"space(mrn: $mrn)"`
	}
	variables := map[string]interface{}{
		"mrn":   mondoov1.String(mrn),
		"after": mondoov1.String(""),
	}

	err := c.Query(ctx, &q, variables)
	if err != nil {
		return spacePayload{}, err
	}

	return q.Space, nil
}

func (c *ExtendedGqlClient) CreateOrganization(ctx context.Context, orgID *string, name string, description *string, company *string, annotations *[]mondoov1.AnnotationInput) (orgPayload, error) {
	var createMutation struct {
		CreateOrganization orgPayload `graphql:"createOrganization(input: $input)"`
	}

	createInput := mondoov1.CreateOrganizationInput{
		Name: mondoov1.String(name),
	}
	if orgID != nil {
		createInput.Id = mondoov1.NewStringPtr(mondoov1.String(*orgID))
	}

	if description != nil {
		createInput.Description = mondoov1.NewStringPtr(mondoov1.String(*description))
	}

	if company != nil {
		createInput.Company = mondoov1.NewStringPtr(mondoov1.String(*company))
	}

	if annotations != nil {
		createInput.Annotations = annotations
	}

	tflog.Trace(ctx, "CreateOrganizationInput", map[string]interface{}{
		"input": fmt.Sprintf("%+v", createInput),
	})

	err := c.Mutate(ctx, &createMutation, createInput, map[string]interface{}{
		"after": mondoov1.String(""),
	})
	return createMutation.CreateOrganization, err
}

func (c *ExtendedGqlClient) UpdateOrganization(ctx context.Context, orgMrn string, name string, description *string, company *string, annotations *[]mondoov1.AnnotationInput) error {
	var updateMutation struct {
		UpdateOrganization struct {
			Organization struct {
				Mrn         mondoov1.String
				Name        mondoov1.String
				Description mondoov1.String
				Company     mondoov1.String
			}
		} `graphql:"updateOrganization(input: $input)"`
	}

	updateInput := mondoov1.UpdateOrganizationInput{
		Mrn:  mondoov1.String(orgMrn),
		Name: mondoov1.String(name),
	}
	if description != nil {
		updateInput.Description = mondoov1.NewStringPtr(mondoov1.String(*description))
	}

	if company != nil {
		updateInput.Company = mondoov1.NewStringPtr(mondoov1.String(*company))
	}

	if annotations != nil {
		updateInput.Annotations = annotations
	}

	tflog.Trace(ctx, "UpdateOrganizationInput", map[string]interface{}{
		"input": fmt.Sprintf("%+v", updateInput),
	})

	return c.Mutate(ctx, &updateMutation, updateInput, nil)
}

func (c *ExtendedGqlClient) GetOrganization(ctx context.Context, mrn string) (orgPayload, error) {
	return c.GetOrganizationWithCursor(ctx, mrn, "")
}

func (c *ExtendedGqlClient) GetOrganizationWithCursor(ctx context.Context, mrn, cursor string) (orgPayload, error) {
	var q struct {
		Organization orgPayload `graphql:"organization(mrn: $mrn)"`
	}
	variables := map[string]interface{}{
		"mrn":   mondoov1.String(mrn),
		"after": mondoov1.String(cursor),
	}

	tflog.Trace(ctx, "GetOrganization", map[string]interface{}{
		"variables": fmt.Sprintf("%+v", variables),
	})
	err := c.Query(ctx, &q, variables)
	if err != nil {
		return orgPayload{}, err
	}

	return q.Organization, nil
}

func (c *ExtendedGqlClient) DeleteOrganization(ctx context.Context, orgMrn string) error {
	var deleteMutation struct {
		DeleteOrganization mondoov1.String `graphql:"deleteOrganization(orgMrn: $orgMrn)"`
	}
	variables := map[string]interface{}{
		"orgMrn": mondoov1.ID(orgMrn),
	}

	tflog.Trace(ctx, "DeleteOrganizationInput", map[string]interface{}{
		"input": fmt.Sprintf("%+v", variables),
	})

	return c.Mutate(ctx, &deleteMutation, nil, variables)
}

type setCustomPolicyPayload struct {
	PolicyMrns []mondoov1.String
}

func (c *ExtendedGqlClient) SetCustomPolicy(ctx context.Context, scopeMrn string, overwriteVal *bool, policyBundleData []byte) (setCustomPolicyPayload, error) {
	var overwrite *mondoov1.Boolean
	if overwriteVal != nil {
		overwrite = mondoov1.NewBooleanPtr(mondoov1.Boolean(*overwriteVal))
	}

	setCustomPolicyInput := mondoov1.SetCustomPolicyInput{
		ScopeMrn:  mondoov1.NewStringPtr(mondoov1.String(scopeMrn)),
		Overwrite: overwrite,
		Dataurl:   mondoov1.String(newDataUrl(policyBundleData)),
	}

	var setCustomPolicy struct {
		SetCustomPolicyPayload setCustomPolicyPayload `graphql:"setCustomPolicy(input: $input)"`
	}

	err := c.Mutate(ctx, &setCustomPolicy, []mondoov1.SetCustomPolicyInput{setCustomPolicyInput}, nil)
	return setCustomPolicy.SetCustomPolicyPayload, err
}

type SpaceReportInput struct {
	SpaceMrn mondoov1.String
}

type Policy struct {
	Mrn       mondoov1.String
	Name      mondoov1.String
	Assigned  mondoov1.Boolean
	Action    mondoov1.String
	Version   mondoov1.String
	IsPublic  mondoov1.Boolean
	CreatedAt mondoov1.String
	UpdatedAt mondoov1.String
	Docs      mondoov1.String
}

type PolicyNode struct {
	Policy Policy
}

type PolicyEdge struct {
	Cursor mondoov1.String
	Node   PolicyNode
}

type PolicyReportSummaries struct {
	TotalCount int
	Edges      []PolicyEdge
}

type SpaceReport struct {
	SpaceMrn              mondoov1.String
	PolicyReportSummaries PolicyReportSummaries
}

type SpaceReportPayload struct {
	SpaceReport SpaceReport
}

type ContentInput struct {
	ScopeMrn     string
	CatalogType  string
	AssignedOnly bool
}

type Node struct {
	Policy Policy `graphql:"... on Policy"`
}

type Edge struct {
	Node Node
}

type Content struct {
	TotalCount int
	Edges      []Edge
}

type ContentPayload struct {
	Content Content
}

func (c *ExtendedGqlClient) DownloadBundle(ctx context.Context, policyMrn string) (string, error) {
	var q struct {
		DownloadBundle struct {
			PolicyBundleYaml struct {
				Yaml string `graphql:"yaml"`
			} `graphql:"... on PolicyBundleYaml"`
		} `graphql:"downloadBundle(input: $input)"`
	}
	variables := map[string]interface{}{
		"input": mondoov1.DownloadBundleInput{
			Mrn: mondoov1.String(policyMrn),
		},
	}

	err := c.Query(ctx, &q, variables)
	if err != nil {
		return "", err
	}

	return q.DownloadBundle.PolicyBundleYaml.Yaml, nil
}

func (c *ExtendedGqlClient) GetPolicies(ctx context.Context, scopeMrn string, catalogType string, assignedOnly bool) (*[]Policy, error) {
	// Define the query struct according to the provided query
	var contentQuery struct {
		Content Content `graphql:"content(input: $input)"`
	}
	// Define the input variable according to the provided query
	input := mondoov1.ContentSearchInput{
		ScopeMrn:     mondoov1.String(scopeMrn),
		CatalogType:  mondoov1.CatalogType(catalogType),
		AssignedOnly: mondoov1.NewBooleanPtr(mondoov1.Boolean(assignedOnly)),
		Limit:        mondoov1.NewIntPtr(mondoov1.Int(10000)),
	}

	variables := map[string]interface{}{
		"input": input,
	}

	tflog.Trace(ctx, "GetContentInput", map[string]interface{}{
		"input": fmt.Sprintf("%+v", input),
	})

	// Execute the query
	err := c.Query(ctx, &contentQuery, variables)
	if err != nil {
		return nil, err
	}

	var policies []Policy
	for _, edges := range contentQuery.Content.Edges {
		policies = append(policies, edges.Node.Policy)
	}

	return &policies, nil
}

func (c *ExtendedGqlClient) GetPolicy(ctx context.Context, policyMrn string, spaceMrn string) (*Policy, error) {
	var q struct {
		Policy Policy `graphql:"policy(input: $input)"`
	}

	input := mondoov1.PolicyInput{
		Mrn:      mondoov1.NewStringPtr(mondoov1.String(policyMrn)),
		SpaceMrn: mondoov1.NewStringPtr(mondoov1.String(spaceMrn)),
	}

	variables := map[string]interface{}{
		"input": input,
	}

	err := c.Query(ctx, &q, variables)
	if err != nil {
		return nil, err
	}

	return &q.Policy, nil
}

// contentAssignment is how one policy or query pack is assigned in a scope,
// as the content query reports it. Action is empty when nothing assigns it.
type contentAssignment struct {
	Action        string
	AssignedScope string
}

// GetContentAssignments returns the assignment of each of the given policies or
// query packs in the scope, keyed by MRN. It reads the content query, which
// reports every assigned policy, risk factors and other built-in policies
// included; activePolicies leaves those out.
func (c *ExtendedGqlClient) GetContentAssignments(ctx context.Context, scopeMrn string, mrns []string) (map[string]contentAssignment, error) {
	res := make(map[string]contentAssignment, len(mrns))
	if len(mrns) == 0 {
		return res, nil
	}
	list := make([]mondoov1.String, 0, len(mrns))
	for _, mrn := range mrns {
		list = append(list, mondoov1.String(mrn))
	}

	var after *mondoov1.String
	for {
		var q struct {
			Content struct {
				Edges []struct {
					Node struct {
						Policy struct {
							Mrn           string
							Assigned      bool
							Action        *string
							AssignedScope *string
						} `graphql:"... on Policy"`
					}
				}
				PageInfo struct {
					EndCursor   string
					HasNextPage bool
				}
			} `graphql:"content(input: $input)"`
		}
		variables := map[string]interface{}{
			"input": mondoov1.ContentSearchInput{
				ScopeMrn:    mondoov1.String(scopeMrn),
				CatalogType: mondoov1.CatalogTypeAll,
				ContentMrns: &list,
				Limit:       mondoov1.NewIntPtr(mondoov1.Int(len(mrns))),
				After:       after,
			},
		}
		if err := c.Query(ctx, &q, variables); err != nil {
			return nil, err
		}

		for _, edge := range q.Content.Edges {
			p := edge.Node.Policy
			if p.Mrn == "" || !p.Assigned {
				continue
			}
			a := contentAssignment{}
			if p.Action != nil {
				a.Action = *p.Action
			}
			if p.AssignedScope != nil {
				a.AssignedScope = *p.AssignedScope
			}
			res[p.Mrn] = a
		}
		if !q.Content.PageInfo.HasNextPage {
			return res, nil
		}
		next := q.Content.PageInfo.EndCursor
		if next == "" || (after != nil && string(*after) == next) {
			return nil, fmt.Errorf("failed to read the assignments in %s: the API reported another page without a new cursor", scopeMrn)
		}
		after = ToPtr(mondoov1.String(next))
	}
}

// assignmentStateIn returns the state of one policy or query pack in the scope:
// "enabled" when the scope assigns it as active, "preview" when it assigns it
// in preview, and "disabled" when the scope itself does not assign it.
func assignmentStateIn(a contentAssignment, assigned bool, scopeMrn string) string {
	if !assigned || a.AssignedScope != scopeMrn {
		return "disabled"
	}
	switch a.Action {
	case "ACTIVE":
		return "enabled"
	case "IGNORE":
		return "preview"
	default:
		return "disabled"
	}
}

// readAssignmentState returns the state to store for an assignment resource:
// the configured state when every listed entry has it, otherwise the actual
// state of the first entry that differs, so the plan shows the drift.
func readAssignmentState(configured string, mrns []string, assignments map[string]contentAssignment, scopeMrn string) string {
	for _, mrn := range mrns {
		a, ok := assignments[mrn]
		if actual := assignmentStateIn(a, ok, scopeMrn); actual != configured {
			return actual
		}
	}
	return configured
}

func (c *ExtendedGqlClient) AssignPolicy(ctx context.Context, spaceMrn string, action mondoov1.PolicyAction, policyMrns []string) error {
	var list *[]mondoov1.String

	entries := []mondoov1.String{}
	for i := range policyMrns {
		entries = append(entries, mondoov1.String(policyMrns[i]))
	}

	if len(entries) > 0 {
		list = &entries
	}

	policyAssignmentInput := mondoov1.PolicyAssignmentInput{
		AssetMrn:   mondoov1.String(spaceMrn),
		PolicyMrns: list,
		Action:     &action,
	}

	var policyAssignment struct {
		AssignPolicy bool `graphql:"assignPolicy(input: $input)"`
	}

	return c.Mutate(ctx, &policyAssignment, policyAssignmentInput, nil)
}

func (c *ExtendedGqlClient) UnassignPolicy(ctx context.Context, spaceMrn string, policyMrns []string) error {
	var list *[]mondoov1.String

	entries := []mondoov1.String{}
	for i := range policyMrns {
		entries = append(entries, mondoov1.String(policyMrns[i]))
	}

	if len(entries) > 0 {
		list = &entries
	}

	policyAssignmentInput := mondoov1.PolicyAssignmentInput{
		AssetMrn:   mondoov1.String(spaceMrn),
		PolicyMrns: list,
	}

	var policyAssignment struct {
		AssignPolicy bool `graphql:"unassignPolicy(input: $input)"`
	}

	return c.Mutate(ctx, &policyAssignment, policyAssignmentInput, nil)
}

type SetCustomPolicyPayload struct {
	QueryPackMrns []mondoov1.String
}

func (c *ExtendedGqlClient) SetCustomQueryPack(ctx context.Context, scopeMrn string, overwriteVal *bool, policyBundleData []byte) (SetCustomPolicyPayload, error) {
	var overwrite *mondoov1.Boolean
	if overwriteVal != nil {
		overwrite = mondoov1.NewBooleanPtr(mondoov1.Boolean(*overwriteVal))
	}

	setCustomPolicyInput := mondoov1.SetCustomQueryPackInput{
		SpaceMrn:  mondoov1.String(scopeMrn),
		Overwrite: overwrite,
		Dataurl:   mondoov1.String(newDataUrl(policyBundleData)),
	}

	var setCustomQueryPackPayload struct {
		SetCustomPolicyPayload SetCustomPolicyPayload `graphql:"setCustomQueryPack(input: $input)"`
	}

	err := c.Mutate(ctx, &setCustomQueryPackPayload, []mondoov1.SetCustomQueryPackInput{setCustomPolicyInput}, nil)
	return setCustomQueryPackPayload.SetCustomPolicyPayload, err
}

func (c *ExtendedGqlClient) DeletePolicy(ctx context.Context, policyMrn string) error {
	deleteCustomPolicyInput := mondoov1.DeleteCustomPolicyInput{
		PolicyMrn: mondoov1.String(policyMrn),
	}

	var deleteCustomPolicy struct {
		DeleteCustomPolicyPayload struct {
			PolicyMrn mondoov1.String
		} `graphql:"deleteCustomPolicy(input: $input)"`
	}

	return c.Mutate(ctx, &deleteCustomPolicy, deleteCustomPolicyInput, nil)
}

type CreateClientIntegrationPayload struct {
	Mrn   mondoov1.String
	Name  mondoov1.String
	Token mondoov1.String
}

func (c *ExtendedGqlClient) CreateIntegration(ctx context.Context, spaceMrn, name string, typ mondoov1.ClientIntegrationType, opts mondoov1.ClientIntegrationConfigurationInput) (*CreateClientIntegrationPayload, error) {
	var createMutation struct {
		CreateClientIntegration struct {
			Integration CreateClientIntegrationPayload
		} `graphql:"createClientIntegration(input: $input)"`
	}

	createInput := mondoov1.CreateClientIntegrationInput{
		SpaceMrn:             mondoov1.NewStringPtr(mondoov1.String(spaceMrn)),
		Name:                 mondoov1.String(name),
		Type:                 typ,
		LongLivedToken:       false,
		ConfigurationOptions: opts,
	}

	tflog.Trace(ctx, "CreateClientIntegrationInput", map[string]interface{}{
		"input": fmt.Sprintf("%+v", createInput),
	})

	err := c.Mutate(ctx, &createMutation, createInput, nil)
	if err != nil {
		return nil, err
	}
	return &createMutation.CreateClientIntegration.Integration, nil
}

// CreateScopedIntegration creates an integration using the new ScopeMrn field,
// which supports space, organization, and platform-level scoping.
func (c *ExtendedGqlClient) CreateScopedIntegration(ctx context.Context, scopeMrn, name string, typ mondoov1.ClientIntegrationType, opts mondoov1.ClientIntegrationConfigurationInput) (*CreateClientIntegrationPayload, error) {
	var createMutation struct {
		CreateClientIntegration struct {
			Integration CreateClientIntegrationPayload
		} `graphql:"createClientIntegration(input: $input)"`
	}

	createInput := mondoov1.CreateClientIntegrationInput{
		ScopeMrn:             mondoov1.NewStringPtr(mondoov1.String(scopeMrn)),
		Name:                 mondoov1.String(name),
		Type:                 typ,
		LongLivedToken:       false,
		ConfigurationOptions: opts,
	}

	tflog.Trace(ctx, "CreateScopedIntegrationInput", map[string]interface{}{
		"input": fmt.Sprintf("%+v", createInput),
	})

	err := c.Mutate(ctx, &createMutation, createInput, nil)
	if err != nil {
		return nil, err
	}
	return &createMutation.CreateClientIntegration.Integration, nil
}

type GetClientIntegrationTokenInput struct {
	mrn            mondoov1.String
	longLivedToken mondoov1.Boolean
}

type ClientIntegrationToken struct {
	Token mondoov1.String
}

func (c *ExtendedGqlClient) GetClientIntegrationToken(ctx context.Context, mrn string, longLivedToken bool) (*ClientIntegrationToken, error) {
	// Define the response structure
	var query struct {
		ClientIntegrationToken ClientIntegrationToken `graphql:"getClientIntegrationToken(input: $input)"`
	}

	// Define the input variables
	input := GetClientIntegrationTokenInput{
		mrn:            mondoov1.String(mrn),
		longLivedToken: mondoov1.Boolean(longLivedToken),
	}
	variables := map[string]interface{}{
		"input": input,
	}

	// Trace the input variables for debugging
	tflog.Trace(ctx, "GetClientIntegrationTokenInput", map[string]interface{}{
		"input": fmt.Sprintf("%+v", input),
	})

	// Perform the GraphQL query
	err := c.Query(ctx, &query, variables)
	if err != nil {
		return nil, err
	}

	// Return the token from the response
	return &query.ClientIntegrationToken, nil
}

type UpdateIntegrationPayload struct {
	Name mondoov1.String
}

func (c *ExtendedGqlClient) UpdateIntegration(ctx context.Context, mrn, name string, typ mondoov1.ClientIntegrationType, opts mondoov1.ClientIntegrationConfigurationInput) (*UpdateIntegrationPayload, error) {
	var updateMutation struct {
		UpdateIntegrationPayload `graphql:"updateClientIntegrationConfiguration(input: $input)"`
	}

	updateInput := mondoov1.UpdateClientIntegrationConfigurationInput{
		Mrn:                  mondoov1.String(mrn),
		Name:                 mondoov1.NewStringPtr(mondoov1.String(name)),
		Type:                 typ,
		ConfigurationOptions: opts,
	}
	tflog.Trace(ctx, "UpdateIntegration", map[string]interface{}{
		"input": fmt.Sprintf("%+v", updateInput),
	})
	err := c.Mutate(ctx, &updateMutation, updateInput, nil)
	if err != nil {
		return nil, err
	}
	return &updateMutation.UpdateIntegrationPayload, nil
}

type DeleteIntegrationPayload struct {
	Mrn mondoov1.String
}

func (c *ExtendedGqlClient) DeleteIntegration(ctx context.Context, mrn string) (*DeleteIntegrationPayload, error) {
	var deleteMutation struct {
		DeleteClientIntegration DeleteIntegrationPayload `graphql:"deleteClientIntegration(input: $input)"`
	}
	deleteInput := mondoov1.DeleteClientIntegrationInput{
		Mrn: mondoov1.String(mrn),
	}
	tflog.Trace(ctx, "DeleteClientIntegration", map[string]interface{}{
		"input": fmt.Sprintf("%+v", deleteInput),
	})
	err := c.Mutate(ctx, &deleteMutation, deleteInput, nil)
	if err != nil {
		return nil, err
	}
	return &deleteMutation.DeleteClientIntegration, nil
}

type AzureConfigurationOptions struct {
	TenantId               string
	ClientId               string
	SubscriptionsWhitelist []string
	SubscriptionsBlacklist []string
	ScanVms                bool
	// Computed Workload Identity Federation fields returned by the server. The
	// SDK generates inputs/enums/scalars only (no output types), so these are
	// declared here on the provider's own read-back struct.
	WifSubject   string
	WifIssuerUrl string
}

type HostConfigurationOptions struct {
	Host  string `graphql:"host"`
	HTTPS bool   `graphql:"https"`
	HTTP  bool   `graphql:"http"`
}

type SlackConfigurationOptions struct {
	Placeholder string
}

type GithubConfigurationOptions struct {
	Owner                string
	Repository           string
	Organization         string `graphql:"githubOrganization: organization"`
	ReposAllowList       []string
	ReposDenyList        []string
	DiscoverTerraform    bool `graphql:"githubDiscoverTerraform: discoverTerraform"`
	DiscoverK8sManifests bool `graphql:"githubDiscoverK8sManifests: discoverK8sManifests"`
}

type AuditLogExportConfigurationOptions struct {
	DestinationType        string
	Bucket                 string
	Format                 string
	IntervalMinutes        int
	IncludeHistorical      bool
	WifAudience            *string
	WifServiceAccountEmail *string
	WifSubject             *string
}

type GcsBucketConfigurationOptions struct {
	Bucket                 string
	Output                 string
	WifAudience            string
	WifServiceAccountEmail string
	WifSubject             string
}

type AwsS3ConfigurationOptions struct {
	Bucket string
	Region string
	Output string
}

type AwsSecurityHubExportConfigurationOptions struct {
	Region       string
	AwsAccountId string
	ProductArn   string
}

type GoogleSccExportConfigurationOptions struct {
	SourceName             string
	WifAudience            string
	WifServiceAccountEmail string
	WifSubject             string
}

type BigqueryConfigurationOptions struct {
	KmsKeyName             string
	DatasetId              string
	WifAudience            string
	WifServiceAccountEmail string
	WifSubject             string
}

type GitlabConfigurationOptions struct {
	Group                string
	DiscoverGroups       bool
	DiscoverProjects     bool
	DiscoverTerraform    bool
	DiscoverK8sManifests bool
	BaseUrl              string
}

type Ms365ConfigurationOptions struct {
	TenantId string
	ClientId string
}

type MsIntuneConfigurationOptions struct {
	TenantId      string
	ClientId      string
	ImportDevices bool
	AiDiscovery   bool
}

// AWSConfigurationOptions is the read-back shape of the AWS serverless
// integration. The SDK generates inputs only, so the fields read back are
// declared here.
type AWSConfigurationOptions struct {
	// The S3 bucket the Lambda code is published to, e.g. "mondoo.us-east-1".
	// Region-specific: a Lambda must load its code from a bucket in its own
	// region. The CloudFormation stack takes it as the MondooSourceBucket
	// parameter.
	SourceBucket string `graphql:"sourceBucket"`
	// The CloudFormation template URL, served out of the same bucket.
	CloudFormationTemplateUrl string `graphql:"cloudFormationTemplateUrl"`
	// Whether the Lambda authenticates with Workload Identity Federation.
	// Aliased: the GCP serverless options select a nullable useWif in the same
	// query, and GraphQL rejects two fields of one name with different types.
	UseWif bool `graphql:"awsUseWif: useWif"`
	// The AWS account the Lambda is deployed in, for a WIF integration.
	AwsAccountId string `graphql:"awsAccountId"`
	// The CloudFormation console link to deploy the stack. For a WIF
	// integration it carries the stack's MondooWifConfig parameter.
	CloudFormationQuickcreateUrl string `graphql:"cloudFormationQuickcreateUrl"`
}

type HostedAwsConfigurationOptions struct {
	AccessKeyId string
	Role        string
	WifAudience string
	WifRoleArn  string
	WifSubject  string
}

type GcpConfigurationOptions struct {
	ProjectId              string
	DiscoverAll            bool
	WifAudience            string
	WifServiceAccountEmail string
	WifSubject             string
}

type GcpServerlessConfigurationOptions struct {
	CrossOrg            bool
	UseWif              bool
	ServiceAccountId    string
	WifAuthBindingMrn   string
	WifConfig           string
	OrchestratorImage   string
	GcsSource           string
	ActorServiceAccount string
}

type ShodanConfigurationOptions struct {
	Targets []string
}

type AttackSurfaceConfigurationOptions struct {
	Domains               []string
	Schedule              string
	Subdomains            bool
	PortScan              bool
	WebFingerprint        bool
	VulnerabilityScanning bool
	SubdomainTakeover     bool
	CloudDiscovery        bool
	Webscan               bool
	PauseScanning         bool
}

// AzureDevopsReposConfigurationOptions reads an Azure DevOps repository-scanning
// integration. Its organization is aliased: the API declares the field with a
// different nullability than the same-named field on other integration types,
// and a query cannot select both under one name.
type AzureDevopsReposConfigurationOptions struct {
	Organization      string `graphql:"azureDevopsOrganization: organization"`
	CredentialMode    string `graphql:"azureDevopsCredentialMode: credentialMode"`
	EntraClientSecret struct {
		TenantId string
		ClientId string
	} `graphql:"azureDevopsEntraClientSecret: entraClientSecret"`
	EntraCertificate struct {
		TenantId string
		ClientId string
	} `graphql:"azureDevopsEntraCertificate: entraCertificate"`
	Project              string   `graphql:"azureDevopsProject: project"`
	Repository           string   `graphql:"azureDevopsRepository: repository"`
	ReposAllowList       []string `graphql:"azureDevopsReposAllowList: reposAllowList"`
	ReposDenyList        []string `graphql:"azureDevopsReposDenyList: reposDenyList"`
	DiscoverTerraform    bool     `graphql:"azureDevopsDiscoverTerraform: discoverTerraform"`
	DiscoverK8sManifests bool     `graphql:"azureDevopsDiscoverK8sManifests: discoverK8sManifests"`
	EnableCodeScan       bool     `graphql:"azureDevopsEnableCodeScan: enableCodeScan"`
	EnableSecretScan     bool     `graphql:"azureDevopsEnableSecretScan: enableSecretScan"`
	EnableVulnScan       bool     `graphql:"azureDevopsEnableVulnScan: enableVulnScan"`
}

type ZendeskConfigurationOptions struct {
	Subdomain         string
	Email             string
	AutoCloseTickets  bool
	AutoCreateTickets bool
	CustomFields      []ZendeskCustomField
}

type ZendeskCustomField struct {
	ID    int64
	Value string
}

type JiraConfigurationOptions struct {
	Host             string
	Email            string
	DefaultProject   string
	AutoCloseTickets bool
	AutoCreateCases  bool
}

type EmailConfigurationOptions struct {
	Recipients        []EmailRecipient
	AutoCreateTickets bool
	AutoCloseTickets  bool
}

type EmailRecipient struct {
	Name         string
	Email        string
	IsDefault    bool
	ReferenceURL string
}

type MicrosoftDefenderConfigurationOptions struct {
	TenantId               string
	ClientId               string
	SubscriptionsAllowlist []string
	SubscriptionsDenylist  []string
}

type CrowdstrikeFalconConfigurationOptions struct {
	ClientId         string
	Cloud            string
	FindingTypes     []string
	Severities       []string
	ImportHostGroups []string
}

type SentinelOneConfigurationOptions struct {
	Host    string
	Account string
}

type Integration struct {
	Mrn                  string
	Name                 string
	Credentials          []IntegrationCredential
	ConfigurationOptions ClientIntegrationConfigurationOptions `graphql:"configurationOptions"`
}

// IntegrationCredential is a stored credential that an integration uses.
type IntegrationCredential struct {
	Purpose string
	Mrn     string
}

// CredentialMrn returns the stored credential that the integration
// authenticates with, or "" if it stores its own secret or needs none.
func (i Integration) CredentialMrn() string {
	for _, c := range i.Credentials {
		if c.Purpose == "default" {
			return c.Mrn
		}
	}
	return ""
}

// SpaceID returns the space where the integration is configured (using the integration MRN).
func (i Integration) SpaceID() string {
	// we are expecting MRNs like:
	// => "//captain.api.mondoo.app/spaces/{ID}/integrations/{ID}"
	mrnSplit := strings.Split(i.Mrn, "/")
	l := len(mrnSplit)
	if l >= 3 { // check for safety
		return mrnSplit[l-3]
	}
	return ""
}

// ScopeMRN returns the scope MRN (using the captain API domain) for the integration.
// Integration MRNs use integration.api.mondoo.app, but scope MRNs use captain.api.mondoo.app.
//
// Examples:
//
//	//integration.api.mondoo.app/spaces/{ID}/integrations/{ID} → //captain.api.mondoo.app/spaces/{ID}
//	//integration.api.mondoo.app/organizations/{ID}/integrations/{ID} → //captain.api.mondoo.app/organizations/{ID}
//	//integration.api.mondoo.app/organizations/{ID}/aws/{ID} → //captain.api.mondoo.app/organizations/{ID}
//	//integration.api.mondoo.app/integrations/{ID} → //platform.api.mondoo.app
func (i Integration) ScopeMRN() string {
	if IsValidPlatformIntegrationMrn(i.Mrn) {
		return "//platform.api.mondoo.app"
	}
	if !IsValidIntegrationMrn(i.Mrn) {
		return ""
	}
	// The scope is the path's first two segments, spaces/{ID} or
	// organizations/{ID}; the integration's own two follow.
	segments := strings.SplitN(strings.TrimPrefix(i.Mrn, "//integration.api.mondoo.app/"), "/", 3)
	return "//captain.api.mondoo.app/" + segments[0] + "/" + segments[1]
}

// IsSpaceScoped returns true if the integration belongs to a space (vs. org or platform).
func (i Integration) IsSpaceScoped() bool {
	return strings.Contains(i.Mrn, "/spaces/")
}

type ClientIntegration struct {
	Integration Integration
}

func (c *ExtendedGqlClient) GetClientIntegration(ctx context.Context, mrn string) (Integration, error) {
	var q struct {
		ClientIntegration ClientIntegration `graphql:"clientIntegration(input: {mrn: $mrn})"`
	}
	variables := map[string]interface{}{
		"mrn": mondoov1.String(mrn),
	}

	err := c.Query(ctx, &q, variables)
	if err != nil {
		return Integration{}, err
	}

	return q.ClientIntegration.Integration, nil
}

type triggerActionPayload struct {
	Mrn string
}

func (c *ExtendedGqlClient) TriggerAction(ctx context.Context, integrationMrn string, action mondoov1.ActionType) (triggerActionPayload, error) {

	var q struct {
		TriggerAction triggerActionPayload `graphql:"triggerAction(input: { mrn: $mrn, type: $type })"`
	}
	variables := map[string]interface{}{
		"mrn":  mondoov1.String(integrationMrn),
		"type": action,
	}

	err := c.Query(ctx, &q, variables)
	if err != nil {
		return triggerActionPayload{}, err
	}

	return q.TriggerAction, nil
}

type AssetScore struct {
	Grade string
	Value int64
}

type KeyValue struct {
	Key   string
	Value string
}

type AssetNode struct {
	Id           string
	Mrn          string
	State        string
	Name         string
	UpdatedAt    string
	ReferenceIDs []string `graphql:"referenceIDs"`
	Asset_type   string
	Score        AssetScore
	Annotations  []KeyValue
}

type AssetEdge struct {
	Cursor string
	Node   AssetNode
}

type AssetsPayload struct {
	TotalCount int
	Edges      []AssetEdge
	PageInfo   struct {
		EndCursor   string
		HasNextPage bool
	}
}

// assetsPageSize is the largest page the assets query returns. Without
// `first` the API returns 25 assets.
const assetsPageSize = 100

// GetAssets returns every asset of the space, reading the list page by page.
func (c *ExtendedGqlClient) GetAssets(ctx context.Context, spaceMrn string) (AssetsPayload, error) {
	var all AssetsPayload
	var after *mondoov1.String
	for {
		var q struct {
			Assets AssetsPayload `graphql:"assets(spaceMrn: $spaceMrn, first: $first, after: $after)"`
		}
		variables := map[string]interface{}{
			"spaceMrn": mondoov1.String(spaceMrn),
			"first":    mondoov1.Int(assetsPageSize),
			"after":    after,
		}

		err := c.Query(ctx, &q, variables)
		if err != nil {
			return AssetsPayload{}, err
		}

		all.TotalCount = q.Assets.TotalCount
		all.Edges = append(all.Edges, q.Assets.Edges...)
		if !q.Assets.PageInfo.HasNextPage {
			return all, nil
		}

		// A next page without a new cursor would repeat the same page forever.
		next := q.Assets.PageInfo.EndCursor
		if next == "" || (after != nil && string(*after) == next) {
			return AssetsPayload{}, fmt.Errorf("failed to list the assets of %s: the API reported another page without a new cursor after %d of %d assets", spaceMrn, len(all.Edges), all.TotalCount)
		}
		after = ToPtr(mondoov1.String(next))
	}
}

func (c *ExtendedGqlClient) SetScimGroupMapping(ctx context.Context, orgMrn string, group string, mappings []mondoov1.ScimGroupMapping) error {
	var setScimGroupMappingMutation struct {
		SetScimGroupMapping struct {
			Group mondoov1.String
		} `graphql:"setScimGroupMapping(input: $input)"`
	}

	setScimGroupMappingInput := mondoov1.SetScimGroupMappingInput{
		OrgMrn:   mondoov1.String(orgMrn),
		Group:    mondoov1.String(group),
		Mappings: mappings,
	}

	return c.Mutate(ctx, &setScimGroupMappingMutation, setScimGroupMappingInput, nil)
}

func (c *ExtendedGqlClient) UploadFramework(ctx context.Context, spaceMrn string, content []byte) error {
	// Define the mutation struct according to the provided query
	var uploadMutation struct {
		UploadFramework bool `graphql:"uploadFramework(input: $input)"`
	}

	// Define the input variable according to the provided query
	input := mondoov1.UploadFrameworkInput{
		SpaceMrn: mondoov1.String(spaceMrn),
		Dataurl:  mondoov1.String(newDataUrl(content)),
	}

	// Execute the mutation
	return c.Mutate(ctx, &uploadMutation, input, nil)
}

type ComplianceFrameworkPayload struct {
	Mrn      mondoov1.String
	Name     mondoov1.String
	State    mondoov1.String
	ScopeMrn mondoov1.String
}

func (c *ExtendedGqlClient) GetFramework(ctx context.Context, spaceMrn string, spaceId string, uid string) (*ComplianceFrameworkPayload, error) {
	// Define the query struct according to the provided query
	var getFrameworkQuery struct {
		ComplianceFramework ComplianceFrameworkPayload `graphql:"complianceFramework(input: $input)"`
	}
	frameworkMrn := fmt.Sprintf("//policy.api.mondoo.app/spaces/%s/frameworks/%s", spaceId, uid)
	// Define the input variable according to the provided query
	input := mondoov1.ComplianceFrameworkInput{
		ScopeMrn:     mondoov1.String(spaceMrn),
		FrameworkMrn: mondoov1.String(frameworkMrn),
	}

	variables := map[string]interface{}{
		"input": input,
	}

	// Execute the query
	err := c.Query(ctx, &getFrameworkQuery, variables)
	if err != nil {
		return nil, err
	}

	return &getFrameworkQuery.ComplianceFramework, nil
}

type ComplianceFrameworksPayload struct {
	Authors                  []Author `graphql:"authors"`
	Completion               mondoov1.Float
	Description              mondoov1.String
	Mrn                      mondoov1.String
	Name                     mondoov1.String
	PreviousCompletionScores PreviousCompletionScores `graphql:"previousCompletionScores"`
	ScopeMrn                 mondoov1.String
	State                    mondoov1.String
	Summary                  mondoov1.String
	Tags                     []Tag `graphql:"tags"`
}

type Author struct {
	Name  mondoov1.String
	Email mondoov1.String
}

type PreviousCompletionScores struct {
	Entries []Entry `graphql:"entries"`
}

type Entry struct {
	Score     mondoov1.Float
	Timestamp mondoov1.String
}

type Tag struct {
	Key   mondoov1.String
	Value mondoov1.String
}

type GetComplianceFrameworksQuery struct {
	ComplianceFrameworks []ComplianceFrameworksPayload `graphql:"complianceFrameworks(input: $input)"`
}

func (c *ExtendedGqlClient) ListFrameworks(ctx context.Context, scopeMrn string) ([]ComplianceFrameworksPayload, error) {
	// Define the query struct according to the provided query
	var getFrameworksQuery GetComplianceFrameworksQuery

	// Define the input variable according to the provided query
	input := mondoov1.ComplianceFrameworksInput{
		ScopeMrn: mondoov1.String(scopeMrn),
	}

	variables := map[string]interface{}{
		"input": input,
	}

	// Execute the query
	err := c.Query(ctx, &getFrameworksQuery, variables)
	if err != nil {
		return nil, err
	}

	return getFrameworksQuery.ComplianceFrameworks, nil
}

func (c *ExtendedGqlClient) UpdateFramework(ctx context.Context, frameworkMrn string, scopeMrn string, enabled bool) error {
	var updateMutation struct {
		ApplyFramework bool `graphql:"applyFrameworkMutation(input: $input)"`
	}

	input := mondoov1.ComplianceFrameworkMutationInput{
		FrameworkMrn: mondoov1.String(frameworkMrn),
		ScopeMrn:     mondoov1.String(scopeMrn),
	}

	if enabled {
		input.Action = mondoov1.ComplianceFrameworkMutationActionEnable
	} else {
		input.Action = mondoov1.ComplianceFrameworkMutationActionPreview
	}

	return c.Mutate(ctx, &updateMutation, input, nil)
}

func (c *ExtendedGqlClient) BulkUpdateFramework(ctx context.Context, frameworkMrns basetypes.ListValue, spaceId string, enabled bool) error {
	scopeMrn := ""
	if spaceId != "" {
		scopeMrn = spacePrefix + spaceId
	}

	var frameworkList []mondoov1.String
	listFrameworks, _ := frameworkMrns.ToListValue(ctx)
	listFrameworks.ElementsAs(ctx, &frameworkList, true)

	for _, mrn := range frameworkList {
		err := c.UpdateFramework(ctx, string(mrn), scopeMrn, enabled)
		if err != nil {
			return err
		}
	}
	return nil
}

func (c *ExtendedGqlClient) DeleteFramework(ctx context.Context, mrn string) error {
	// Define the mutation struct according to the provided query
	var deleteMutation struct {
		DeleteFramework bool `graphql:"deleteFramework(input: $input)"`
	}

	// Define the input variable according to the provided query
	input := mondoov1.DeleteFrameworkInput{
		Mrn: mondoov1.String(mrn),
	}

	// Execute the mutation
	return c.Mutate(ctx, &deleteMutation, input, nil)
}

// ImportIntegration is a generic way to import an integration. This function fetches the integration from
// the provided MRN and if it exists, it compares the space configured at the provider level (if any).
func (c *ExtendedGqlClient) ImportIntegration(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) (*Integration, bool) {
	mrn := req.ID
	ctx = tflog.SetField(ctx, "mrn", mrn)
	tflog.Debug(ctx, "importing integration")
	integration, err := c.GetClientIntegration(ctx, mrn)
	if err != nil {
		resp.Diagnostics.
			AddError("Client Error",
				fmt.Sprintf("Unable to get integration. Got error: %s", err),
			)
		return nil, false
	}

	// Only validate space match for space-scoped integrations
	if integration.IsSpaceScoped() {
		spaceID := integration.SpaceID()
		if c.Space().ID() != "" && c.Space().ID() != spaceID {
			// The provider is configured to manage resources in a different space than the one the
			// resource is currently configured in, we won't allow that
			resp.Diagnostics.AddError(
				"Conflict Error",
				fmt.Sprintf(
					"Unable to import integration, the provider is configured in a different space than the resource. (%s != %s)",
					c.Space().ID(), spaceID),
			)
			return nil, false
		}
	}

	return &integration, true
}

func (c *ExtendedGqlClient) ApplyException(
	ctx context.Context,
	scopeMrn string,
	action mondoov1.ExceptionMutationAction,
	checkMrns, controlMrns, cveMrns, vulnerabilityMrns []string,
	justification *string,
	validUntil *string,
	applyToCves *bool,
) error {
	var applyException struct {
		ApplyException bool `graphql:"applyException(input: $input)"`
	}

	// Helper function to convert string slices to *[]mondoov1.String
	convertToGraphQLList := func(mrns []string) *[]mondoov1.String {
		if len(mrns) == 0 {
			return nil
		}
		entries := []mondoov1.String{}
		for _, mrn := range mrns {
			entries = append(entries, mondoov1.String(mrn))
		}
		return &entries
	}

	// Prepare input fields
	input := mondoov1.ExceptionMutationInput{
		ScopeMrn:      mondoov1.String(scopeMrn),
		Action:        action,
		QueryMrns:     convertToGraphQLList(checkMrns),
		ControlMrns:   convertToGraphQLList(controlMrns),
		CveMrns:       convertToGraphQLList(cveMrns),
		AdvisoryMrns:  convertToGraphQLList(vulnerabilityMrns),
		Justification: (*mondoov1.String)(justification),
		ValidUntil:    (*mondoov1.String)(validUntil),
		ApplyToCves:   mondoov1.NewBooleanPtr(mondoov1.Boolean(*applyToCves)),
	}

	return c.Mutate(ctx, &applyException, input, nil)
}

type CreateTeamInput struct {
	Id          *mondoov1.String `json:"id,omitempty"`
	Name        mondoov1.String  `json:"name"`
	Description mondoov1.String  `json:"description"`
	ScopeMrn    mondoov1.String  `json:"scopeMrn"`
	Email       *mondoov1.String `json:"email,omitempty"`
	// ExternalLink is the team's link; nil sets none.
	ExternalLink *mondoov1.String `json:"externalLink,omitempty"`
}

type UpdateTeamInput struct {
	Mrn         mondoov1.String  `json:"mrn"`
	Name        mondoov1.String  `json:"name"`
	Description mondoov1.String  `json:"description"`
	Email       *mondoov1.String `json:"email,omitempty"`
	// ExternalLink nil leaves the team's link as it is, an empty string
	// clears it, and a URL replaces it.
	ExternalLink *mondoov1.String `json:"externalLink,omitempty"`
}

type TeamPayload struct {
	Id          mondoov1.String `json:"id"`
	Mrn         mondoov1.String `json:"mrn"`
	Name        mondoov1.String `json:"name"`
	Description mondoov1.String `json:"description"`
	Email       mondoov1.String `json:"email"`
	// ExternalLink is the team's link, empty when none is set.
	ExternalLink mondoov1.String `json:"externalLink"`
	ScopeMrn     mondoov1.String `json:"scopeMrn"`
	CreatedAt    mondoov1.String `json:"createdAt"`
	UpdatedAt    mondoov1.String `json:"updatedAt"`
}

type AddTeamExternalGroupMappingInput struct {
	TeamMrn      mondoov1.String  `json:"teamMrn"`
	ExternalId   mondoov1.String  `json:"externalId"`
	ExternalLink *mondoov1.String `json:"externalLink,omitempty"`
}

// SetTeamExternalGroupMappingLinkInput sets or clears the link stored on a
// mapping. A nil ExternalLink clears it.
type SetTeamExternalGroupMappingLinkInput struct {
	Mrn          mondoov1.String  `json:"mrn"`
	ExternalLink *mondoov1.String `json:"externalLink"`
}

type TeamExternalGroupMappingPayload struct {
	Mrn        mondoov1.String `json:"mrn"`
	Team       TeamPayload     `json:"team"`
	ExternalId mondoov1.String `json:"externalId"`
	CreatedAt  mondoov1.String `json:"createdAt"`
	// ExternalLink is the stored link, or else one Mondoo generated from the
	// external ID, which ExternalLinkDerived then reports.
	ExternalLink        *mondoov1.String `json:"externalLink"`
	ExternalLinkDerived mondoov1.Boolean `json:"externalLinkDerived"`
}

func (c *ExtendedGqlClient) CreateTeam(ctx context.Context, input CreateTeamInput) (TeamPayload, error) {
	var createMutation struct {
		CreateTeam TeamPayload `graphql:"createTeam(input: $input)"`
	}

	tflog.Trace(ctx, "CreateTeamInput", map[string]interface{}{
		"input": fmt.Sprintf("%+v", input),
	})

	err := c.Mutate(ctx, &createMutation, input, nil)
	return createMutation.CreateTeam, err
}

func (c *ExtendedGqlClient) GetTeam(ctx context.Context, mrn string) (TeamPayload, error) {
	var query struct {
		Team TeamPayload `graphql:"team(mrn: $mrn)"`
	}
	variables := map[string]interface{}{
		"mrn": mondoov1.String(mrn),
	}

	tflog.Trace(ctx, "GetTeam", map[string]interface{}{
		"mrn": mrn,
	})

	err := c.Query(ctx, &query, variables)
	return query.Team, err
}

func (c *ExtendedGqlClient) UpdateTeam(ctx context.Context, input UpdateTeamInput) (TeamPayload, error) {
	var updateMutation struct {
		UpdateTeam TeamPayload `graphql:"updateTeam(input: $input)"`
	}

	tflog.Trace(ctx, "UpdateTeamInput", map[string]interface{}{
		"input": fmt.Sprintf("%+v", input),
	})

	err := c.Mutate(ctx, &updateMutation, input, nil)
	return updateMutation.UpdateTeam, err
}

func (c *ExtendedGqlClient) DeleteTeam(ctx context.Context, mrn string) error {
	var deleteMutation struct {
		DeleteTeam mondoov1.Boolean `graphql:"deleteTeam(mrn: $mrn)"`
	}
	variables := map[string]interface{}{
		"mrn": mondoov1.String(mrn),
	}

	tflog.Trace(ctx, "DeleteTeam", map[string]interface{}{
		"mrn": mrn,
	})

	return c.Mutate(ctx, &deleteMutation, nil, variables)
}

func (c *ExtendedGqlClient) AddTeamExternalGroupMapping(ctx context.Context, input AddTeamExternalGroupMappingInput) (TeamExternalGroupMappingPayload, error) {
	var mutation struct {
		AddTeamExternalGroupMapping TeamExternalGroupMappingPayload `graphql:"addTeamExternalGroupMapping(input: $input)"`
	}
	err := c.Mutate(ctx, &mutation, input, nil)
	return mutation.AddTeamExternalGroupMapping, err
}

func (c *ExtendedGqlClient) GetTeamExternalGroupMapping(ctx context.Context, mrn string) (TeamExternalGroupMappingPayload, error) {
	var query struct {
		TeamExternalGroupMapping TeamExternalGroupMappingPayload `graphql:"teamExternalGroupMapping(mrn: $mrn)"`
	}
	variables := map[string]interface{}{
		"mrn": mondoov1.String(mrn),
	}
	err := c.Query(ctx, &query, variables)
	return query.TeamExternalGroupMapping, err
}

func (c *ExtendedGqlClient) SetTeamExternalGroupMappingLink(ctx context.Context, input SetTeamExternalGroupMappingLinkInput) (TeamExternalGroupMappingPayload, error) {
	var mutation struct {
		SetTeamExternalGroupMappingLink TeamExternalGroupMappingPayload `graphql:"setTeamExternalGroupMappingLink(input: $input)"`
	}
	err := c.Mutate(ctx, &mutation, input, nil)
	return mutation.SetTeamExternalGroupMappingLink, err
}

func (c *ExtendedGqlClient) RemoveTeamExternalGroupMapping(ctx context.Context, mrn string) error {
	var mutation struct {
		RemoveTeamExternalGroupMapping mondoov1.Boolean `graphql:"removeTeamExternalGroupMapping(mrn: $input)"`
	}

	return c.Mutate(ctx, &mutation, mondoov1.String(mrn), nil)
}

// Team Member types and methods

type AddTeamMemberInput struct {
	TeamMrn  mondoov1.String  `json:"teamMrn"`
	Identity *mondoov1.String `json:"identity,omitempty"`
}

type AddTeamMemberPayload struct {
	CreatedPending mondoov1.Boolean `json:"createdPending"`
	MemberMrn      *mondoov1.String `json:"memberMrn"`
}

type RemoveTeamMemberInput struct {
	TeamMrn  mondoov1.String  `json:"teamMrn"`
	Identity *mondoov1.String `json:"identity,omitempty"`
}

type TeamMemberPayload struct {
	Mrn   *mondoov1.String `json:"mrn"`
	Email mondoov1.String  `json:"email"`
	Name  *mondoov1.String `json:"name"`
}

func (c *ExtendedGqlClient) AddTeamMember(ctx context.Context, input AddTeamMemberInput) (AddTeamMemberPayload, error) {
	var mutation struct {
		AddTeamMember AddTeamMemberPayload `graphql:"addTeamMember(input: $input)"`
	}

	tflog.Trace(ctx, "AddTeamMemberInput", map[string]interface{}{
		"input": fmt.Sprintf("%+v", input),
	})

	err := c.Mutate(ctx, &mutation, input, nil)
	return mutation.AddTeamMember, err
}

func (c *ExtendedGqlClient) GetTeamMember(ctx context.Context, teamMrn string, identity string) (*TeamMemberPayload, error) {
	var query struct {
		TeamMember *TeamMemberPayload `graphql:"teamMember(teamMrn: $teamMrn, identity: $identity)"`
	}
	variables := map[string]interface{}{
		"teamMrn":  mondoov1.String(teamMrn),
		"identity": mondoov1.String(identity),
	}

	tflog.Trace(ctx, "GetTeamMember", map[string]interface{}{
		"teamMrn":  teamMrn,
		"identity": identity,
	})

	err := c.Query(ctx, &query, variables)
	if err != nil {
		return nil, err
	}
	return query.TeamMember, nil
}

func (c *ExtendedGqlClient) RemoveTeamMember(ctx context.Context, input RemoveTeamMemberInput) error {
	var mutation struct {
		RemoveTeamMember struct {
			MemberMrn *mondoov1.String `json:"memberMrn"`
		} `graphql:"removeTeamMember(input: $input)"`
	}

	tflog.Trace(ctx, "RemoveTeamMemberInput", map[string]interface{}{
		"input": fmt.Sprintf("%+v", input),
	})

	return c.Mutate(ctx, &mutation, input, nil)
}

type RoleInput struct {
	Mrn mondoov1.String `json:"mrn"`
}

type SetRoleInput struct {
	EntityMrn mondoov1.String `json:"entityMrn"`
	Roles     []RoleInput     `json:"roles"`
}

type SetRolesInput struct {
	ScopeMrn mondoov1.String `json:"scopeMrn"`
	Updates  []SetRoleInput  `json:"updates"`
}

type SetRolesPayload struct {
	Mrns []mondoov1.String `json:"mrns"`
}

func (c *ExtendedGqlClient) SetRoles(ctx context.Context, input SetRolesInput) (SetRolesPayload, error) {
	var mutation struct {
		SetRoles SetRolesPayload `graphql:"setRoles(input: $input)"`
	}
	err := c.Mutate(ctx, &mutation, input, nil)
	return mutation.SetRoles, err
}

type GetRolesPayload struct {
	IdentityMrn   mondoov1.String   `json:"identity_mrn"`
	IdentityEmail *mondoov1.String  `json:"identity_email"`
	ScopeMrn      mondoov1.String   `json:"scope_mrn"`
	Roles         []mondoov1.String `json:"roles"`
}

func (c *ExtendedGqlClient) GetRoles(ctx context.Context, identity string, scopeMrn string) (*GetRolesPayload, error) {
	var query struct {
		GetRoles GetRolesPayload `graphql:"getRoles(identity: $identity, scopeMrn: $scopeMrn)"`
	}
	variables := map[string]interface{}{
		"identity": mondoov1.String(identity),
		"scopeMrn": mondoov1.String(scopeMrn),
	}
	err := c.Query(ctx, &query, variables)
	if err != nil {
		return nil, err
	}
	return &query.GetRoles, nil
}
func (c *ExtendedGqlClient) CreateException(
	ctx context.Context,
	scopeMrn string,
	action mondoov1.ExceptionMutationAction,
	checkMrns, controlMrns, cveMrns, vulnerabilityMrns, fexMrns []string,
	justification *string,
	validUntil *string,
	applyToCves *bool,
) (string, error) {
	var createException struct {
		ExceptionGroup CreateExceptionResponse `graphql:"createException(input: $input)"`
	}

	// Prepare input fields
	input := mondoov1.ExceptionMutationInput{
		ScopeMrn:      mondoov1.String(scopeMrn),
		Action:        action,
		QueryMrns:     ToPtr(ConvertSliceStrings(ConvertListValue(checkMrns))),
		ControlMrns:   ToPtr(ConvertSliceStrings(ConvertListValue(controlMrns))),
		CveMrns:       ToPtr(ConvertSliceStrings(ConvertListValue(cveMrns))),
		AdvisoryMrns:  ToPtr(ConvertSliceStrings(ConvertListValue(vulnerabilityMrns))),
		FexMrns:       ToPtr(ConvertSliceStrings(ConvertListValue(fexMrns))),
		Justification: (*mondoov1.String)(justification),
		ValidUntil:    (*mondoov1.String)(validUntil),
		ApplyToCves:   mondoov1.NewBooleanPtr(mondoov1.Boolean(*applyToCves)),
	}

	err := c.Mutate(ctx, &createException, input, nil)
	if err != nil {
		return "", fmt.Errorf("failed to create exception: %w", err)
	}

	if createException.ExceptionGroup.ExceptionGroup == nil {
		return "", fmt.Errorf("failed to create exception, no exception group returned")
	}

	return createException.ExceptionGroup.ExceptionGroup.ExceptionID, nil
}

type CreateExceptionResponse struct {
	ExceptionGroup *ExceptionGroup `graphql:"exceptionGroup"`
}

type ExceptionGroup struct {
	ExceptionID   string       `graphql:"exceptionId"`
	ScopeMrn      string       `graphql:"scopeMrn"`
	ValidUntil    *string      `graphql:"validUntil"`
	Justification *string      `graphql:"justification"`
	Action        string       `graphql:"action"`
	Exceptions    []Exceptions `graphql:"exceptions"`
}

type Exceptions struct {
	CheckMrns struct {
		Mrn string `graphql:"mrn"`
	} `graphql:"...on SpaceCheckException"`
	VulnerabilityMrns struct {
		Mrn string `graphql:"mrn"`
	} `graphql:"...on SpaceCveException"`
	AdvisoryMrns struct {
		Mrn string `graphql:"mrn"`
	} `graphql:"...on SpaceAdvisoryException"`
	FindingMrns struct {
		Mrn string `graphql:"mrn"`
	} `graphql:"...on SpaceFexException"`
}

func (c *ExtendedGqlClient) DeleteExceptions(ctx context.Context, exceptionIds []string, spaceMrn string) error {
	var deleteExceptions struct {
		DeleteExceptions bool `graphql:"deleteExceptions(input: $input)"`
	}

	ids := []mondoov1.String{}
	for _, id := range exceptionIds {
		ids = append(ids, mondoov1.String(id))
	}
	input := mondoov1.ExceptionsDeleteInput{
		ExceptionIDs: &ids,
		SpaceMrn:     mondoov1.NewStringPtr(mondoov1.String(spaceMrn)),
	}
	return c.Mutate(ctx, &deleteExceptions, input, nil)
}

func (c *ExtendedGqlClient) FindException(ctx context.Context, spaceMrn string, findingFilter string, exceptionType mondoov1.ExceptionType) (*ExceptionGroup, error) {
	var listExceptionGroups struct {
		ListExceptionGroups ListExceptionGroupsConnection `graphql:"listExceptionGroups(input: $input)"`
	}

	exceptionTypes := []mondoov1.ExceptionType{exceptionType}
	input := mondoov1.ListExceptionGroupsInput{
		ScopeMrn: mondoov1.String(spaceMrn),
		Mrn:      ToPtr(mondoov1.String(findingFilter)),
		Types:    &exceptionTypes,
	}
	variables := map[string]interface{}{
		"input": input,
	}
	err := c.Query(ctx, &listExceptionGroups, variables)
	if err != nil {
		return nil, fmt.Errorf("failed to find exception: %w", err)
	}
	if len(listExceptionGroups.ListExceptionGroups.Edges) == 0 {
		return nil, fmt.Errorf("failed to find exception")
	}
	return &listExceptionGroups.ListExceptionGroups.Edges[0].Node, nil
}

type ListExceptionGroupsConnection struct {
	TotalCount int                  `graphql:"totalCount"`
	Edges      []ExceptionGroupEdge `graphql:"edges"`
}
type ExceptionGroupEdge struct {
	Cursor string         `graphql:"cursor"`
	Node   ExceptionGroup `graphql:"node"`
}

func (c *ExtendedGqlClient) ImportException(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse, scopeMrn string) (*ExceptionGroup, bool) {
	id := req.ID
	ctx = tflog.SetField(ctx, "id", id)
	tflog.Debug(ctx, "importing exception")
	exception, err := c.GetException(ctx, scopeMrn, id)
	if err != nil {
		resp.Diagnostics.
			AddError("Client Error",
				fmt.Sprintf("Unable to get exception. Got error: %s", err),
			)
		return nil, false
	}
	return exception, true
}

func (c *ExtendedGqlClient) GetException(ctx context.Context, scopeMrn string, id string) (*ExceptionGroup, error) {
	var listExceptionGroups struct {
		ListExceptionGroups ListExceptionGroupsConnection `graphql:"listExceptionGroups(input: $input)"`
	}
	tflog.Debug(ctx, "GetException", map[string]interface{}{
		"scopeMrn": scopeMrn,
		"id":       id,
	})
	input := mondoov1.ListExceptionGroupsInput{
		ScopeMrn: mondoov1.String(scopeMrn),
		Filter:   &mondoov1.ListExceptionGroupsFilter{Id: ToPtr(mondoov1.String(id))},
	}
	variables := map[string]interface{}{
		"input": input,
	}

	err := c.Query(ctx, &listExceptionGroups, variables)
	if err != nil {
		return nil, fmt.Errorf("failed to find exception: %w", err)
	}
	if len(listExceptionGroups.ListExceptionGroups.Edges) == 0 {
		return nil, fmt.Errorf("failed to find exception with id %s in scope %s", id, scopeMrn)
	}
	tflog.Debug(ctx, "found exception", map[string]interface{}{
		"exceptionId": listExceptionGroups.ListExceptionGroups.Edges[0].Node.ExceptionID,
	})
	return &listExceptionGroups.ListExceptionGroups.Edges[0].Node, nil
}

// Asset routing types

type AssetRoutingConditionField string

const (
	AssetRoutingConditionFieldHostname AssetRoutingConditionField = "HOSTNAME"
	AssetRoutingConditionFieldPlatform AssetRoutingConditionField = "PLATFORM"
	AssetRoutingConditionFieldLabel    AssetRoutingConditionField = "LABEL"
)

type AssetRoutingConditionOperator string

const (
	AssetRoutingConditionOperatorEqual    AssetRoutingConditionOperator = "EQUAL"
	AssetRoutingConditionOperatorNotEqual AssetRoutingConditionOperator = "NOT_EQUAL"
	AssetRoutingConditionOperatorContains AssetRoutingConditionOperator = "CONTAINS"
	AssetRoutingConditionOperatorMatches  AssetRoutingConditionOperator = "MATCHES"
)

// Input types for asset routing mutations

type AssetRoutingConditionInput struct {
	Field    AssetRoutingConditionField    `json:"field"`
	Operator AssetRoutingConditionOperator `json:"operator"`
	Values   []mondoov1.String             `json:"values"`
	Key      *mondoov1.String              `json:"key,omitempty"`
}

type AssetRoutingRuleInput struct {
	TargetSpaceMrn mondoov1.String              `json:"targetSpaceMrn"`
	Conditions     []AssetRoutingConditionInput `json:"conditions"`
}

type SetAssetRoutingTableInput struct {
	OrgMrn mondoov1.String         `json:"orgMrn"`
	Rules  []AssetRoutingRuleInput `json:"rules"`
}

type CreateAssetRoutingRuleInput struct {
	OrgMrn         mondoov1.String              `json:"orgMrn"`
	TargetSpaceMrn mondoov1.String              `json:"targetSpaceMrn"`
	Priority       mondoov1.Int                 `json:"priority"`
	Conditions     []AssetRoutingConditionInput `json:"conditions"`
}

type UpdateAssetRoutingRuleInput struct {
	RuleMrn        mondoov1.String              `json:"ruleMrn"`
	TargetSpaceMrn mondoov1.String              `json:"targetSpaceMrn"`
	Priority       mondoov1.Int                 `json:"priority"`
	Conditions     []AssetRoutingConditionInput `json:"conditions"`
}

// Payload types for asset routing responses

type AssetRoutingConditionPayload struct {
	Field    string   `json:"field" graphql:"field"`
	Operator string   `json:"operator" graphql:"operator"`
	Values   []string `json:"values" graphql:"values"`
	Key      string   `json:"key" graphql:"key"`
}

type AssetRoutingRulePayload struct {
	Mrn            string                         `json:"mrn" graphql:"mrn"`
	TargetSpaceMrn string                         `json:"targetSpaceMrn" graphql:"targetSpaceMrn"`
	Priority       int                            `json:"priority" graphql:"priority"`
	Conditions     []AssetRoutingConditionPayload `json:"conditions" graphql:"conditions"`
}

type AssetRoutingTablePayload struct {
	OrgMrn string                    `json:"orgMrn" graphql:"orgMrn"`
	Rules  []AssetRoutingRulePayload `json:"rules" graphql:"rules"`
}

// Asset routing client methods

func (c *ExtendedGqlClient) SetAssetRoutingTable(ctx context.Context, input SetAssetRoutingTableInput) (AssetRoutingTablePayload, error) {
	var mutation struct {
		SetAssetRoutingTable AssetRoutingTablePayload `graphql:"setAssetRoutingTable(input: $input)"`
	}

	tflog.Trace(ctx, "SetAssetRoutingTableInput", map[string]interface{}{
		"input": fmt.Sprintf("%+v", input),
	})

	err := c.Mutate(ctx, &mutation, input, nil)
	return mutation.SetAssetRoutingTable, err
}

func (c *ExtendedGqlClient) GetAssetRoutingTable(ctx context.Context, orgMrn string) (AssetRoutingTablePayload, error) {
	var q struct {
		AssetRoutingTable AssetRoutingTablePayload `graphql:"assetRoutingTable(orgMrn: $orgMrn)"`
	}
	variables := map[string]interface{}{
		"orgMrn": mondoov1.String(orgMrn),
	}

	err := c.Query(ctx, &q, variables)
	return q.AssetRoutingTable, err
}

func (c *ExtendedGqlClient) ClearAssetRoutingTable(ctx context.Context, orgMrn string) error {
	var mutation struct {
		ClearAssetRoutingTable mondoov1.Boolean `graphql:"clearAssetRoutingTable(orgMrn: $orgMrn)"`
	}
	variables := map[string]interface{}{
		"orgMrn": mondoov1.String(orgMrn),
	}
	return c.Mutate(ctx, &mutation, nil, variables)
}

func (c *ExtendedGqlClient) CreateAssetRoutingRule(ctx context.Context, input CreateAssetRoutingRuleInput) (AssetRoutingRulePayload, error) {
	var mutation struct {
		CreateAssetRoutingRule AssetRoutingRulePayload `graphql:"createAssetRoutingRule(input: $input)"`
	}

	tflog.Trace(ctx, "CreateAssetRoutingRuleInput", map[string]interface{}{
		"input": fmt.Sprintf("%+v", input),
	})

	err := c.Mutate(ctx, &mutation, input, nil)
	return mutation.CreateAssetRoutingRule, err
}

func (c *ExtendedGqlClient) GetAssetRoutingRule(ctx context.Context, ruleMrn string) (AssetRoutingRulePayload, error) {
	var q struct {
		AssetRoutingRule AssetRoutingRulePayload `graphql:"assetRoutingRule(ruleMrn: $ruleMrn)"`
	}
	variables := map[string]interface{}{
		"ruleMrn": mondoov1.String(ruleMrn),
	}

	err := c.Query(ctx, &q, variables)
	return q.AssetRoutingRule, err
}

func (c *ExtendedGqlClient) UpdateAssetRoutingRule(ctx context.Context, input UpdateAssetRoutingRuleInput) (AssetRoutingRulePayload, error) {
	var mutation struct {
		UpdateAssetRoutingRule AssetRoutingRulePayload `graphql:"updateAssetRoutingRule(input: $input)"`
	}

	tflog.Trace(ctx, "UpdateAssetRoutingRuleInput", map[string]interface{}{
		"input": fmt.Sprintf("%+v", input),
	})

	err := c.Mutate(ctx, &mutation, input, nil)
	return mutation.UpdateAssetRoutingRule, err
}

func (c *ExtendedGqlClient) DeleteAssetRoutingRule(ctx context.Context, ruleMrn string) error {
	var mutation struct {
		DeleteAssetRoutingRule mondoov1.Boolean `graphql:"deleteAssetRoutingRule(ruleMrn: $ruleMrn)"`
	}
	variables := map[string]interface{}{
		"ruleMrn": mondoov1.String(ruleMrn),
	}
	return c.Mutate(ctx, &mutation, nil, variables)
}

// Security model (SLA) types

// ClearSecurityModelInput mirrors the GraphQL input of the same name, which
// mondoo-go does not have yet. The Go type name is what the client sends as
// the variable type, so it must stay exactly "ClearSecurityModelInput".
// Replace with mondoov1.ClearSecurityModelInput after the next schema bump.
type ClearSecurityModelInput struct {
	// The MRN of the organization whose SLAs to remove.
	ScopeMrn mondoov1.String `json:"scopeMrn"`
}

// Values of the GraphQL enum SLAConfigurationSource, which mondoo-go does not
// have yet. Only the source a resource reads is needed here.
const slaConfigurationSourceOrganization = "ORGANIZATION"

type FindingsSLAPayload struct {
	Rating            string `graphql:"rating"`
	DaysToResolve     int32  `graphql:"daysToResolve"`
	DaysBeforeWarning int32  `graphql:"daysBeforeWarning"`
}

type SLATagPayload struct {
	Key   string `graphql:"key"`
	Value string `graphql:"value"`
}

// SLARulePayload is an SLA rule. A rule matches assets by their tags.
type SLARulePayload struct {
	Name     string `graphql:"name"`
	IsCustom bool   `graphql:"isCustom"`
	// MatchStrategy is a union; the tag strategy is its only member.
	MatchStrategy struct {
		TagMatch struct {
			Tags []SLATagPayload `graphql:"tags"`
		} `graphql:"... on SLATagMatchStrategy"`
	} `graphql:"matchStrategy"`
	Deadlines []FindingsSLAPayload `graphql:"deadlines"`
}

type SLAsPayload struct {
	Findings        []FindingsSLAPayload `graphql:"findings"`
	StartDateConfig string               `graphql:"startDateConfig"`
	RatingSource    string               `graphql:"ratingSource"`
	Rules           []SLARulePayload     `graphql:"rules"`
}

type SecurityModelPayload struct {
	ScopeMrn string      `graphql:"scopeMrn"`
	Slas     SLAsPayload `graphql:"slas"`
	// Where slas come from: DEFAULT, SPACE or ORGANIZATION. On an
	// organization, ORGANIZATION means it sets SLAs for all its spaces.
	SlasSource string `graphql:"slasSource"`
}

// Security model client methods

// GetSecurityModel reads the SLAs in force for a space, workspace or
// organization. It returns nil when the API returns no security model.
func (c *ExtendedGqlClient) GetSecurityModel(ctx context.Context, scopeMrn string) (*SecurityModelPayload, error) {
	var q struct {
		SecurityModel *SecurityModelPayload `graphql:"securityModel(scopeMrn: $scopeMrn)"`
	}
	variables := map[string]interface{}{
		"scopeMrn": mondoov1.String(scopeMrn),
	}

	err := c.Query(ctx, &q, variables)
	if err != nil {
		return nil, err
	}
	return q.SecurityModel, nil
}

// UpdateSecurityModel sets the SLAs of a space or an organization. The API
// merges the input onto the stored SLAs, so a caller that means to replace
// them sends every rating and both enums.
func (c *ExtendedGqlClient) UpdateSecurityModel(ctx context.Context, input mondoov1.UpdateSecurityModelInput) error {
	var mutation struct {
		UpdateSecurityModel struct {
			ScopeMrn string `graphql:"scopeMrn"`
		} `graphql:"updateSecurityModel(input: $input)"`
	}

	tflog.Trace(ctx, "UpdateSecurityModelInput", map[string]interface{}{
		"input": fmt.Sprintf("%+v", input),
	})

	return c.Mutate(ctx, &mutation, input, nil)
}

// ClearSecurityModel removes an organization's SLAs. Clearing an organization
// that sets none is a no-op on the API side.
func (c *ExtendedGqlClient) ClearSecurityModel(ctx context.Context, orgMrn string) error {
	var mutation struct {
		ClearSecurityModel struct {
			ScopeMrn string `graphql:"scopeMrn"`
		} `graphql:"clearSecurityModel(input: $input)"`
	}

	input := ClearSecurityModelInput{
		ScopeMrn: mondoov1.String(orgMrn),
	}

	return c.Mutate(ctx, &mutation, input, nil)
}

// Integration error notification types

// IntegrationErrorNotificationPayload is an integration's failure alert. The
// API never returns the alert's target: a webhook URL works as a secret.
type IntegrationErrorNotificationPayload struct {
	IntegrationMrn string `graphql:"integrationMrn"`
	WorkflowMrn    string `graphql:"workflowMrn"`
	Channel        string `graphql:"channel"`
	Enabled        bool   `graphql:"enabled"`
}

// GetIntegrationErrorNotification reads an integration's failure alert. It
// returns nil when the alert is off.
func (c *ExtendedGqlClient) GetIntegrationErrorNotification(ctx context.Context, integrationMrn string) (*IntegrationErrorNotificationPayload, error) {
	var q struct {
		IntegrationErrorNotification *IntegrationErrorNotificationPayload `graphql:"integrationErrorNotification(integrationMrn: $integrationMrn)"`
	}
	variables := map[string]interface{}{
		"integrationMrn": mondoov1.ID(integrationMrn),
	}
	if err := c.Query(ctx, &q, variables); err != nil {
		return nil, err
	}
	return q.IntegrationErrorNotification, nil
}

// SetIntegrationErrorNotification turns on an integration's failure alert, or
// replaces the one it has.
func (c *ExtendedGqlClient) SetIntegrationErrorNotification(ctx context.Context, input mondoov1.SetIntegrationErrorNotificationInput) (*IntegrationErrorNotificationPayload, error) {
	var mutation struct {
		SetIntegrationErrorNotification IntegrationErrorNotificationPayload `graphql:"setIntegrationErrorNotification(input: $input)"`
	}
	if err := c.Mutate(ctx, &mutation, input, nil); err != nil {
		return nil, err
	}
	return &mutation.SetIntegrationErrorNotification, nil
}

// DeleteIntegrationErrorNotification turns off an integration's failure
// alert. Turning off an alert that is already off succeeds.
func (c *ExtendedGqlClient) DeleteIntegrationErrorNotification(ctx context.Context, integrationMrn string) error {
	var mutation struct {
		DeleteIntegrationErrorNotification bool `graphql:"deleteIntegrationErrorNotification(integrationMrn: $integrationMrn)"`
	}
	variables := map[string]interface{}{
		"integrationMrn": mondoov1.ID(integrationMrn),
	}
	return c.Mutate(ctx, &mutation, nil, variables)
}
