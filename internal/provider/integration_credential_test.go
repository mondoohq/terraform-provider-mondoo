// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	mondoov1 "go.mondoo.com/mondoo-go"
	"go.mondoo.com/mondoo-go/option"

	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
)

func TestIntegrationCredentialMrn(t *testing.T) {
	for name, tc := range map[string]struct{ credentials, want string }{
		"stored credential": {`[{"purpose":"other","mrn":"other-mrn"},{"purpose":"default","mrn":"default-mrn"}]`, "default-mrn"},
		"own secret":        {`[]`, ""},
		"null":              {`null`, ""},
	} {
		t.Run(name, func(t *testing.T) {
			c, got := newGraphqlTestClient(t, `{"data":{"clientIntegration":{"integration":{"mrn":"integration-mrn","credentials":`+tc.credentials+`}}}}`)
			integration, err := c.GetClientIntegration(context.Background(), "integration-mrn")
			require.NoError(t, err)
			assert.Equal(t, tc.want, integration.CredentialMrn())
			assert.Contains(t, got.Query, "credentials{purpose,mrn}")
		})
	}
}

// integrationCredentialCase is an integration that accepts a stored credential.
type integrationCredentialCase struct {
	name       string // mondoo_integration_<name>
	new        func() fwresource.Resource
	credential integrationCredential
	options    string // field of ClientIntegrationConfigurationInput
	secretKey  string // field of the options that has the inline secret
	config     string // what the integration needs with either credential
	owned      string // values that a stored credential has too
	inline     string // the inline secret, with %s in place of its value
	secret     string
	stored     string // attributes of the mondoo_credential_* resource
}

const testPlaceholderKey = `{"type":"service_account","project_id":"example","client_email":"mondoo@example.iam.gserviceaccount.com","private_key":"placeholder"}`

func integrationCredentialCases() []integrationCredentialCase {
	return []integrationCredentialCase{
		{
			name: "okta", new: NewIntegrationOktaResource, credential: integrationOktaCredential,
			options: "oktaConfigurationOptions", secretKey: "token",
			owned:  `organization = "dev-123456.okta.com"`,
			inline: `token = %s`, secret: "placeholder-1",
			stored: "domain = \"dev-123456.okta.com\"\napi_token = \"placeholder\"",
		},
		{
			name: "google_workspace", new: NewIntegrationGoogleWorkspaceResource, credential: integrationGoogleWorkspaceCredential,
			options: "googleWorkspaceConfigurationOptions", secretKey: "serviceAccount",
			config: "customer_id = \"C0123\"\nimpersonated_user_email = \"admin@example.com\"",
			inline: `service_account = %s`, secret: testPlaceholderKey,
			stored: fmt.Sprintf("credentials_json = %q", testPlaceholderKey),
		},
		{
			name: "azure_devops", new: NewIntegrationAzureDevopsResource, credential: integrationAzureDevopsCredential,
			options: "azureDevopsConfigurationOptions", secretKey: "clientSecret",
			config: "auto_close_tickets = false\nauto_create_tickets = false\norganization_url = \"https://dev.azure.com/tf-acc\"",
			owned: "tenant_id = \"00000000-0000-0000-0000-000000000000\"\n" +
				"service_principal_id = \"11111111-1111-1111-1111-111111111111\"",
			inline: `client_secret = %s`, secret: "placeholder-1",
			stored: "tenant_id = \"00000000-0000-0000-0000-000000000000\"\n" +
				"client_id = \"11111111-1111-1111-1111-111111111111\"\nclient_secret = \"placeholder\"",
		},
		{
			name: "slack", new: NewIntegrationSlackResource, credential: integrationSlackCredential,
			options: "slackConfigurationOptions", secretKey: "slackToken",
			inline: `slack_token = %s`, secret: "xoxa-1234567890abc",
			stored: `bot_token = "placeholder"`,
		},
		{
			name: "shodan", new: NewIntegrationShodanResource, credential: integrationShodanCredential,
			options: "shodanConfigurationOptions", secretKey: "token",
			config: `targets = ["8.8.8.8"]`,
			inline: "credentials = {\n token = %s\n}", secret: "placeholder-1",
			stored: `api_key = "placeholder"`,
		},
		{
			name: "github", new: NewIntegrationGithubResource, credential: integrationGithubCredential,
			options: "githubConfigurationOptions", secretKey: "token",
			config: `owner = "lunalectric"`,
			inline: "credentials = {\n token = %s\n}", secret: fakeGithubClassicToken(),
			stored: `token = "placeholder"`,
		},
		{
			name: "gitlab", new: NewIntegrationGitlabResource, credential: integrationGitlabCredential,
			options: "gitlabConfigurationOptions", secretKey: "token",
			owned:  `base_url = "https://gitlab.example.com"`,
			inline: "credentials = {\n token = %s\n}", secret: "placeholder-1",
			stored: "token = \"placeholder\"\nbase_url = \"https://gitlab.example.com\"",
		},
	}
}

