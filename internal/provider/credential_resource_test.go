// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package provider

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	mondoov1 "go.mondoo.com/mondoo-go"
	"go.mondoo.com/mondoo-go/option"
)

// credentialCase is what a credential resource has to send to the API. It is
// written out instead of derived from credentialSpecs, which it checks.
type credentialCase struct {
	suffix string // mondoo_credential_<suffix>
	kind   string // CredentialV2Kind
	input  string // field of CredentialV2SecretInput
	fields []credentialCaseField
}

type credentialCaseField struct {
	name, api string
	value     string // {n} stands for the revision
	secret    bool
	optional  bool
	rewritten bool
}

var credentialCases = []credentialCase{
	{"aws", "AWS", "aws", []credentialCaseField{
		{name: "access_key_id", api: "accessKeyId", value: "placeholder-id-{n}"},
		{name: "secret_access_key", api: "secretAccessKey", value: "placeholder-{n}", secret: true},
		{name: "region", api: "region", value: "us-east-{n}", optional: true},
	}},
	{"gcp_service_account", "GCP_SERVICE_ACCOUNT", "gcpServiceAccount", []credentialCaseField{
		{name: "credentials_json", api: "credentialsJson", secret: true,
			value: `{"type":"service_account","project_id":"example","client_email":"mondoo@example.iam.gserviceaccount.com","private_key":"placeholder-{n}"}`},
	}},
	{"entra_client_secret", "ENTRA_CLIENT_SECRET", "entraClientSecret", []credentialCaseField{
		{name: "tenant_id", api: "tenantId", value: "11111111-1111-1111-1111-11111111111{n}"},
		{name: "client_id", api: "clientId", value: "22222222-2222-2222-2222-22222222222{n}"},
		{name: "client_secret", api: "clientSecret", value: "placeholder-{n}", secret: true},
	}},
	{"entra_certificate", "ENTRA_CERTIFICATE", "entraCertificate", []credentialCaseField{
		{name: "tenant_id", api: "tenantId", value: "example{n}.onmicrosoft.com"},
		{name: "client_id", api: "clientId", value: "22222222-2222-2222-2222-22222222222{n}"},
		{name: "certificate", api: "certificate", value: "placeholder-{n}", secret: true},
	}},
	{"github_pat", "GITHUB_PAT", "githubPat", []credentialCaseField{
		{name: "token", api: "token", value: "placeholder-{n}", secret: true},
		{name: "base_url", api: "baseUrl", value: "https://github{n}.example.com", optional: true},
	}},
	{"gitlab_token", "GITLAB_TOKEN", "gitlabToken", []credentialCaseField{
		{name: "token", api: "token", value: "placeholder-{n}", secret: true},
		{name: "base_url", api: "baseUrl", value: "https://gitlab{n}.example.com", optional: true},
	}},
	{"slack", "SLACK", "slack", []credentialCaseField{
		{name: "bot_token", api: "botToken", value: "placeholder-{n}", secret: true},
	}},
	{"shodan_api_key", "SHODAN_API_KEY", "shodanApiKey", []credentialCaseField{
		{name: "api_key", api: "apiKey", value: "placeholder-{n}", secret: true},
	}},
	{"okta_api_token", "OKTA_API_TOKEN", "oktaApiToken", []credentialCaseField{
		{name: "domain", api: "domain", value: "dev-{n}.okta.com"},
		{name: "api_token", api: "apiToken", value: "placeholder-{n}", secret: true},
	}},
	{"oci_api_key", "OCI_API_KEY", "ociApiKey", []credentialCaseField{
		{name: "tenancy_ocid", api: "tenancyOcid", value: "ocid1.tenancy.oc1..example{n}"},
		{name: "user_ocid", api: "userOcid", value: "ocid1.user.oc1..example{n}"},
		{name: "region", api: "region", value: "us-example-{n}"},
		{name: "fingerprint", api: "fingerprint", value: "12:34:56:78:9a:bc:de:f1:23:45:67:89:ab:cd:ef:0{n}"},
		{name: "private_key", api: "privateKey", value: "placeholder-{n}", secret: true},
	}},
	{"crowdstrike", "CROWDSTRIKE", "crowdstrike", []credentialCaseField{
		{name: "client_id", api: "clientId", value: "placeholder-id-{n}"},
		{name: "client_secret", api: "clientSecret", value: "placeholder-{n}", secret: true},
		{name: "base_url", api: "baseUrl", value: "us-{n}", optional: true, rewritten: true},
	}},
	{"sentinelone", "SENTINELONE", "sentinelone", []credentialCaseField{
		{name: "host", api: "host", value: "Example{n}.sentinelone.net", rewritten: true},
		{name: "api_token", api: "apiToken", value: "placeholder-{n}", secret: true},
	}},
	{"jira", "JIRA", "jira", []credentialCaseField{
		{name: "host", api: "host", value: "https://example{n}.atlassian.net"},
		{name: "email", api: "email", value: "jira{n}@example.com"},
		{name: "api_token", api: "apiToken", value: "placeholder-{n}", secret: true},
		{name: "cloud_id", api: "cloudId", value: "33333333-3333-3333-3333-33333333333{n}", optional: true},
	}},
	{"jira_data_center_basic", "JIRA_DATA_CENTER_BASIC", "jiraDataCenterBasic", []credentialCaseField{
		{name: "host", api: "host", value: "https://jira{n}.example.com/jira"},
		{name: "username", api: "username", value: "mondoo{n}"},
		{name: "password", api: "password", value: "placeholder-{n}", secret: true},
	}},
	{"jira_data_center_pat", "JIRA_DATA_CENTER_PAT", "jiraDataCenterPat", []credentialCaseField{
		{name: "host", api: "host", value: "https://jira{n}.example.com/jira"},
		{name: "token", api: "token", value: "placeholder-{n}", secret: true},
	}},
}

