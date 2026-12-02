// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package provider

import (
	"context"
	"fmt"
	"strings"

	mondoov1 "go.mondoo.com/mondoo-go"
)

// Annotation definitions: the asset annotation keys, and the values each
// accepts, that the platform or an organization defines, and how strictly
// they are enforced. mondoo-go does not have these types yet, so the inputs
// and payloads are declared here; the input type names must match the API's.

// platformMrn is the MRN of the Mondoo platform, the scope above every
// organization.
const platformMrn = "//platform.api.mondoo.app"

// AnnotationEnforcementMode values, as the API names them.
const (
	annotationEnforcementModeOff  = "OFF"
	annotationEnforcementModeWarn = "WARN"
	annotationEnforcementModeDrop = "DROP"
	annotationEnforcementModeFail = "FAIL"
)

var annotationEnforcementModes = []string{
	annotationEnforcementModeOff,
	annotationEnforcementModeWarn,
	annotationEnforcementModeDrop,
	annotationEnforcementModeFail,
}

type SetAnnotationDefinitionInput struct {
	ScopeMrn      mondoov1.String    `json:"scopeMrn"`
	Key           mondoov1.String    `json:"key"`
	Description   *mondoov1.String   `json:"description,omitempty"`
	AllowedValues *[]mondoov1.String `json:"allowedValues,omitempty"`
}

type DeleteAnnotationDefinitionInput struct {
	ScopeMrn mondoov1.String `json:"scopeMrn"`
	Key      mondoov1.String `json:"key"`
}

type SetAnnotationEnforcementModeInput struct {
	ScopeMrn mondoov1.String `json:"scopeMrn"`
	Mode     string          `json:"mode"`
}

type AnnotationDefinitionPayload struct {
	Key           string   `graphql:"key"`
	Description   string   `graphql:"description"`
	AllowedValues []string `graphql:"allowedValues"`
	// SYSTEM, PLATFORM or ORGANIZATION.
	Source       string  `graphql:"source"`
	DefinedAtMrn *string `graphql:"definedAtMrn"`
	Shadowed     bool    `graphql:"shadowed"`
}

type AnnotationDefinitionSetPayload struct {
	ScopeMrn                string                        `graphql:"scopeMrn"`
	EnforcementMode         string                        `graphql:"enforcementMode"`
	EnforcementModeSetByMrn *string                       `graphql:"enforcementModeSetByMrn"`
	OwnEnforcementMode      *string                       `graphql:"ownEnforcementMode"`
	Definitions             []AnnotationDefinitionPayload `graphql:"definitions"`
}

// GetAnnotationDefinitions reads the definitions in force at a scope (the
// platform, an organization, a space or a workspace) and its enforcement
// mode.
func (c *ExtendedGqlClient) GetAnnotationDefinitions(ctx context.Context, scopeMrn string) (*AnnotationDefinitionSetPayload, error) {
	var q struct {
		AnnotationDefinitions AnnotationDefinitionSetPayload `graphql:"annotationDefinitions(scopeMrn: $scopeMrn)"`
	}
	variables := map[string]interface{}{
		"scopeMrn": mondoov1.String(scopeMrn),
	}
	if err := c.Query(ctx, &q, variables); err != nil {
		return nil, err
	}
	return &q.AnnotationDefinitions, nil
}

// GetAnnotationDefinition reads the definition scopeMrn owns for key. It
// returns nil when the scope owns none.
func (c *ExtendedGqlClient) GetAnnotationDefinition(ctx context.Context, scopeMrn string, key string) (*AnnotationDefinitionPayload, error) {
	var q struct {
		AnnotationDefinition *AnnotationDefinitionPayload `graphql:"annotationDefinition(scopeMrn: $scopeMrn, key: $key)"`
	}
	variables := map[string]interface{}{
		"scopeMrn": mondoov1.String(scopeMrn),
		"key":      mondoov1.String(key),
	}
	if err := c.Query(ctx, &q, variables); err != nil {
		return nil, err
	}
	return q.AnnotationDefinition, nil
}

// SetAnnotationDefinition creates or replaces one definition. A replace sets
// every field: an omitted description or list of allowed values is cleared.
func (c *ExtendedGqlClient) SetAnnotationDefinition(ctx context.Context, input SetAnnotationDefinitionInput) (*AnnotationDefinitionPayload, error) {
	var m struct {
		SetAnnotationDefinition AnnotationDefinitionPayload `graphql:"setAnnotationDefinition(input: $input)"`
	}
	if err := c.Mutate(ctx, &m, input, nil); err != nil {
		return nil, err
	}
	return &m.SetAnnotationDefinition, nil
}

// DeleteAnnotationDefinition deletes one definition. Deleting one that does
// not exist is not an error.
func (c *ExtendedGqlClient) DeleteAnnotationDefinition(ctx context.Context, scopeMrn string, key string) error {
	var m struct {
		DeleteAnnotationDefinition bool `graphql:"deleteAnnotationDefinition(input: $input)"`
	}
	input := DeleteAnnotationDefinitionInput{
		ScopeMrn: mondoov1.String(scopeMrn),
		Key:      mondoov1.String(key),
	}
	return c.Mutate(ctx, &m, input, nil)
}

// SetAnnotationEnforcementMode sets the enforcement mode of the platform or
// an organization. OFF removes the scope's own mode.
func (c *ExtendedGqlClient) SetAnnotationEnforcementMode(ctx context.Context, scopeMrn string, mode string) (*AnnotationDefinitionSetPayload, error) {
	var m struct {
		SetAnnotationEnforcementMode AnnotationDefinitionSetPayload `graphql:"setAnnotationEnforcementMode(input: $input)"`
	}
	input := SetAnnotationEnforcementModeInput{
		ScopeMrn: mondoov1.String(scopeMrn),
		Mode:     mode,
	}
	if err := c.Mutate(ctx, &m, input, nil); err != nil {
		return nil, err
	}
	return &m.SetAnnotationEnforcementMode, nil
}

// annotationRuleScope checks that scopeMrn can own annotation definitions:
// the platform or an organization.
func annotationRuleScope(scopeMrn string) error {
	if scopeMrn == platformMrn {
		return nil
	}
	id, ok := strings.CutPrefix(scopeMrn, orgPrefix)
	if ok && id != "" && !strings.ContainsAny(id, "/ \t\n") {
		return nil
	}
	return fmt.Errorf("expected the platform MRN (%s) or an organization MRN, such as \"%smy-org-123456\", got %q", platformMrn, orgPrefix, scopeMrn)
}

// splitAnnotationDefinitionImportID splits "<scope_mrn>/<key>". The scope is
// the platform MRN or an organization MRN; the key is everything after it and
// may itself contain slashes.
func splitAnnotationDefinitionImportID(id string) (string, string, error) {
	var scope, key string
	switch {
	case strings.HasPrefix(id, platformMrn+"/"):
		scope, key = platformMrn, strings.TrimPrefix(id, platformMrn+"/")
	case strings.HasPrefix(id, orgPrefix):
		orgID, rest, ok := strings.Cut(strings.TrimPrefix(id, orgPrefix), "/")
		if ok {
			scope, key = orgPrefix+orgID, rest
		}
	}
	if scope == "" || key == "" || annotationRuleScope(scope) != nil {
		return "", "", fmt.Errorf("expected <scope_mrn>/<key>, such as \"%smy-org-123456/environment\" or \"%s/environment\", got %q", orgPrefix, platformMrn, id)
	}
	return scope, key, nil
}