func (c integrationCredentialCase) address() string {
	return "mondoo_integration_" + c.name + ".test"
}

func (c integrationCredentialCase) credentialAddress(name string) string {
	return "mondoo_credential_" + c.credential.resources[0] + "." + name
}

func (c integrationCredentialCase) integration(attributes ...string) string {
	return fmt.Sprintf("resource \"mondoo_integration_%s\" \"test\" {\nname = \"credential-test\"\n%s\n%s\n}\n",
		c.name, c.config, strings.Join(attributes, "\n"))
}

func (c integrationCredentialCase) inlineSecret(expression string) string {
	return fmt.Sprintf(c.inline, expression)
}

func (c integrationCredentialCase) withInlineSecret() string {
	return c.integration(c.owned, c.inlineSecret(fmt.Sprintf("%q", c.secret)))
}

// storedCredential returns the configuration of a credential, and the
// attribute that references it.
func (c integrationCredentialCase) storedCredential(name string) (config, ref string) {
	return fmt.Sprintf("resource \"mondoo_credential_%s\" %q {\nname = \"credential-test-%s-%s\"\n%s\n}\n", c.credential.resources[0], name, c.name, name, c.stored),
		"credential_mrn = " + c.credentialAddress(name) + ".mrn"
}

func (c integrationCredentialCase) withStoredCredential(name string) string {
	config, ref := c.storedCredential(name)
	return config + c.integration(ref)
}

// fakeIntegrationAPI adds integrations to fakeCredentialAPI. Like the real API,
// it stores an inline secret as a credential of its own (minted), writes a new
// inline secret into the credential in use, and refuses to switch an
// integration that keeps its secret itself.
type fakeIntegrationAPI struct {
	*fakeCredentialAPI
	integrations sync.Mutex
	noMint       bool
	failReads    bool
	created      int
	inUse        map[string]string           // integration to credential
	overwritten  []string                    // credentials that an inline secret was written into
	requests     []map[string]map[string]any // configuration options received
}

var fakeSecretKeys = []string{"token", "serviceAccount", "clientSecret", "slackToken"}