func (c credentialCase) address() string {
	return "mondoo_credential_" + c.suffix + ".test"
}

func (c credentialCase) credentialName(revision int) string {
	return fmt.Sprintf("%s-%d", c.suffix, revision)
}

func (c credentialCase) hasOptional() bool {
	return slices.ContainsFunc(c.fields, func(f credentialCaseField) bool { return f.optional })
}

func (f credentialCaseField) at(revision int) string {
	return strings.ReplaceAll(f.value, "{n}", strconv.Itoa(revision))
}

// credentialsConfig has one credential of every kind.
func credentialsConfig(space string, revision int, withOptional bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "provider \"mondoo\" {\n  space = %q\n}\n", space)
	for _, c := range credentialCases {
		fmt.Fprintf(&b, "resource \"mondoo_credential_%s\" \"test\" {\n  name = %q\n", c.suffix, c.credentialName(revision))
		for _, f := range c.fields {
			if withOptional || !f.optional {
				fmt.Fprintf(&b, "  %s = %q\n", f.name, f.at(revision))
			}
		}
		b.WriteString("}\n")
	}
	return b.String()
}

// credentialSteps takes every credential kind through create, update, import
// and the removal of its optional fields. The plan has to be empty after each.
func credentialSteps(space string) (steps []resource.TestStep) {
	mrns := map[string]*compareMrn{}
	for _, c := range credentialCases {
		mrns[c.suffix] = newCompareMrn(c.address())
	}
	apply := func(revision int, withOptional bool, action func(credentialCase) plancheck.ResourceActionType) resource.TestStep {
		step := resource.TestStep{
			Config: credentialsConfig(space, revision, withOptional),
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
			},
		}
		for _, c := range credentialCases {
			step.ConfigPlanChecks.PreApply = append(step.ConfigPlanChecks.PreApply, plancheck.ExpectResourceAction(c.address(), action(c)))
			step.ConfigStateChecks = append(step.ConfigStateChecks, mrns[c.suffix].same())
		}
		return step
	}

	steps = append(steps,
		apply(1, true, func(credentialCase) plancheck.ResourceActionType { return plancheck.ResourceActionCreate }),
		apply(2, true, func(credentialCase) plancheck.ResourceActionType { return plancheck.ResourceActionUpdate }),
	)
	for _, c := range credentialCases {
		steps = append(steps, c.importStep())
	}
	return append(steps, apply(2, false, func(c credentialCase) plancheck.ResourceActionType {
		if c.hasOptional() {
			return plancheck.ResourceActionUpdate
		}
		return plancheck.ResourceActionNoop
	}))
}

