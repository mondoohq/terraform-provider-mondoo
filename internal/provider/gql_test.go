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