func (f *fakeIntegrationAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	var req graphqlRequest
	var input struct {
		Mrn, ScopeMrn        string
		ConfigurationOptions map[string]map[string]any
	}
	if err := json.Unmarshal(body, &req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if credentialOperation.MatchString(req.Query) {
		r.Body = io.NopCloser(bytes.NewReader(body))
		f.fakeCredentialAPI.ServeHTTP(w, r)
		return
	}
	if raw, ok := req.Variables["input"]; ok {
		if err := json.Unmarshal(raw, &input); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}

	f.integrations.Lock()
	defer f.integrations.Unlock()
	w.Header().Set("Content-Type", "application/json")
	fail := func(message string) {
		_ = json.NewEncoder(w).Encode(map[string]any{"errors": []any{map[string]any{"message": message}}})
	}
	answer := func(operation string, data map[string]any) {
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{operation: data}})
	}

	var ref, secret string
	for _, options := range input.ConfigurationOptions {
		ref, _ = options["credentialMrn"].(string)
		for _, key := range fakeSecretKeys {
			if v, _ := options[key].(string); v != "" {
				secret = v
			}
		}
		f.requests = append(f.requests, input.ConfigurationOptions)
	}
	if ref != "" && secret != "" {
		fail("mutually exclusive")
		return
	}

	switch {
	case strings.Contains(req.Query, "createClientIntegration("):
		if ref == "" && secret == "" {
			fail("a credential is required")
			return
		}
		f.created++
		mrn := fmt.Sprintf("//integration.api.mondoo.app/spaces/%s/integrations/i%d", fakeCredentialSpace, f.created)
		if ref == "" && !f.noMint {
			ref = "minted-" + mrn
		}
		f.inUse[mrn] = ref
		answer("createClientIntegration", map[string]any{"integration": map[string]any{"mrn": mrn, "name": "credential-test"}})
	case strings.Contains(req.Query, "updateClientIntegrationConfiguration("):
		current := f.inUse[input.Mrn]
		switch {
		case ref != "" && current == "":
			fail("a separate migration")
			return
		case ref != "":
			f.inUse[input.Mrn] = ref
		case secret != "" && current != "":
			f.overwritten = append(f.overwritten, current)
		}
		answer("updateClientIntegrationConfiguration", map[string]any{"name": "credential-test"})
	case strings.Contains(req.Query, "deleteClientIntegration("):
		delete(f.inUse, input.Mrn)
		answer("deleteClientIntegration", map[string]any{"mrn": input.Mrn})
	case strings.Contains(req.Query, "triggerAction("):
		answer("triggerAction", map[string]any{"mrn": "mrn"})
	case strings.Contains(req.Query, "clientIntegration("):
		var mrn string
		_ = json.Unmarshal(req.Variables["mrn"], &mrn)
		asksCredentials := strings.Contains(req.Query, "credentials{")
		if f.failReads && asksCredentials {
			fail("try again")
			return
		}
		integration := map[string]any{"configurationOptions": map[string]any{}}
		if asksCredentials {
			credentials := []any{}
			if inUse := f.inUse[mrn]; inUse != "" {
				credentials = append(credentials, map[string]any{"purpose": "default", "mrn": inUse})
			}
			integration["mrn"], integration["name"], integration["credentials"] = mrn, "credential-test", credentials
		}
		answer("clientIntegration", map[string]any{"integration": integration})
	default:
		fail("unexpected request: " + req.Query)
	}
}

// lastRequest returns the options of the last create or update.
func (f *fakeIntegrationAPI) lastRequest(options string) map[string]any {
	f.integrations.Lock()
	defer f.integrations.Unlock()
	if len(f.requests) == 0 {
		return nil
	}
	return f.requests[len(f.requests)-1][options]
}

// planRecorder collects the warnings of every plan, which terraform-plugin-testing
// has no check for.
type planRecorder struct {
	mu       sync.Mutex
	warnings []string
}

func (p *planRecorder) take() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	warnings := p.warnings
	p.warnings = nil
	return warnings
}

type recordingServer struct {
	tfprotov6.ProviderServer
	recorder *planRecorder
}

func (s recordingServer) PlanResourceChange(ctx context.Context, req *tfprotov6.PlanResourceChangeRequest) (*tfprotov6.PlanResourceChangeResponse, error) {
	resp, err := s.ProviderServer.PlanResourceChange(ctx, req)
	if resp != nil {
		s.recorder.mu.Lock()
		defer s.recorder.mu.Unlock()
		for _, d := range resp.Diagnostics {
			if d.Severity == tfprotov6.DiagnosticSeverityWarning {
				s.recorder.warnings = append(s.recorder.warnings, d.Summary)
			}
		}
	}
	return resp, err
}

func newFakeIntegrationAPI(t *testing.T) (*fakeIntegrationAPI, *planRecorder, map[string]func() (tfprotov6.ProviderServer, error)) {
	t.Helper()
	api := &fakeIntegrationAPI{
		fakeCredentialAPI: &fakeCredentialAPI{credentials: map[string]*fakeCredential{}, fail: map[string]string{}},
		inUse:             map[string]string{},
	}
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	client, err := mondoov1.NewClient(option.WithEndpoint(srv.URL), option.WithoutAuthentication())
	require.NoError(t, err)

	recorder := &planRecorder{}
	newServer := fakeCredentialFactories(&ExtendedGqlClient{Client: client, space: fakeCredentialSpace})["mondoo"]
	return api, recorder, map[string]func() (tfprotov6.ProviderServer, error){
		"mondoo": func() (tfprotov6.ProviderServer, error) {
			server, err := newServer()
			return recordingServer{server, recorder}, err
		},
	}
}