func (c credentialCase) importStep() resource.TestStep {
	step := resource.TestStep{
		ResourceName:                         c.address(),
		ImportState:                          true,
		ImportStateIdFunc:                    credentialMrn(c.address()),
		ImportStateVerify:                    true,
		ImportStateVerifyIdentifierAttribute: "mrn",
	}
	var rewritten []string
	for _, f := range c.fields {
		if f.secret || f.rewritten {
			step.ImportStateVerifyIgnore = append(step.ImportStateVerifyIgnore, f.name)
		}
		if f.rewritten {
			rewritten = append(rewritten, f.name)
		}
	}
	step.ImportStateCheck = func(states []*terraform.InstanceState) error {
		for _, name := range rewritten {
			// Nothing was configured yet, so the stored form is imported.
			if got := states[0].Attributes[name]; !strings.HasPrefix(got, "https://") {
				return fmt.Errorf("imported %s = %q, want the stored URL", name, got)
			}
		}
		return nil
	}
	return step
}

func credentialMrn(address string) resource.ImportStateIdFunc {
	return func(s *terraform.State) (string, error) {
		rs, ok := s.RootModule().Resources[address]
		if !ok {
			return "", fmt.Errorf("%s is not in state", address)
		}
		return rs.Primary.Attributes["mrn"], nil
	}
}

// compareMrn checks that a resource keeps its mrn from step to step.
type compareMrn struct {
	address string
	values  interface {
		AddStateValue(string, tfjsonpath.Path) statecheck.StateCheck
	}
}

func newCompareMrn(address string) *compareMrn {
	return &compareMrn{address, statecheck.CompareValue(compare.ValuesSame())}
}

func (c *compareMrn) same() statecheck.StateCheck {
	return c.values.AddStateValue(c.address, tfjsonpath.New("mrn"))
}

// expectAction is the plan check of a step that ends without a further change.
func expectAction(address string, action plancheck.ResourceActionType) resource.ConfigPlanChecks {
	return resource.ConfigPlanChecks{
		PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(address, action)},
		PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
	}
}

const credentialDenied = "rpc error: code = PermissionDenied desc = no valid permissions to access the resource"

// credentialOperation matches the called field, not the input type in the
// variable declaration before it.
var credentialOperation = regexp.MustCompile(`(\w+CredentialV2|credentialsV2)\(`)

// fakeCredentialAPI keeps credentials in memory and answers like the real API:
// it never returns a secret, and treats a missing credential as inaccessible.
type fakeCredentialAPI struct {
	mu          sync.Mutex
	credentials map[string]*fakeCredential
	created     int
	// fail maps an operation to the error it answers with.
	fail map[string]string
	// deletedConcurrently makes a delete find the credential already gone.
	deletedConcurrently bool
}

type fakeCredential struct {
	mrn, scope, name string
	secret           map[string]map[string]string
}

