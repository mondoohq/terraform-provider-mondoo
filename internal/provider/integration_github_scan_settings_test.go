// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	mondoov1 "go.mondoo.com/mondoo-go"
	"go.mondoo.com/mondoo-go/option"
)

// These tests drive mondoo_integration_github over the plugin protocol, so that
// plan modifiers and unknown values behave as they do under Terraform, without a
// Terraform binary or a real API.

const (
	testGithubResourceType = "mondoo_integration_github"
	testGithubSpaceMrn     = "//integration.api.mondoo.app/spaces/hungry-poet-123456/integrations/2Abd08lk860"
)

var githubScanAttributes = []string{"enable_code_scan", "enable_secret_scan", "enable_vuln_scan"}

// fakeGithubAPI holds one integration's scan settings.
type fakeGithubAPI struct {
	code, secret, vuln bool
	deleted            bool
	failReads          bool
	mutations          []map[string]any // the configurationOptions of each create and update
}

func (f *fakeGithubAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var req graphqlRequest
	body, _ := io.ReadAll(r.Body)
	if err := json.Unmarshal(body, &req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	var data any
	switch {
	case strings.Contains(req.Query, "createClientIntegration"), strings.Contains(req.Query, "updateClientIntegrationConfiguration"):
		var input struct {
			ConfigurationOptions struct {
				Github map[string]any `json:"githubConfigurationOptions"`
			} `json:"configurationOptions"`
		}
		if err := json.Unmarshal(req.Variables["input"], &input); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		opts := input.ConfigurationOptions.Github
		f.mutations = append(f.mutations, opts)
		// like an API server that takes an omitted value as false
		f.code, f.secret, f.vuln = opts["enableCodeScan"] == true, opts["enableSecretScan"] == true, opts["enableVulnScan"] == true
		if strings.Contains(req.Query, "createClientIntegration") {
			data = map[string]any{"createClientIntegration": map[string]any{"integration": map[string]any{"mrn": testGithubSpaceMrn, "name": "gh"}}}
		} else {
			data = map[string]any{"updateClientIntegrationConfiguration": map[string]any{"name": "gh"}}
		}
	case strings.Contains(req.Query, "triggerAction"):
		data = map[string]any{"triggerAction": map[string]any{"mrn": testGithubSpaceMrn}}
	case strings.Contains(req.Query, "clientIntegration"):
		if f.failReads {
			_ = json.NewEncoder(w).Encode(map[string]any{"errors": []any{map[string]any{"message": "rpc error: code = Unavailable desc = try again"}}})
			return
		}
		if f.deleted {
			_ = json.NewEncoder(w).Encode(map[string]any{"errors": []any{map[string]any{"message": "rpc error: code = NotFound desc = not found"}}})
			return
		}
		options := map[string]any{}
		integration := map[string]any{"configurationOptions": options}
		if strings.Contains(req.Query, "githubOrganization") { // the query every integration import runs
			integration["mrn"], integration["name"] = testGithubSpaceMrn, "gh"
			options["owner"] = "lunalectric"
		} else {
			options["enableCodeScan"], options["enableSecretScan"], options["enableVulnScan"] = f.code, f.secret, f.vuln
		}
		data = map[string]any{"clientIntegration": map[string]any{"integration": integration}}
	default:
		http.Error(w, "unexpected request: "+req.Query, http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
}

type fakeClientProvider struct {
	provider.Provider
	client *ExtendedGqlClient
}

func (p fakeClientProvider) Configure(_ context.Context, _ provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	resp.ResourceData = p.client
}

type githubHarness struct {
	t      *testing.T
	api    *fakeGithubAPI
	server tfprotov6.ProviderServer
	typ    tftypes.Object
}

func newGithubHarness(t *testing.T, api *fakeGithubAPI) *githubHarness {
	t.Helper()
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	client, err := mondoov1.NewClient(option.WithEndpoint(srv.URL), option.WithoutAuthentication())
	require.NoError(t, err)

	server, err := providerserver.NewProtocol6WithError(fakeClientProvider{New("test")(), &ExtendedGqlClient{Client: client}})()
	require.NoError(t, err)
	schemas, err := server.GetProviderSchema(t.Context(), &tfprotov6.GetProviderSchemaRequest{})
	require.NoError(t, err)

	providerType := schemas.Provider.ValueType()
	configured, err := server.ConfigureProvider(t.Context(), &tfprotov6.ConfigureProviderRequest{
		Config: protocolValue(t, providerType, tftypes.NewValue(providerType, nil)),
	})
	require.NoError(t, err)
	requireNoDiagnostics(t, configured.Diagnostics)

	typ := schemas.ResourceSchemas[testGithubResourceType].ValueType().(tftypes.Object)
	return &githubHarness{t: t, api: api, server: server, typ: typ}
}

func protocolValue(t *testing.T, typ tftypes.Type, v tftypes.Value) *tfprotov6.DynamicValue {
	t.Helper()
	dv, err := tfprotov6.NewDynamicValue(typ, v)
	require.NoError(t, err)
	return &dv
}

func requireNoDiagnostics(t *testing.T, diags []*tfprotov6.Diagnostic) {
	t.Helper()
	for _, d := range diags {
		require.NotEqual(t, tfprotov6.DiagnosticSeverityError, d.Severity, "%s: %s", d.Summary, d.Detail)
	}
}

func (h *githubHarness) attributes(v tftypes.Value) map[string]tftypes.Value {
	h.t.Helper()
	var out map[string]tftypes.Value
	require.NoError(h.t, v.As(&out))
	// As hands out the value's own map; callers change what they get.
	return maps.Clone(out)
}

func (h *githubHarness) value(dv *tfprotov6.DynamicValue) tftypes.Value {
	h.t.Helper()
	v, err := dv.Unmarshal(h.typ)
	require.NoError(h.t, err)
	return v
}

// config is a minimal configuration plus the given scan attributes.
func (h *githubHarness) config(name string, scans map[string]bool) tftypes.Value {
	attrs := map[string]tftypes.Value{}
	for n, typ := range h.typ.AttributeTypes {
		attrs[n] = tftypes.NewValue(typ, nil)
	}
	credentials := h.typ.AttributeTypes["credentials"].(tftypes.Object)
	attrs["space_id"] = tftypes.NewValue(tftypes.String, "hungry-poet-123456")
	attrs["name"] = tftypes.NewValue(tftypes.String, name)
	attrs["owner"] = tftypes.NewValue(tftypes.String, "lunalectric")
	attrs["credentials"] = tftypes.NewValue(credentials, map[string]tftypes.Value{
		"token": tftypes.NewValue(tftypes.String, fakeGithubClassicToken()),
	})
	for n, v := range scans {
		attrs[n] = tftypes.NewValue(tftypes.Bool, v)
	}
	return tftypes.NewValue(h.typ, attrs)
}

// plan is planChange for a change that must not replace the integration.
func (h *githubHarness) plan(prior, config tftypes.Value) tftypes.Value {
	h.t.Helper()
	planned, replace := h.planChange(prior, config)
	require.Empty(h.t, replace, "unexpected replacement")
	return planned
}

// planChange proposes a new state the way Terraform does: the configuration,
// with computed attributes it leaves out taken from the prior state. It also
// returns the attributes that require a replacement.
func (h *githubHarness) planChange(prior, config tftypes.Value) (tftypes.Value, []*tftypes.AttributePath) {
	h.t.Helper()
	proposed := config
	if !prior.IsNull() {
		attrs, priorAttrs := h.attributes(config), h.attributes(prior)
		for _, n := range append([]string{"mrn", "org_id", "force_replace"}, githubScanAttributes...) {
			if attrs[n].IsNull() {
				attrs[n] = priorAttrs[n]
			}
		}
		proposed = tftypes.NewValue(h.typ, attrs)
	}
	resp, err := h.server.PlanResourceChange(h.t.Context(), &tfprotov6.PlanResourceChangeRequest{
		TypeName:         testGithubResourceType,
		PriorState:       protocolValue(h.t, h.typ, prior),
		ProposedNewState: protocolValue(h.t, h.typ, proposed),
		Config:           protocolValue(h.t, h.typ, config),
	})
	require.NoError(h.t, err)
	requireNoDiagnostics(h.t, resp.Diagnostics)
	return h.value(resp.PlannedState), resp.RequiresReplace
}

// changed names the attributes that differ between two values.
func (h *githubHarness) changed(a, b tftypes.Value) []string {
	h.t.Helper()
	var out []string
	other := h.attributes(b)
	for n, v := range h.attributes(a) {
		if !v.Equal(other[n]) {
			out = append(out, n)
		}
	}
	return out
}

// with returns config with one attribute replaced.
func (h *githubHarness) with(config tftypes.Value, name string, value any) tftypes.Value {
	attrs := h.attributes(config)
	attrs[name] = tftypes.NewValue(h.typ.AttributeTypes[name], value)
	return tftypes.NewValue(h.typ, attrs)
}

func (h *githubHarness) importState() tftypes.Value {
	h.t.Helper()
	resp, err := h.server.ImportResourceState(h.t.Context(), &tfprotov6.ImportResourceStateRequest{
		TypeName: testGithubResourceType,
		ID:       testGithubSpaceMrn,
	})
	require.NoError(h.t, err)
	requireNoDiagnostics(h.t, resp.Diagnostics)
	require.Len(h.t, resp.ImportedResources, 1)
	return h.value(resp.ImportedResources[0].State)
}

func requireError(t *testing.T, diags []*tfprotov6.Diagnostic, detail string) {
	t.Helper()
	require.Len(t, diags, 1)
	assert.Equal(t, tfprotov6.DiagnosticSeverityError, diags[0].Severity)
	assert.Contains(t, diags[0].Detail, detail)
}

// apply plans and applies, failing where Terraform would report an
// inconsistent result.
func (h *githubHarness) apply(prior, config tftypes.Value) tftypes.Value {
	h.t.Helper()
	planned := h.plan(prior, config)
	resp, err := h.server.ApplyResourceChange(h.t.Context(), &tfprotov6.ApplyResourceChangeRequest{
		TypeName:     testGithubResourceType,
		PriorState:   protocolValue(h.t, h.typ, prior),
		PlannedState: protocolValue(h.t, h.typ, planned),
		Config:       protocolValue(h.t, h.typ, config),
	})
	require.NoError(h.t, err)
	requireNoDiagnostics(h.t, resp.Diagnostics)
	state := h.value(resp.NewState)
	require.True(h.t, state.IsFullyKnown(), "unknown value after apply")
	after := h.attributes(state)
	for n, v := range h.attributes(planned) {
		if v.IsFullyKnown() {
			assert.True(h.t, v.Equal(after[n]), "inconsistent result after apply: %s was %s, now %s", n, v, after[n])
		}
	}
	return state
}

func (h *githubHarness) read(state tftypes.Value) tftypes.Value {
	h.t.Helper()
	resp, err := h.server.ReadResource(h.t.Context(), &tfprotov6.ReadResourceRequest{
		TypeName:     testGithubResourceType,
		CurrentState: protocolValue(h.t, h.typ, state),
	})
	require.NoError(h.t, err)
	requireNoDiagnostics(h.t, resp.Diagnostics)
	return h.value(resp.NewState)
}

// scans returns the three settings as stored in state; nil is null.
func (h *githubHarness) scans(state tftypes.Value) []any {
	h.t.Helper()
	attrs := h.attributes(state)
	var out []any
	for _, n := range githubScanAttributes {
		if attrs[n].IsNull() {
			out = append(out, nil)
			continue
		}
		var b bool
		require.NoError(h.t, attrs[n].As(&b))
		out = append(out, b)
	}
	return out
}

func (h *githubHarness) sent() []any {
	h.t.Helper()
	require.NotEmpty(h.t, h.api.mutations)
	last := h.api.mutations[len(h.api.mutations)-1]
	return []any{last["enableCodeScan"], last["enableSecretScan"], last["enableVulnScan"]}
}

func (h *githubHarness) none() tftypes.Value { return tftypes.NewValue(h.typ, nil) }

// legacy turns a state into one written before the scan attributes existed.
func (h *githubHarness) legacy(state tftypes.Value) tftypes.Value {
	attrs := h.attributes(state)
	for _, n := range githubScanAttributes {
		attrs[n] = tftypes.NewValue(tftypes.Bool, nil)
	}
	return tftypes.NewValue(h.typ, attrs)
}

func TestGithubScanSettingsCreate(t *testing.T) {
	t.Run("set", func(t *testing.T) {
		h := newGithubHarness(t, &fakeGithubAPI{})
		state := h.apply(h.none(), h.config("gh", map[string]bool{"enable_code_scan": true, "enable_vuln_scan": true}))
		assert.Equal(t, []any{true, false, true}, h.sent())
		assert.Equal(t, []any{true, false, true}, h.scans(state))
	})
	t.Run("unset is off", func(t *testing.T) {
		h := newGithubHarness(t, &fakeGithubAPI{})
		state := h.apply(h.none(), h.config("gh", nil))
		assert.Equal(t, []any{false, false, false}, h.sent())
		assert.Equal(t, []any{false, false, false}, h.scans(state))
	})
}

func TestGithubScanSettingsUpdate(t *testing.T) {
	t.Run("unset keeps scans enabled outside Terraform", func(t *testing.T) {
		h := newGithubHarness(t, &fakeGithubAPI{})
		state := h.apply(h.none(), h.config("gh", nil))

		h.api.code, h.api.secret, h.api.vuln = true, true, true
		state = h.read(state)
		assert.True(t, h.plan(state, h.config("gh", nil)).Equal(state), "no diff after refresh")

		state = h.apply(state, h.config("renamed", nil))
		assert.Equal(t, []any{true, true, true}, h.sent())
		assert.Equal(t, []any{true, true, true}, h.scans(state))
	})

	t.Run("sends what is stored now, not what was last read", func(t *testing.T) {
		h := newGithubHarness(t, &fakeGithubAPI{})
		state := h.apply(h.none(), h.config("gh", nil))

		h.api.secret = true // changed after the refresh, as with -refresh=false
		state = h.apply(state, h.config("renamed", nil))
		assert.Equal(t, []any{false, true, false}, h.sent())
		assert.Equal(t, []any{false, true, false}, h.scans(h.read(state)))
	})

	t.Run("explicit false turns a scan off and leaves the others", func(t *testing.T) {
		h := newGithubHarness(t, &fakeGithubAPI{})
		state := h.apply(h.none(), h.config("gh", nil))
		h.api.code, h.api.secret, h.api.vuln = true, true, true

		state = h.apply(h.read(state), h.config("gh", map[string]bool{"enable_secret_scan": false}))
		assert.Equal(t, []any{true, false, true}, h.sent())
		assert.Equal(t, []any{true, false, true}, h.scans(state))
	})

	t.Run("a configured scan turned off elsewhere is turned on again", func(t *testing.T) {
		h := newGithubHarness(t, &fakeGithubAPI{})
		config := h.config("gh", map[string]bool{"enable_vuln_scan": true})
		state := h.apply(h.none(), config)

		h.api.vuln = false
		state = h.read(state)
		assert.False(t, h.plan(state, config).Equal(state))
		h.apply(state, config)
		assert.True(t, h.api.vuln)
	})
}

func TestGithubScanSettingsLegacyState(t *testing.T) {
	setup := func(t *testing.T) (*githubHarness, tftypes.Value) {
		h := newGithubHarness(t, &fakeGithubAPI{})
		state := h.legacy(h.apply(h.none(), h.config("gh", nil)))
		h.api.code, h.api.secret, h.api.vuln = true, true, true
		return h, state
	}

	t.Run("refresh fills the values without a diff", func(t *testing.T) {
		h, state := setup(t)
		state = h.read(state)
		assert.Equal(t, []any{true, true, true}, h.scans(state))
		assert.True(t, h.plan(state, h.config("gh", nil)).Equal(state))
	})

	t.Run("update without refresh", func(t *testing.T) {
		h, state := setup(t)
		state = h.apply(state, h.config("renamed", nil))
		assert.Equal(t, []any{true, true, true}, h.sent())
		assert.Equal(t, []any{true, true, true}, h.scans(state))
	})
}

func TestGithubScanSettingsImport(t *testing.T) {
	h := newGithubHarness(t, &fakeGithubAPI{code: true, vuln: true})
	state := h.importState()
	assert.Equal(t, []any{true, false, true}, h.scans(state))

	state = h.read(state)
	config := h.config("gh", nil)
	planned := h.plan(state, config)
	// An import cannot read the token, and fills optional settings the minimal
	// configuration leaves out. Those update in place; nothing else changes.
	assert.ElementsMatch(t,
		[]string{"credentials", "discovery", "repository", "repository_allow_list", "repository_deny_list"},
		h.changed(state, planned))

	h.apply(state, config)
	assert.Equal(t, []any{true, false, true}, h.sent())
}

func TestGithubForceReplace(t *testing.T) {
	h := newGithubHarness(t, &fakeGithubAPI{})
	state := h.apply(h.none(), h.config("gh", nil))

	t.Run("state without it is filled by a refresh", func(t *testing.T) {
		old := h.with(state, "force_replace", nil)
		assert.True(t, h.read(old).Equal(state))
	})

	t.Run("setting it replaces", func(t *testing.T) {
		_, replace := h.planChange(state, h.with(h.config("gh", nil), "force_replace", true))
		assert.NotEmpty(t, replace)
	})

	t.Run("a new token does not replace", func(t *testing.T) {
		config := h.config("gh", nil)
		token := "gh" + "p_" + strings.Repeat("B", 36)
		credentials := h.typ.AttributeTypes["credentials"].(tftypes.Object)
		config = h.with(config, "credentials", map[string]tftypes.Value{
			"token": tftypes.NewValue(credentials.AttributeTypes["token"], token),
		})
		h.apply(state, config)
		assert.Equal(t, token, h.api.mutations[len(h.api.mutations)-1]["token"])
	})
}

func TestGithubScanSettingsRemovedFromConfig(t *testing.T) {
	for _, value := range []bool{true, false} {
		t.Run(fmt.Sprint(value), func(t *testing.T) {
			h := newGithubHarness(t, &fakeGithubAPI{})
			state := h.apply(h.none(), h.config("gh", map[string]bool{"enable_secret_scan": value}))

			state = h.read(state)
			assert.True(t, h.plan(state, h.config("gh", nil)).Equal(state), "no diff")

			state = h.apply(state, h.config("renamed", nil))
			assert.Equal(t, []any{false, value, false}, h.sent())
			assert.Equal(t, []any{false, value, false}, h.scans(state))
		})
	}
}

func TestGithubScanSettingsUnknownAtPlan(t *testing.T) {
	unknown := func(h *githubHarness, config tftypes.Value) tftypes.Value {
		return h.with(config, "enable_code_scan", tftypes.UnknownValue)
	}
	assertUnknown := func(h *githubHarness, planned tftypes.Value) {
		assert.False(t, h.attributes(planned)["enable_code_scan"].IsKnown())
	}

	h := newGithubHarness(t, &fakeGithubAPI{})
	assertUnknown(h, h.plan(h.none(), unknown(h, h.config("gh", nil))))
	state := h.apply(h.none(), h.config("gh", map[string]bool{"enable_code_scan": true}))

	h.api.vuln = true
	state = h.read(state)
	assertUnknown(h, h.plan(state, unknown(h, h.config("gh", nil))))
	assert.Len(t, h.api.mutations, 1, "planning sends nothing")

	state = h.apply(state, h.config("gh", map[string]bool{"enable_code_scan": false}))
	assert.Equal(t, []any{false, false, true}, h.sent())
	assert.Equal(t, []any{false, false, true}, h.scans(state))
}

func TestGithubScanSettingsReadFailures(t *testing.T) {
	setup := func(t *testing.T) (*githubHarness, tftypes.Value) {
		h := newGithubHarness(t, &fakeGithubAPI{})
		state := h.apply(h.none(), h.config("gh", nil))
		h.api.failReads = true
		return h, state
	}

	t.Run("an update is not sent", func(t *testing.T) {
		h, state := setup(t)
		config := h.config("renamed", nil)
		planned := h.plan(state, config)
		resp, err := h.server.ApplyResourceChange(t.Context(), &tfprotov6.ApplyResourceChangeRequest{
			TypeName:     testGithubResourceType,
			PriorState:   protocolValue(t, h.typ, state),
			PlannedState: protocolValue(t, h.typ, planned),
			Config:       protocolValue(t, h.typ, config),
		})
		require.NoError(t, err)
		requireError(t, resp.Diagnostics, "before updating it")
		assert.Len(t, h.api.mutations, 1, "only the create")
		assert.True(t, h.value(resp.NewState).Equal(state))
	})

	t.Run("a refresh keeps the state", func(t *testing.T) {
		h, state := setup(t)
		resp, err := h.server.ReadResource(t.Context(), &tfprotov6.ReadResourceRequest{
			TypeName:     testGithubResourceType,
			CurrentState: protocolValue(t, h.typ, state),
		})
		require.NoError(t, err)
		requireError(t, resp.Diagnostics, "Unavailable")
		require.NotNil(t, resp.NewState)
		assert.True(t, h.value(resp.NewState).Equal(state))
	})
}

func TestGithubReadRemovesDeletedIntegration(t *testing.T) {
	h := newGithubHarness(t, &fakeGithubAPI{})
	state := h.apply(h.none(), h.config("gh", nil))
	h.api.deleted = true
	assert.True(t, h.read(state).IsNull())
}

func TestGetGithubScanSettingsRequest(t *testing.T) {
	c, got := newGraphqlTestClient(t, `{"data":{"clientIntegration":{"integration":{"configurationOptions":{
		"enableCodeScan":true,"enableSecretScan":false,"enableVulnScan":true}}}}}`)

	s, err := c.getGithubScanSettings(context.Background(), testGithubSpaceMrn)
	require.NoError(t, err)
	assert.Equal(t,
		`query($mrn:String!){clientIntegration(input: {mrn: $mrn}){integration{configurationOptions{... on GithubConfigurationOptions{enableCodeScan,enableSecretScan,enableVulnScan}}}}}`,
		got.Query)
	assert.Equal(t, githubScanSettings{EnableCodeScan: true, EnableVulnScan: true}, s)
}