const (
	recommendedWarning = "Stored Credential Recommended"
	replacedWarning    = "Integration Will Be Replaced"
	uncheckedWarning   = "Unable to Check the Integration"
	noEffectWarning    = "Attribute Has No Effect"
)

func TestIntegrationCredentialSpecs(t *testing.T) {
	known := map[string]bool{}
	for _, spec := range credentialSpecs {
		known[spec.suffix] = true
	}
	for _, tc := range integrationCredentialCases() {
		t.Run(tc.name, func(t *testing.T) {
			resp := &fwresource.SchemaResponse{}
			tc.new().Schema(context.Background(), fwresource.SchemaRequest{}, resp)
			require.False(t, resp.Schema.ValidateImplementation(context.Background()).HasError())

			for _, name := range tc.credential.resources {
				assert.True(t, known[name], "mondoo_credential_%s does not exist", name)
			}
			for _, name := range []string{"credential_mrn", tc.credential.inline()} {
				attribute, ok := resp.Schema.Attributes[name]
				require.True(t, ok, name)
				assert.True(t, attribute.IsOptional(), "%s is optional", name)
			}
			for _, o := range tc.credential.owned {
				attribute, ok := resp.Schema.Attributes[o.name].(schema.StringAttribute)
				require.True(t, ok, o.name)
				assert.True(t, attribute.Optional, "%s is optional", o.name)
			}
			secret, diags := resp.Schema.AttributeAtPath(context.Background(), tc.credential.secret)
			require.False(t, diags.HasError(), diags)
			assert.True(t, secret.IsSensitive())
		})
	}
}

// TestIntegrationSwitchCredential walks an integration through every change
// between an inline secret and stored credentials.
func TestIntegrationSwitchCredential(t *testing.T) {
	for _, tc := range integrationCredentialCases() {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			api, plans, factories := newFakeIntegrationAPI(t)
			mrn := newCompareMrn(tc.address())
			inline := tc.withInlineSecret()
			a, _ := tc.storedCredential("a")

			sent := func(wantSecret any, wantRef bool) resource.TestCheckFunc {
				return func(*terraform.State) error {
					options := api.lastRequest(tc.options)
					ref, _ := options["credentialMrn"].(string)
					if options[tc.secretKey] != wantSecret || (ref != "") != wantRef {
						return fmt.Errorf("unexpected credentials in the request: %v", options)
					}
					return nil
				}
			}
			warned := func(want ...string) resource.TestCheckFunc {
				return func(*terraform.State) error {
					got := plans.take()
					for _, w := range want {
						if !strings.Contains(strings.Join(got, "\n"), w) {
							return fmt.Errorf("no warning %q in %q", w, got)
						}
					}
					if len(want) == 0 && len(got) > 0 {
						return fmt.Errorf("unexpected warnings %q", got)
					}
					return nil
				}
			}

			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: factories,
				Steps: []resource.TestStep{
					{
						Config:            inline,
						ConfigPlanChecks:  expectAction(tc.address(), plancheck.ResourceActionCreate),
						ConfigStateChecks: []statecheck.StateCheck{mrn.same()},
						Check:             resource.ComposeTestCheckFunc(sent(tc.secret, false), warned(recommendedWarning)),
					},
					{
						// Unrelated changes don't repeat the recommendation.
						Config:           strings.Replace(inline, "credential-test", "renamed", 1),
						ConfigPlanChecks: expectAction(tc.address(), plancheck.ResourceActionUpdate),
						Check:            warned(),
					},
					{
						// The credential is created in the same apply, so its mrn is unknown.
						Config:            tc.withStoredCredential("a"),
						ConfigPlanChecks:  expectAction(tc.address(), plancheck.ResourceActionUpdate),
						ConfigStateChecks: []statecheck.StateCheck{mrn.same()},
						Check: resource.ComposeTestCheckFunc(sent(nil, true), warned(),
							resource.TestCheckResourceAttrPair(tc.address(), "credential_mrn", tc.credentialAddress("a"), "mrn")),
					},
					{
						Config:            a + tc.withStoredCredential("b"),
						ConfigPlanChecks:  expectAction(tc.address(), plancheck.ResourceActionUpdate),
						ConfigStateChecks: []statecheck.StateCheck{mrn.same()},
						Check: resource.ComposeTestCheckFunc(sent(nil, true), warned(),
							resource.TestCheckResourceAttrPair(tc.address(), "credential_mrn", tc.credentialAddress("b"), "mrn")),
					},
					{
						Config:      inline,
						ExpectError: regexp.MustCompile(`Can't Go Back to an Inline Secret`),
					},
					{
						Config:           inline,
						Taint:            []string{tc.address()},
						ConfigPlanChecks: expectAction(tc.address(), plancheck.ResourceActionReplace),
						Check:            sent(tc.secret, false),
					},
				},
			})
			for _, credential := range api.overwritten {
				assert.Contains(t, credential, "minted-", "an inline secret was written into a managed credential")
			}
		})
	}
}