func (f *fakeCredentialAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()

	var req graphqlRequest
	var input struct {
		ScopeMrn, Mrn, Name string
		Secret              map[string]map[string]string
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if raw, ok := req.Variables["input"]; ok {
		if err := json.Unmarshal(raw, &input); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}
	operation := strings.TrimSuffix(credentialOperation.FindString(req.Query), "(")

	w.Header().Set("Content-Type", "application/json")
	fail := func(message string) {
		_ = json.NewEncoder(w).Encode(map[string]any{"errors": []any{map[string]any{"message": message}}})
	}
	answer := func(data map[string]any) {
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{operation: data}})
	}
	if message, ok := f.fail[operation]; ok {
		fail(message)
		return
	}

	switch operation {
	case "createCredentialV2":
		f.created++
		c := &fakeCredential{
			mrn:   fmt.Sprintf("%s/credentials/id%d", input.ScopeMrn, f.created),
			scope: input.ScopeMrn, name: input.Name, secret: input.Secret,
		}
		f.credentials[c.mrn] = c
		answer(map[string]any{"credential": map[string]any{"mrn": c.mrn}})
		return
	case "credentialsV2":
		var scope string
		var terms []string
		_ = json.Unmarshal(req.Variables["scopeMrn"], &scope)
		_ = json.Unmarshal(req.Variables["queryTerms"], &terms)
		edges := []any{}
		for _, c := range f.credentials {
			if c.scope == scope && slices.Contains(terms, c.mrn) {
				edges = append(edges, map[string]any{"node": c.node()})
			}
		}
		answer(map[string]any{"edges": edges})
		return
	}

	c, ok := f.credentials[input.Mrn]
	if !ok {
		fail(credentialDenied)
		return
	}
	switch operation {
	case "renameCredentialV2":
		c.name = input.Name
		answer(map[string]any{"credential": map[string]any{"mrn": c.mrn}})
	case "rotateCredentialV2":
		c.secret = input.Secret
		answer(map[string]any{"credential": map[string]any{"mrn": c.mrn}})
	case "deleteCredentialV2":
		delete(f.credentials, c.mrn)
		if f.deletedConcurrently {
			fail(credentialDenied)
			return
		}
		answer(map[string]any{"deletedMrn": c.mrn})
	default:
		fail("unexpected request: " + req.Query)
	}
}

func (c *fakeCredential) node() map[string]any {
	kind := "UNKNOWN"
	values := []any{}
	for _, tc := range credentialCases {
		stored, ok := c.secret[tc.input]
		if !ok {
			continue
		}
		kind = tc.kind
		for _, f := range tc.fields {
			value, ok := stored[f.api]
			if !ok || f.secret {
				continue
			}
			if f.rewritten {
				value = "https://" + strings.ToLower(value)
			}
			values = append(values, map[string]any{"name": f.api, "value": value})
		}
	}
	return map[string]any{"mrn": c.mrn, "ownerMrn": c.scope, "name": c.name, "kind": kind, "fieldValues": values}
}

// secrets returns the last secret input received for each credential name.
func (f *fakeCredentialAPI) secrets() map[string]map[string]map[string]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	secrets := map[string]map[string]map[string]string{}
	for _, c := range f.credentials {
		secrets[c.name] = c.secret
	}
	return secrets
}

func (f *fakeCredentialAPI) deleteAll() {
	f.mu.Lock()
	defer f.mu.Unlock()
	clear(f.credentials)
}

const fakeCredentialSpace = "provider-space"

func newFakeCredentialAPI(t *testing.T) (*fakeCredentialAPI, *ExtendedGqlClient) {
	t.Helper()
	api := &fakeCredentialAPI{credentials: map[string]*fakeCredential{}, fail: map[string]string{}}
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	client, err := mondoov1.NewClient(option.WithEndpoint(srv.URL), option.WithoutAuthentication())
	require.NoError(t, err)
	return api, &ExtendedGqlClient{Client: client, space: fakeCredentialSpace}
}

func fakeCredentialFactories(client *ExtendedGqlClient) map[string]func() (tfprotov6.ProviderServer, error) {
	return map[string]func() (tfprotov6.ProviderServer, error){
		"mondoo": providerserver.NewProtocol6WithError(fakeClientProvider{New("test")(), client}),
	}
}

// TestCredentialSpecsMatchCases names the field that differs. The lifecycle
// tests would only report an unexpected plan for its resource.
func TestCredentialSpecsMatchCases(t *testing.T) {
	t.Parallel()
	specs := map[string]credentialSpec{}
	for _, spec := range credentialSpecs {
		specs[spec.suffix] = spec
	}
	require.Len(t, credentialCases, len(specs), "every credential kind needs a test case")

	for _, c := range credentialCases {
		spec, ok := specs[c.suffix]
		if !assert.True(t, ok, "no credential spec for %s", c.suffix) {
			continue
		}
		assert.Equal(t, c.kind, string(spec.kind), "kind of %s", c.suffix)

		// Compare the fields without their test values.
		want := map[string]credentialCaseField{}
		for _, f := range c.fields {
			f.value = ""
			want[f.name] = f
		}
		got := map[string]credentialCaseField{}
		for _, f := range spec.fields {
			got[f.name] = credentialCaseField{name: f.name, api: f.apiName(), secret: f.secret, optional: f.optional, rewritten: f.rewritten}
		}
		assert.Equal(t, want, got, "fields of %s", c.suffix)
	}
}

