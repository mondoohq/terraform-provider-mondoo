// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	mondoov1 "go.mondoo.com/mondoo-go"
	"go.mondoo.com/mondoo-go/option"
)

func TestIsValidIntegrationMrn(t *testing.T) {
	tests := []struct {
		name     string
		mrn      string
		expected bool
	}{
		{
			name:     "valid space-scoped integration MRN",
			mrn:      "//integration.api.mondoo.app/spaces/my-space-123/integrations/abc-def-456",
			expected: true,
		},
		{
			name:     "valid org-scoped integration MRN",
			mrn:      "//integration.api.mondoo.app/organizations/my-org-789/integrations/abc-def-456",
			expected: true,
		},
		{
			name:     "valid space-scoped AWS integration MRN",
			mrn:      "//integration.api.mondoo.app/spaces/my-space-123/aws/3KzdSxbWemWpKABpVJE2PJZ5xpM",
			expected: true,
		},
		{
			name:     "valid org-scoped AWS integration MRN",
			mrn:      "//integration.api.mondoo.app/organizations/my-org-789/aws/3KzdSxbWemWpKABpVJE2PJZ5xpM",
			expected: true,
		},
		{
			name:     "valid platform-scoped integration MRN",
			mrn:      "//integration.api.mondoo.app/integrations/abc-def-456",
			expected: true,
		},
		{
			name:     "invalid: wrong domain",
			mrn:      "//captain.api.mondoo.app/spaces/my-space/integrations/abc",
			expected: false,
		},
		{
			name:     "invalid: missing integrations segment",
			mrn:      "//integration.api.mondoo.app/spaces/my-space",
			expected: false,
		},
		{
			name:     "invalid: empty string",
			mrn:      "",
			expected: false,
		},
		{
			name:     "invalid: random string",
			mrn:      "not-an-mrn",
			expected: false,
		},
		{
			name:     "invalid: trailing slash",
			mrn:      "//integration.api.mondoo.app/spaces/my-space/integrations/abc/",
			expected: false,
		},
		{
			name:     "invalid: unknown scope type",
			mrn:      "//integration.api.mondoo.app/workspaces/ws-123/integrations/abc",
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, IsValidIntegrationMrn(tt.mrn))
		})
	}
}

func TestIsValidPlatformIntegrationMrn(t *testing.T) {
	tests := []struct {
		name     string
		mrn      string
		expected bool
	}{
		{
			name:     "valid platform integration MRN",
			mrn:      "//integration.api.mondoo.app/integrations/abc-def-456",
			expected: true,
		},
		{
			name:     "invalid: space-scoped is not platform",
			mrn:      "//integration.api.mondoo.app/spaces/my-space/integrations/abc",
			expected: false,
		},
		{
			name:     "invalid: org-scoped is not platform",
			mrn:      "//integration.api.mondoo.app/organizations/my-org/integrations/abc",
			expected: false,
		},
		{
			name:     "invalid: empty string",
			mrn:      "",
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, IsValidPlatformIntegrationMrn(tt.mrn))
		})
	}
}

func TestIntegration_ScopeMRN(t *testing.T) {
	tests := []struct {
		name     string
		mrn      string
		expected string
	}{
		{
			name:     "space-scoped integration",
			mrn:      "//integration.api.mondoo.app/spaces/my-space-123/integrations/int-456",
			expected: "//captain.api.mondoo.app/spaces/my-space-123",
		},
		{
			name:     "org-scoped integration",
			mrn:      "//integration.api.mondoo.app/organizations/my-org-789/integrations/int-456",
			expected: "//captain.api.mondoo.app/organizations/my-org-789",
		},
		{
			name:     "space-scoped AWS integration",
			mrn:      "//integration.api.mondoo.app/spaces/my-space-123/aws/3KzdSxbWemWpKABpVJE2PJZ5xpM",
			expected: "//captain.api.mondoo.app/spaces/my-space-123",
		},
		{
			name:     "org-scoped AWS integration",
			mrn:      "//integration.api.mondoo.app/organizations/my-org-789/aws/3KzdSxbWemWpKABpVJE2PJZ5xpM",
			expected: "//captain.api.mondoo.app/organizations/my-org-789",
		},
		{
			name:     "platform-scoped integration",
			mrn:      "//integration.api.mondoo.app/integrations/int-456",
			expected: "//platform.api.mondoo.app",
		},
		{
			name:     "invalid MRN returns empty",
			mrn:      "not-an-mrn",
			expected: "",
		},
		{
			name:     "empty MRN returns empty",
			mrn:      "",
			expected: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			integration := Integration{Mrn: tt.mrn}
			assert.Equal(t, tt.expected, integration.ScopeMRN())
		})
	}
}