func TestIntegrationSwitchCredentialReplaces(t *testing.T) {
	for _, tc := range integrationCredentialCases() {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			api, plans, factories := newFakeIntegrationAPI(t)
			api.noMint = true
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: factories,
				Steps: []resource.TestStep{
					{Config: tc.withInlineSecret()},
					{
						Config:           tc.withStoredCredential("a"),
						ConfigPlanChecks: expectAction(tc.address(), plancheck.ResourceActionReplace),
						Check: func(*terraform.State) error {
							if got := plans.take(); !strings.Contains(strings.Join(got, "\n"), replacedWarning) {
								return fmt.Errorf("no warning %q in %q", replacedWarning, got)
							}
							return nil
						},
					},
				},
			})
		})
	}
}

// TestIntegrationSwitchCredentialUnchecked fails the lookup: the plan must not
// replace the integration.
func TestIntegrationSwitchCredentialUnchecked(t *testing.T) {
	tc := integrationCredentialCases()[0]
	api, plans, factories := newFakeIntegrationAPI(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{Config: tc.withInlineSecret()},
			{
				PreConfig:        func() { api.failReads = true },
				Config:           tc.withStoredCredential("a"),
				ConfigPlanChecks: expectAction(tc.address(), plancheck.ResourceActionUpdate),
				Check: func(*terraform.State) error {
					if got := plans.take(); !strings.Contains(strings.Join(got, "\n"), uncheckedWarning) {
						return fmt.Errorf("no warning %q in %q", uncheckedWarning, got)
					}
					return nil
				},
			},
		},
	})
}

// TestIntegrationInlineSecretChange recommends a stored credential when the
// secret of a credential in use changes, but not where that can't be done in
// place.
func TestIntegrationInlineSecretChange(t *testing.T) {
	tc := integrationCredentialCases()[0]
	for name, noMint := range map[string]bool{"stored by the API": false, "kept by the integration": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			api, plans, factories := newFakeIntegrationAPI(t)
			api.noMint = noMint
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: factories,
				Steps: []resource.TestStep{
					{Config: tc.withInlineSecret()},
					{
						PreConfig:        func() { plans.take() },
						Config:           tc.integration(tc.owned, tc.inlineSecret(`"placeholder-2"`)),
						ConfigPlanChecks: expectAction(tc.address(), plancheck.ResourceActionUpdate),
						Check: func(*terraform.State) error {
							if got := strings.Contains(strings.Join(plans.take(), "\n"), recommendedWarning); got == noMint {
								return fmt.Errorf("recommended a stored credential: %t", got)
							}
							return nil
						},
					},
				},
			})
		})
	}
}