func TestCredentialResources(t *testing.T) {
	t.Parallel()
	api, client := newFakeCredentialAPI(t)

	received := func(revision int, withOptional bool) resource.TestCheckFunc {
		return func(*terraform.State) error {
			want := map[string]map[string]map[string]string{}
			for _, c := range credentialCases {
				fields := map[string]string{}
				for _, f := range c.fields {
					if withOptional || !f.optional {
						fields[f.api] = f.at(revision)
					}
				}
				want[c.credentialName(revision)] = map[string]map[string]string{c.input: fields}
			}
			assert.Equal(t, want, api.secrets())
			return nil
		}
	}

	steps := credentialSteps(fakeCredentialSpace)
	last := len(steps) - 1
	steps[0].Check = received(1, true)
	steps[1].Check = received(2, true)
	steps[last].Check = received(2, false)

	recreate := resource.TestStep{
		PreConfig: api.deleteAll,
		Config:    steps[last].Config,
		Check:     received(2, false),
	}
	for _, c := range credentialCases {
		recreate.ConfigPlanChecks.PreApply = append(recreate.ConfigPlanChecks.PreApply,
			plancheck.ExpectResourceAction(c.address(), plancheck.ResourceActionCreate))
	}

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: fakeCredentialFactories(client),
		Steps:                    append(steps, recreate),
	})
	assert.Empty(t, api.secrets(), "destroy left credentials behind")
}

func slackCredentialConfig(name, token, scope string) string {
	return fmt.Sprintf("resource \"mondoo_credential_slack\" \"test\" {\n  name = %q\n  bot_token = %q\n  %s\n}\n", name, token, scope)
}

func TestCredentialScope(t *testing.T) {
	t.Parallel()
	_, client := newFakeCredentialAPI(t)
	const address = "mondoo_credential_slack.test"

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: fakeCredentialFactories(client),
		Steps: []resource.TestStep{
			{
				Config:      slackCredentialConfig("one", "a", "org_id = \"my-org\"\n  space_id = \"my-space\""),
				ExpectError: regexp.MustCompile(`Invalid Attribute Combination`),
			},
			{
				Config:           slackCredentialConfig("one", "a", ""),
				ConfigPlanChecks: expectAction(address, plancheck.ResourceActionCreate),
				Check:            resource.TestCheckResourceAttr(address, "space_id", fakeCredentialSpace),
			},
			{
				Config:           slackCredentialConfig("one", "a", `space_id = "my-space"`),
				ConfigPlanChecks: expectAction(address, plancheck.ResourceActionReplace),
				Check:            resource.TestCheckResourceAttr(address, "space_id", "my-space"),
			},
			{
				Config:           slackCredentialConfig("one", "a", `org_id = "my-org"`),
				ConfigPlanChecks: expectAction(address, plancheck.ResourceActionReplace),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "org_id", "my-org"),
					resource.TestCheckNoResourceAttr(address, "space_id"),
				),
			},
			{
				Config:           slackCredentialConfig("two", "b", `org_id = "my-org"`),
				ConfigPlanChecks: expectAction(address, plancheck.ResourceActionUpdate),
			},
			{
				ResourceName:                         address,
				ImportState:                          true,
				ImportStateIdFunc:                    credentialMrn(address),
				ImportStateVerify:                    true,
				ImportStateVerifyIdentifierAttribute: "mrn",
				ImportStateVerifyIgnore:              []string{"bot_token"},
			},
			{
				Config:           slackCredentialConfig("two", "b", ""),
				ConfigPlanChecks: expectAction(address, plancheck.ResourceActionReplace),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr(address, "org_id"),
					resource.TestCheckResourceAttr(address, "space_id", fakeCredentialSpace),
				),
			},
		},
	})
}