func TestIntegration_IsSpaceScoped(t *testing.T) {
	tests := []struct {
		name     string
		mrn      string
		expected bool
	}{
		{
			name:     "space-scoped",
			mrn:      "//integration.api.mondoo.app/spaces/my-space/integrations/abc",
			expected: true,
		},
		{
			name:     "org-scoped",
			mrn:      "//integration.api.mondoo.app/organizations/my-org/integrations/abc",
			expected: false,
		},
		{
			name:     "platform-scoped",
			mrn:      "//integration.api.mondoo.app/integrations/abc",
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			integration := Integration{Mrn: tt.mrn}
			assert.Equal(t, tt.expected, integration.IsSpaceScoped())
		})
	}
}

// assetsPage is one page of the assets query: the assets' names, and the
// cursor of the next page ("" for the last page).
type assetsPage struct {
	names []string
	next  string
}

// newAssetsTestClient serves pages by the request's `after` cursor ("" for
// the first request) and records every request.
func newAssetsTestClient(t *testing.T, total int, pages map[string]assetsPage) (*ExtendedGqlClient, *[]graphqlRequest) {
	t.Helper()
	var requests []graphqlRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var req graphqlRequest
		if err := json.Unmarshal(body, &req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		requests = append(requests, req)

		after := ""
		if raw, ok := req.Variables["after"]; ok && string(raw) != "null" {
			if err := json.Unmarshal(raw, &after); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
		}
		page, ok := pages[after]
		if !ok {
			http.Error(w, "unknown cursor "+after, http.StatusBadRequest)
			return
		}
		edges := make([]string, len(page.names))
		for i, name := range page.names {
			edges[i] = fmt.Sprintf(`{"cursor":"c-%s","node":{"mrn":"//assets.api.mondoo.app/spaces/s/assets/%s","name":%q}}`, name, name, name)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"data":{"assets":{"totalCount":%d,"edges":[%s],"pageInfo":{"endCursor":%q,"hasNextPage":%t}}}}`,
			total, strings.Join(edges, ","), page.next, page.next != "")
	}))
	t.Cleanup(srv.Close)

	client, err := mondoov1.NewClient(option.WithEndpoint(srv.URL), option.WithoutAuthentication())
	require.NoError(t, err)
	return &ExtendedGqlClient{Client: client}, &requests
}

// Synthetic: a space with more assets than one page holds. The API returns 25
// assets when `first` is not set, so a space with more than 25 assets lost the
// rest.
func TestGetAssetsReadsEveryPage(t *testing.T) {
	c, requests := newAssetsTestClient(t, 3, map[string]assetsPage{
		"":   {names: []string{"a", "b"}, next: "c2"},
		"c2": {names: []string{"c"}},
	})

	got, err := c.GetAssets(context.Background(), "//captain.api.mondoo.app/spaces/s")
	require.NoError(t, err)

	names := []string{}
	for _, e := range got.Edges {
		names = append(names, e.Node.Name)
	}
	assert.Equal(t, []string{"a", "b", "c"}, names)
	assert.Equal(t, 3, got.TotalCount)

	require.Len(t, *requests, 2)
	assert.JSONEq(t, `100`, string((*requests)[0].Variables["first"]))
	assert.JSONEq(t, `null`, string((*requests)[0].Variables["after"]))
	assert.JSONEq(t, `"c2"`, string((*requests)[1].Variables["after"]))
}

// Synthetic: a next page without a new cursor fails instead of looping.
func TestGetAssetsStopsOnRepeatedCursor(t *testing.T) {
	c, requests := newAssetsTestClient(t, 5, map[string]assetsPage{
		"":   {names: []string{"a"}, next: "c1"},
		"c1": {names: []string{"b"}, next: "c1"},
	})

	_, err := c.GetAssets(context.Background(), "//captain.api.mondoo.app/spaces/s")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "after 2 of 5 assets")
	assert.Len(t, *requests, 2)
}

// newContentTestClient answers the content query with the given body and
// records every request.
func newContentTestClient(t *testing.T, body string) (*ExtendedGqlClient, *[]graphqlRequest) {
	t.Helper()
	var requests []graphqlRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var req graphqlRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		requests = append(requests, req)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)

	client, err := mondoov1.NewClient(option.WithEndpoint(srv.URL), option.WithoutAuthentication())
	require.NoError(t, err)
	return &ExtendedGqlClient{Client: client}, &requests
}

const testSpaceMrn = "//captain.api.mondoo.app/spaces/s"

// The content query reports risk-factors like any other assigned policy.
// activePolicies leaves it out, so Read reported a space that assigns it as
// disabled on every plan.
func TestGetContentAssignments(t *testing.T) {
	c, requests := newContentTestClient(t, `{"data":{"content":{"edges":[
		{"node":{"mrn":"//policy.api.mondoo.app/policies/risk-factors","assigned":true,"action":"ACTIVE","assignedScope":"//captain.api.mondoo.app/spaces/s"}},
		{"node":{"mrn":"//policy.api.mondoo.app/policies/preview","assigned":true,"action":"IGNORE","assignedScope":"//captain.api.mondoo.app/spaces/s"}},
		{"node":{"mrn":"//policy.api.mondoo.app/policies/unassigned","assigned":false,"action":null,"assignedScope":null}}
	],"pageInfo":{"endCursor":"","hasNextPage":false}}}}`)

	mrns := []string{
		"//policy.api.mondoo.app/policies/risk-factors",
		"//policy.api.mondoo.app/policies/preview",
		"//policy.api.mondoo.app/policies/unassigned",
	}
	got, err := c.GetContentAssignments(context.Background(), testSpaceMrn, mrns)
	require.NoError(t, err)
	assert.Equal(t, map[string]contentAssignment{
		"//policy.api.mondoo.app/policies/risk-factors": {Action: "ACTIVE", AssignedScope: testSpaceMrn},
		"//policy.api.mondoo.app/policies/preview":      {Action: "IGNORE", AssignedScope: testSpaceMrn},
	}, got)

	require.Len(t, *requests, 1)
	var input struct {
		ScopeMrn    string   `json:"scopeMrn"`
		CatalogType string   `json:"catalogType"`
		ContentMrns []string `json:"contentMrns"`
		Limit       int      `json:"limit"`
	}
	require.NoError(t, json.Unmarshal((*requests)[0].Variables["input"], &input))
	assert.Equal(t, testSpaceMrn, input.ScopeMrn)
	assert.Equal(t, "ALL", input.CatalogType)
	assert.Equal(t, mrns, input.ContentMrns)
	assert.Equal(t, 3, input.Limit)
}

func TestGetContentAssignmentsNoMrns(t *testing.T) {
	c, requests := newContentTestClient(t, `{"data":{"content":{"edges":[],"pageInfo":{"endCursor":"","hasNextPage":false}}}}`)
	got, err := c.GetContentAssignments(context.Background(), testSpaceMrn, nil)
	require.NoError(t, err)
	assert.Empty(t, got)
	assert.Empty(t, *requests, "no query without MRNs")
}

func TestGetContentAssignmentsStopsOnRepeatedCursor(t *testing.T) {
	c, requests := newContentTestClient(t, `{"data":{"content":{"edges":[],"pageInfo":{"endCursor":"c1","hasNextPage":true}}}}`)
	_, err := c.GetContentAssignments(context.Background(), testSpaceMrn, []string{"//policy.api.mondoo.app/policies/a"})
	require.Error(t, err)
	assert.Len(t, *requests, 2)
}

func TestReadAssignmentState(t *testing.T) {
	const org = "//captain.api.mondoo.app/organizations/o"
	assignments := map[string]contentAssignment{
		"active":       {Action: "ACTIVE", AssignedScope: testSpaceMrn},
		"preview":      {Action: "IGNORE", AssignedScope: testSpaceMrn},
		"inherited":    {Action: "ACTIVE", AssignedScope: org},
		"risk-factors": {Action: "ACTIVE", AssignedScope: testSpaceMrn},
	}
	cases := []struct {
		name       string
		configured string
		mrns       []string
		want       string
	}{
		{name: "all enabled", configured: "enabled", mrns: []string{"active", "risk-factors"}, want: "enabled"},
		{name: "one not assigned", configured: "enabled", mrns: []string{"active", "missing"}, want: "disabled"},
		{name: "one in preview", configured: "enabled", mrns: []string{"preview", "active"}, want: "preview"},
		{name: "preview as configured", configured: "preview", mrns: []string{"preview"}, want: "preview"},
		{name: "disabled and absent", configured: "disabled", mrns: []string{"missing"}, want: "disabled"},
		{name: "disabled but assigned", configured: "disabled", mrns: []string{"missing", "active"}, want: "enabled"},
		// Assigned by the organization, not by the space: as before, the space
		// does not assign it.
		{name: "inherited counts as not assigned here", configured: "enabled", mrns: []string{"inherited"}, want: "disabled"},
		{name: "no entries", configured: "enabled", mrns: nil, want: "enabled"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, readAssignmentState(tc.configured, tc.mrns, assignments, testSpaceMrn))
		})
	}
}