// TestIntegrationCredentialImport imports an integration that has an inline
// secret in its configuration. The import must not store the credential in use:
// the plan would refuse to go back from it.
func TestIntegrationCredentialImport(t *testing.T) {
	for _, tc := range integrationCredentialCases() {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			api, _, factories := newFakeIntegrationAPI(t)
			const mrn = "//integration.api.mondoo.app/spaces/" + fakeCredentialSpace + "/integrations/existing"
			api.inUse[mrn] = "minted-" + mrn
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: factories,
				Steps: []resource.TestStep{
					{
						Config:             tc.withInlineSecret(),
						ResourceName:       tc.address(),
						ImportState:        true,
						ImportStateId:      mrn,
						ImportStatePersist: true,
						ImportStateCheck: func(states []*terraform.InstanceState) error {
							if got := states[0].Attributes["credential_mrn"]; got != "" {
								return fmt.Errorf("imported credential_mrn %q", got)
							}
							return nil
						},
					},
					{
						Config: tc.withInlineSecret(),
						Check:  resource.TestCheckResourceAttr(tc.address(), "mrn", mrn),
					},
				},
			})
		})
	}
}

func TestIntegrationCredentialValidation(t *testing.T) {
	const either = `(?s)Conflicting Credentials.*not\s+both`
	for _, tc := range integrationCredentialCases() {
		credential, ref := tc.storedCredential("a")
		secret := tc.inlineSecret(fmt.Sprintf("%q", tc.secret))
		// An unknown secret: the mrn of a credential created in the same apply.
		unknownSecret := tc.inlineSecret(tc.credentialAddress("a") + ".mrn")
		const knownRef = `credential_mrn = "//captain.api.mondoo.app/spaces/provider-space/credentials/id0"`

		steps := map[string]resource.TestStep{
			"neither":                    {Config: tc.integration(tc.owned), ExpectError: regexp.MustCompile(`Missing Credential`)},
			"both":                       {Config: tc.integration(knownRef, secret), ExpectError: regexp.MustCompile(either)},
			"both, unknown reference":    {Config: credential + tc.integration(ref, secret), ExpectError: regexp.MustCompile(either)},
			"both, unknown secret":       {Config: credential + tc.integration(knownRef, unknownSecret), ExpectError: regexp.MustCompile(either)},
			"empty reference and secret": {Config: tc.integration(tc.owned, `credential_mrn = ""`, secret)},
		}
		for _, o := range tc.credential.owned {
			if o.required {
				steps["inline secret without "+o.name] = resource.TestStep{Config: tc.integration(secret), ExpectError: regexp.MustCompile("`" + o.name + "` is required")}
			}
		}
		if tc.credential.inline() == "credentials" {
			steps["both, unknown object"] = resource.TestStep{
				Config:      fmt.Sprintf("resource \"terraform_data\" \"test\" {\ninput = { token = %q }\n}\n", tc.secret) + tc.integration(knownRef, "credentials = terraform_data.test.output"),
				ExpectError: regexp.MustCompile(either),
			}
		}
		if len(tc.credential.owned) > 0 {
			known := resource.TestStep{Config: tc.integration(knownRef, tc.owned)}
			unknown := resource.TestStep{Config: credential + tc.integration(ref, tc.owned)}
			if !tc.credential.owned[0].tolerated {
				known.ExpectError = regexp.MustCompile(`Conflicting Attribute`)
				unknown.ExpectError = known.ExpectError
			}
			steps["owned attribute"], steps["owned attribute, unknown reference"] = known, unknown
		}

		for name, step := range steps {
			// The plan has to fail, not the apply after it created the credential.
			step.PlanOnly = step.ExpectError != nil
			t.Run(tc.name+"/"+name, func(t *testing.T) {
				t.Parallel()
				_, plans, factories := newFakeIntegrationAPI(t)
				resource.UnitTest(t, resource.TestCase{ProtoV6ProviderFactories: factories, Steps: []resource.TestStep{step}})
				if strings.HasPrefix(name, "owned attribute") && step.ExpectError == nil {
					assert.Contains(t, plans.take(), noEffectWarning)
				}
			})
		}
	}
}