func TestCredentialErrors(t *testing.T) {
	t.Parallel()
	api, client := newFakeCredentialAPI(t)
	const address = "mondoo_credential_slack.test"
	failing := func(errors map[string]string) func() {
		return func() {
			api.mu.Lock()
			defer api.mu.Unlock()
			clear(api.fail)
			maps.Copy(api.fail, errors)
		}
	}

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: fakeCredentialFactories(client),
		Steps: []resource.TestStep{
			{Config: slackCredentialConfig("one", "a", "")},
			// A rejected secret doesn't lose the rename that came before it.
			{
				PreConfig:   failing(map[string]string{"rotateCredentialV2": "vendor rejected the credential"}),
				Config:      slackCredentialConfig("two", "b", ""),
				ExpectError: regexp.MustCompile(`Unable to update credential[\s\S]*vendor\s+rejected`),
			},
			{
				PreConfig:        failing(nil),
				Config:           slackCredentialConfig("two", "a", ""),
				ConfigPlanChecks: expectAction(address, plancheck.ResourceActionNoop),
			},
			// Missing access is not the same as a deleted credential.
			{
				PreConfig:   failing(map[string]string{"credentialsV2": credentialDenied}),
				Config:      slackCredentialConfig("two", "a", ""),
				ExpectError: regexp.MustCompile(`Unable to read credential`),
			},
			{
				PreConfig:        failing(nil),
				Config:           slackCredentialConfig("two", "a", ""),
				ConfigPlanChecks: expectAction(address, plancheck.ResourceActionNoop),
			},
			{
				Config: slackCredentialConfig("two", "a", "") +
					"resource \"mondoo_credential_github_pat\" \"test\" {\n  name = \"pat\"\n  token = \"a\"\n}\n",
				ResourceName:      "mondoo_credential_github_pat.test",
				ImportState:       true,
				ImportStateIdFunc: credentialMrn(address),
				ExpectError:       regexp.MustCompile(`is of kind SLACK`),
			},
			{
				ResourceName:  address,
				ImportState:   true,
				ImportStateId: "not-an-mrn",
				ExpectError:   regexp.MustCompile(`is not a credential MRN`),
			},
			{
				PreConfig:   failing(map[string]string{"deleteCredentialV2": "credential is used by integration one"}),
				Config:      slackCredentialConfig("two", "a", ""),
				Destroy:     true,
				ExpectError: regexp.MustCompile(`Unable to delete credential[\s\S]*is\s+used\s+by`),
			},
			// A credential that disappears during the destroy counts as deleted.
			{
				PreConfig: func() {
					failing(nil)()
					api.mu.Lock()
					defer api.mu.Unlock()
					api.deletedConcurrently = true
				},
				Config:  slackCredentialConfig("two", "a", ""),
				Destroy: true,
			},
		},
	})
}

// TestCredentialUpdateKeepsRename calls Update directly: through Terraform, the
// refresh before the next plan would hide a rename missing from state.
func TestCredentialUpdateKeepsRename(t *testing.T) {
	t.Parallel()
	api, client := newFakeCredentialAPI(t)
	const mrn = spacePrefix + fakeCredentialSpace + "/credentials/id"
	api.credentials[mrn] = &fakeCredential{mrn: mrn, scope: spacePrefix + fakeCredentialSpace, name: "one"}
	api.fail["rotateCredentialV2"] = "vendor rejected the credential"

	i := slices.IndexFunc(credentialSpecs, func(s credentialSpec) bool { return s.suffix == "slack" })
	r := &credentialResource{spec: credentialSpecs[i], client: client}
	var schemaResp fwresource.SchemaResponse
	r.Schema(t.Context(), fwresource.SchemaRequest{}, &schemaResp)
	raw := func(name, token string) tftypes.Value {
		return tftypes.NewValue(schemaResp.Schema.Type().TerraformType(t.Context()), map[string]tftypes.Value{
			"org_id":    tftypes.NewValue(tftypes.String, nil),
			"space_id":  tftypes.NewValue(tftypes.String, fakeCredentialSpace),
			"mrn":       tftypes.NewValue(tftypes.String, mrn),
			"name":      tftypes.NewValue(tftypes.String, name),
			"bot_token": tftypes.NewValue(tftypes.String, token),
		})
	}
	state := tfsdk.State{Schema: schemaResp.Schema, Raw: raw("one", "a")}
	resp := fwresource.UpdateResponse{State: state}
	r.Update(t.Context(), fwresource.UpdateRequest{
		Plan:  tfsdk.Plan{Schema: schemaResp.Schema, Raw: raw("two", "b")},
		State: state,
	}, &resp)

	require.True(t, resp.Diagnostics.HasError())
	assert.True(t, resp.State.Raw.Equal(raw("two", "a")), "state after the failed rotation: %s", resp.State.Raw)
}