// integrationCredentialInUse asks the API which stored credential the
// integration uses.
func integrationCredentialInUse(s *terraform.State, address string) (string, error) {
	mrn, err := credentialMrn(address)(s)
	if err != nil {
		return "", err
	}
	client, err := mondooClient()
	if err != nil {
		return "", err
	}
	return credentialInUse(context.Background(), &ExtendedGqlClient{Client: client}, mrn)
}

// TestAccIntegrationSwitchToCredential moves every integration from its inline
// secret to a credential that is created in the same apply, and back.
func TestAccIntegrationSwitchToCredential(t *testing.T) {
	cases := integrationCredentialCases()
	provider := fmt.Sprintf("provider \"mondoo\" {\n  space = %q\n}\n", accSpace.ID())
	inline, stored := provider, provider
	created := map[string]string{} // integration to the credential that the API made from the inline secret

	var createChecks, updateChecks []plancheck.PlanCheck
	var same []statecheck.StateCheck
	for _, tc := range cases {
		inline += tc.withInlineSecret()
		stored += tc.withStoredCredential("a")
		createChecks = append(createChecks, plancheck.ExpectResourceAction(tc.address(), plancheck.ResourceActionCreate))
		updateChecks = append(updateChecks, plancheck.ExpectResourceAction(tc.address(), plancheck.ResourceActionUpdate))
		same = append(same, newCompareMrn(tc.address()).same())
	}
	noFurtherChange := []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}
	eachIntegration := func(check func(tc integrationCredentialCase, s *terraform.State, inUse string) error) resource.TestCheckFunc {
		return func(s *terraform.State) error {
			var errs []error
			for _, tc := range cases {
				inUse, err := integrationCredentialInUse(s, tc.address())
				if err == nil {
					err = check(tc, s, inUse)
				}
				if err != nil {
					errs = append(errs, fmt.Errorf("%s: %w", tc.name, err))
				}
			}
			return errors.Join(errs...)
		}
	}
	usesStored := eachIntegration(func(tc integrationCredentialCase, s *terraform.State, inUse string) error {
		want, err := credentialMrn(tc.credentialAddress("a"))(s)
		if err != nil {
			return err
		}
		if inUse != want || inUse == created[tc.name] {
			return fmt.Errorf("uses credential %q, want %q; before the switch it used %q", inUse, want, created[tc.name])
		}
		return nil
	})

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:            inline,
				ConfigPlanChecks:  resource.ConfigPlanChecks{PreApply: createChecks, PostApplyPostRefresh: noFurtherChange},
				ConfigStateChecks: same,
				Check: eachIntegration(func(tc integrationCredentialCase, _ *terraform.State, inUse string) error {
					if inUse == "" {
						return errors.New("the API did not store the inline secret as a credential")
					}
					created[tc.name] = inUse
					return nil
				}),
			},
			{
				Config:            stored,
				ConfigPlanChecks:  resource.ConfigPlanChecks{PreApply: updateChecks, PostApplyPostRefresh: noFurtherChange},
				ConfigStateChecks: same,
				Check:             usesStored,
			},
			{
				Config:      inline,
				ExpectError: regexp.MustCompile(`Can't Go Back to an Inline Secret`),
			},
			{
				// The refused change left everything as it was.
				Config:           stored,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: noFurtherChange},
				Check:            usesStored,
			},
		},
	})
}

// TestAccIntegrationWithCredential creates every integration with a stored
// credential.
func TestAccIntegrationWithCredential(t *testing.T) {
	config := fmt.Sprintf("provider \"mondoo\" {\n  space = %q\n}\n", accSpace.ID())
	var checks []resource.TestCheckFunc
	for _, tc := range integrationCredentialCases() {
		credential, ref := tc.storedCredential("new")
		config += credential + tc.integration(ref)
		checks = append(checks, func(s *terraform.State) error {
			want, err := credentialMrn(tc.credentialAddress("new"))(s)
			if err != nil {
				return err
			}
			if inUse, err := integrationCredentialInUse(s, tc.address()); err != nil || inUse != want {
				return fmt.Errorf("%s uses credential %q, want %q: %w", tc.name, inUse, want, err)
			}
			return nil
		})
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{{
			Config:           config,
			ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
			Check:            resource.ComposeAggregateTestCheckFunc(checks...),
		}},
	})
}