func TestCredentialEntraIDsRejectWhitespace(t *testing.T) {
	t.Parallel()
	_, client := newFakeCredentialAPI(t)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: fakeCredentialFactories(client),
		Steps: []resource.TestStep{
			{
				Config: `
resource "mondoo_credential_entra_client_secret" "test" {
  name          = "entra"
  tenant_id     = "example.onmicrosoft.com\n"
  client_id     = "22222222-2222-2222-2222-222222222222"
  client_secret = "placeholder"
}
`,
				ExpectError: regexp.MustCompile(`tenant_id must not contain whitespace`),
			},
		},
	})
}

func TestAccCredentialResources(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps:                    credentialSteps(accSpace.ID()),
	})
}

func TestAccCredentialOrgScope(t *testing.T) {
	orgID, err := getOrgId()
	if err != nil {
		t.Fatal(err)
	}
	const address = "mondoo_credential_slack.test"
	// The organization is shared between concurrent test runs.
	name := "acceptance-test-" + acctest.RandStringFromCharSet(8, acctest.CharSetAlphaNum)
	scope := fmt.Sprintf("org_id = %q", orgID)
	mrn := newCompareMrn(address)

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:            slackCredentialConfig(name, "placeholder-1", scope),
				ConfigPlanChecks:  expectAction(address, plancheck.ResourceActionCreate),
				ConfigStateChecks: []statecheck.StateCheck{mrn.same()},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(address, "org_id", orgID),
					resource.TestCheckNoResourceAttr(address, "space_id"),
				),
			},
			{
				Config:            slackCredentialConfig(name+"-renamed", "placeholder-1", scope),
				ConfigPlanChecks:  expectAction(address, plancheck.ResourceActionUpdate),
				ConfigStateChecks: []statecheck.StateCheck{mrn.same()},
			},
			{
				ResourceName:                         address,
				ImportState:                          true,
				ImportStateIdFunc:                    credentialMrn(address),
				ImportStateVerify:                    true,
				ImportStateVerifyIdentifierAttribute: "mrn",
				ImportStateVerifyIgnore:              []string{"bot_token"},
			},
		},
	})
}

// TestAccCredentialUsedByIntegration changes a credential while an integration
// uses it. The destroy at the end only works in the right order, because the
// API refuses to delete a credential in use.
func TestAccCredentialUsedByIntegration(t *testing.T) {
	const credential = "mondoo_credential_okta_api_token.test"
	const integration = "mondoo_integration_okta.test"
	config := func(token string) string {
		return fmt.Sprintf(`
provider "mondoo" {
  space = %q
}
resource "mondoo_credential_okta_api_token" "test" {
  name      = "used-by-integration"
  domain    = "dev-123456.okta.com"
  api_token = %q
}
resource "mondoo_integration_okta" "test" {
  name           = "uses-credential"
  credential_mrn = mondoo_credential_okta_api_token.test.mrn
}
`, accSpace.ID(), token)
	}
	mrn := newCompareMrn(credential)

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:            config("placeholder-1"),
				ConfigPlanChecks:  expectAction(credential, plancheck.ResourceActionCreate),
				ConfigStateChecks: []statecheck.StateCheck{mrn.same()},
				Check:             resource.TestCheckResourceAttrPair(integration, "credential_mrn", credential, "mrn"),
			},
			{
				Config: config("placeholder-2"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(credential, plancheck.ResourceActionUpdate),
						plancheck.ExpectResourceAction(integration, plancheck.ResourceActionNoop),
					},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				ConfigStateChecks: []statecheck.StateCheck{mrn.same()},
			},
		},
	})
}
