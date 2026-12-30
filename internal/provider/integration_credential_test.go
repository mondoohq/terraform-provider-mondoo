// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package provider

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"maps"
	"math/big"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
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
	name       string // mondoo_<name>
	new        func() fwresource.Resource
	credential integrationCredential
	options    string // field of ClientIntegrationConfigurationInput
	secretKey  string // field of the options that has the inline secret
	config     string // what the integration needs with either credential
	owned      string // values that a stored credential has too
	inline     string // the inline secret, with %s in place of its value
	secret     string
	stored     string // attributes of the mondoo_credential_* resource

	keyless        string // an inline option without a secret
	org            string // organization, if the integration can't be in a space
	run            string // part of the credential names, which are unique per organization
	renameReplaces bool

	// What the API does differently for this integration.
	neverStored   bool   // it keeps the inline secret on the integration
	alwaysInPlace bool   // it also switches an integration that keeps its secret
	otherKind     string // a mondoo_credential_* that it can't switch to in place
	otherStored   string // the attributes of that credential
}

const testPlaceholderKey = `{"type":"service_account","project_id":"example","client_email":"mondoo@example.iam.gserviceaccount.com","private_key":"placeholder"}`

const testEntraApp = "tenant_id = \"11111111-1111-1111-1111-111111111111\"\nclient_id = \"22222222-2222-2222-2222-222222222222\""

// testCertificate returns a new self-signed certificate and its private key.
// The API parses both.
var testCertificate = sync.OnceValues(func() (certificate, key string) {
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now(), NotAfter: time.Now().Add(24 * time.Hour)}
	certificateBytes, err := x509.CreateCertificate(rand.Reader, template, template, &privateKey.PublicKey, privateKey)
	if err != nil {
		panic(err)
	}
	keyBytes, err := x509.MarshalPKCS8PrivateKey(privateKey)
	if err != nil {
		panic(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificateBytes})),
		string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyBytes}))
})

func integrationCredentialCases() []integrationCredentialCase {
	certificate, key := testCertificate()
	certificateAndKey := certificate + key
	entraCertificate := fmt.Sprintf("%s\ncertificate = %q", testEntraApp, certificateAndKey)
	entraClientSecret := testEntraApp + "\nclient_secret = \"placeholder\""

	return []integrationCredentialCase{
		{
			name: "integration_okta", new: NewIntegrationOktaResource, credential: integrationOktaCredential,
			options: "oktaConfigurationOptions", secretKey: "token",
			owned:  `organization = "dev-123456.okta.com"`,
			inline: `token = %s`, secret: "placeholder-1",
			stored: "domain = \"dev-123456.okta.com\"\napi_token = \"placeholder\"",
		},
		{
			name: "integration_google_workspace", new: NewIntegrationGoogleWorkspaceResource, credential: integrationGoogleWorkspaceCredential,
			options: "googleWorkspaceConfigurationOptions", secretKey: "serviceAccount",
			config: "customer_id = \"C0123\"\nimpersonated_user_email = \"admin@example.com\"",
			inline: `service_account = %s`, secret: testPlaceholderKey,
			stored: fmt.Sprintf("credentials_json = %q", testPlaceholderKey),
		},
		{
			name: "integration_azure_devops", new: NewIntegrationAzureDevopsResource, credential: integrationAzureDevopsCredential,
			options: "azureDevopsConfigurationOptions", secretKey: "clientSecret",
			config: "auto_close_tickets = false\nauto_create_tickets = false\norganization_url = \"https://dev.azure.com/tf-acc\"",
			owned: "tenant_id = \"11111111-1111-1111-1111-111111111111\"\n" +
				"service_principal_id = \"22222222-2222-2222-2222-222222222222\"",
			inline: `client_secret = %s`, secret: "placeholder-1",
			stored: "tenant_id = \"11111111-1111-1111-1111-111111111111\"\n" +
				"client_id = \"22222222-2222-2222-2222-222222222222\"\nclient_secret = \"placeholder\"",
		},
		{
			name: "integration_slack", new: NewIntegrationSlackResource, credential: integrationSlackCredential,
			options: "slackConfigurationOptions", secretKey: "slackToken",
			inline: `slack_token = %s`, secret: "xoxa-1234567890abc",
			stored: `bot_token = "placeholder"`,
		},
		{
			name: "integration_shodan", new: NewIntegrationShodanResource, credential: integrationShodanCredential,
			options: "shodanConfigurationOptions", secretKey: "token",
			config: `targets = ["8.8.8.8"]`,
			inline: "credentials = {\n token = %s\n}", secret: "placeholder-1",
			stored: `api_key = "placeholder"`,
		},
		{
			name: "integration_github", new: NewIntegrationGithubResource, credential: integrationGithubCredential,
			options: "githubConfigurationOptions", secretKey: "token",
			config: `owner = "lunalectric"`,
			inline: "credentials = {\n token = %s\n}", secret: fakeGithubClassicToken(),
			stored: `token = "placeholder"`,
		},
		{
			name: "integration_gitlab", new: NewIntegrationGitlabResource, credential: integrationGitlabCredential,
			options: "gitlabConfigurationOptions", secretKey: "token",
			owned:  `base_url = "https://gitlab.example.com"`,
			inline: "credentials = {\n token = %s\n}", secret: "placeholder-1",
			stored: "token = \"placeholder\"\nbase_url = \"https://gitlab.example.com\"",
		},
		{
			name: "export_bigquery", new: NewMondooExportBigQueryResource, credential: exportBigQueryCredential,
			options: "bigqueryConfigurationOptions", secretKey: "serviceAccount",
			config: `dataset_id = "project-id.dataset_id"`,
			inline: `service_account_key = %s`, secret: testPlaceholderKey,
			stored:  fmt.Sprintf("credentials_json = %q", testPlaceholderKey),
			keyless: testPlaceholderWif, renameReplaces: true,
		},
		{
			name: "export_gcs_bucket", new: NewMondooExportGSCBucketResource, credential: exportGcsBucketCredential,
			options: "gcsBucketConfigurationOptions", secretKey: "serviceAccount",
			config: "bucket_name = \"example-bucket\"\nexport_format = \"JSONL\"",
			inline: "credentials = {\n private_key = %s\n}", secret: testPlaceholderKey,
			stored:  fmt.Sprintf("credentials_json = %q", testPlaceholderKey),
			keyless: testPlaceholderWif, renameReplaces: true,
		},
		{
			name: "export_google_scc", new: NewExportGoogleSccResource, credential: exportGoogleSccCredential,
			options: "googleSccExportConfigurationOptions", secretKey: "serviceAccount",
			config: `source_name = "organizations/123456789/sources/987654321"`,
			inline: "credentials = {\n private_key = %s\n}", secret: testPlaceholderKey,
			stored:  fmt.Sprintf("credentials_json = %q", testPlaceholderKey),
			keyless: testPlaceholderWif,
		},
		{
			name: "integration_audit_log_export", new: NewIntegrationAuditLogExportResource, credential: integrationAuditLogExportCredential,
			options: "auditLogExportConfigurationOptions", secretKey: "serviceAccountJson",
			config: `bucket = "example-bucket"`,
			inline: `service_account_json = %s`, secret: testPlaceholderKey,
			stored:  fmt.Sprintf("credentials_json = %q", testPlaceholderKey),
			keyless: "wif_audience = \"//iam.googleapis.com/example\"\nwif_service_account_email = \"mondoo@example.iam.gserviceaccount.com\"",
			org:     "example-org",
		},
		{
			name: "export_s3", new: NewExportS3BucketResource, credential: exportS3Credential,
			options: "awsS3ConfigurationOptions", secretKey: "secretAccessKey",
			config: "bucket_name = \"example-bucket\"\nregion = \"us-east-1\"",
			inline: "credentials = {\n key = {\n access_key = \"placeholder-id\"\n secret_key = %s\n}\n}", secret: "placeholder-1",
			stored:         "access_key_id = \"placeholder-id\"\nsecret_access_key = \"placeholder\"",
			renameReplaces: true,
		},
		{
			name: "export_aws_security_hub", new: NewExportAwsSecurityHubResource, credential: exportAwsSecurityHubCredential,
			options: "awsSecurityHubExportConfigurationOptions", secretKey: "secretAccessKey",
			config: "region = \"us-east-1\"\naws_account_id = \"123456789012\"\n" +
				"product_arn = \"arn:aws:securityhub:us-east-1:123456789012:product/123456789012/default\"",
			inline: "credentials = {\n access_key = \"placeholder-id\"\n secret_key = %s\n}", secret: "placeholder-1",
			stored: "access_key_id = \"placeholder-id\"\nsecret_access_key = \"placeholder\"",
		},
		{
			name: "integration_aws", new: NewIntegrationAwsResource, credential: integrationAwsCredential,
			options: "awsHostedConfigurationOptions", secretKey: "secretAccessKey",
			inline:  "credentials = {\n key = {\n access_key = \"PLACEHOLDERPLACEHOLD\"\n secret_key = %s\n}\n}",
			secret:  strings.Repeat("placeholder", 4)[:40],
			stored:  "access_key_id = \"placeholder-id\"\nsecret_access_key = \"placeholder\"",
			keyless: "credentials = {\n wif = {\n audience = \"mondoo\"\n role_arn = \"arn:aws:iam::123456789012:role/example\"\n}\n}",
		},
		{
			name: "integration_gcp", new: NewIntegrationGcpResource, credential: integrationGcpCredential,
			options: "gcpConfigurationOptions", secretKey: "serviceAccount",
			config: `project_id = "example"`,
			inline: "credentials = {\n private_key = %s\n}", secret: testPlaceholderKey,
			stored:  fmt.Sprintf("credentials_json = %q", testPlaceholderKey),
			keyless: testPlaceholderWif,
		},
		{
			name: "integration_azure", new: NewIntegrationAzureResource, credential: integrationAzureCredential,
			options: "azureConfigurationOptions", secretKey: "certificate",
			owned:  testEntraApp,
			inline: "credentials = {\n pem_file = %s\n}", secret: certificateAndKey,
			stored:    entraCertificate,
			otherKind: "entra_client_secret", otherStored: entraClientSecret,
			keyless: `use_wif = true`,
		},
		{
			name: "integration_ms365", new: NewIntegrationMs365Resource, credential: integrationMs365Credential,
			options: "ms365ConfigurationOptions", secretKey: "certificate",
			owned:  testEntraApp,
			inline: "credentials = {\n pem_file = %s\n}", secret: certificateAndKey,
			stored:    entraCertificate,
			otherKind: "entra_client_secret", otherStored: entraClientSecret,
		},
		{
			name: "integration_ms_intune", new: NewIntegrationMsIntuneResource, credential: integrationMsIntuneCredential,
			options: "msIntuneConfigurationOptions", secretKey: "password",
			owned:  testEntraApp,
			inline: "credentials = {\n client_secret = %s\n}", secret: "placeholder-1",
			stored:    entraClientSecret,
			otherKind: "entra_certificate", otherStored: entraCertificate,
		},
		{
			name: "integration_msdefender", new: NewIntegrationMsDefenderResource, credential: integrationMsDefenderCredential,
			options: "microsoftDefenderConfigurationOptions", secretKey: "certificate",
			owned:  testEntraApp,
			inline: "credentials = {\n pem_file = %s\n}", secret: certificateAndKey,
			stored:    entraCertificate,
			otherKind: "entra_client_secret", otherStored: entraClientSecret,
			neverStored: true,
		},
		{
			name: "integration_sentinel_one", new: NewIntegrationSentinelOneResource, credential: integrationSentinelOneCredential,
			options: "sentinelOneConfigurationOptions", secretKey: "clientSecret",
			config: `account = "example"`,
			owned:  `host = "https://sentinelone.example.com"`,
			inline: "credentials = {\n client_secret = %s\n}", secret: "placeholder-1",
			stored: "host = \"https://sentinelone.example.com\"\napi_token = \"placeholder\"",
		},
		{
			name: "integration_crowdstrike", new: NewIntegrationCrowdstrikeResource, credential: integrationCrowdstrikeCredential,
			options: "crowdstrikeFalconConfigurationOptions", secretKey: "clientSecret",
			owned:  "client_id = \"placeholder-id\"\ncloud = \"us-1\"",
			inline: `client_secret = %s`, secret: "placeholder-1",
			stored:        "client_id = \"placeholder-id\"\nclient_secret = \"placeholder\"\nbase_url = \"us-1\"",
			alwaysInPlace: true,
		},
		{
			name: "integration_oci_tenant", new: NewIntegrationOciTenantResource, credential: integrationOciTenantCredential,
			options: "ociConfigurationOptions", secretKey: "privateKey",
			owned:  "tenancy = \"ocid1.tenancy.oc1..example\"\nuser = \"ocid1.user.oc1..example\"\nregion = \"us-example-1\"",
			inline: "credentials = {\n fingerprint = \"12:34:56:78:9a:bc:de:f1:23:45:67:89:ab:cd:ef:01\"\n private_key = %s\n}", secret: key,
			stored: "tenancy_ocid = \"ocid1.tenancy.oc1..example\"\nuser_ocid = \"ocid1.user.oc1..example\"\nregion = \"us-example-1\"\n" +
				fmt.Sprintf("fingerprint = \"12:34:56:78:9a:bc:de:f1:23:45:67:89:ab:cd:ef:01\"\nprivate_key = %q", key),
		},
		{
			name: "integration_jira", new: NewIntegrationJiraResource, credential: integrationJiraCredential,
			options: "jiraConfigurationOptions", secretKey: "apiToken",
			owned:  "host = \"https://jira.example.com\"\nemail = \"jira@example.com\"",
			inline: "credentials = {\n token = %s\n}", secret: "placeholder-1",
			stored: "host = \"https://jira.example.com\"\nemail = \"jira@example.com\"\napi_token = \"placeholder\"",
		},
	}
}

const testPlaceholderWif = `credentials = {
  wif = {
    audience              = "//iam.googleapis.com/example"
    service_account_email = "mondoo@example.iam.gserviceaccount.com"
  }
}`

// orgAttribute puts the integration and its credentials into the organization.
func (c integrationCredentialCase) orgAttribute() string {
	if c.org == "" {
		return ""
	}
	return fmt.Sprintf("org_id = %q", c.org)
}

// scope is the MRN of the organization or space that the integration is in.
func (c integrationCredentialCase) scope() string {
	if c.org != "" {
		return orgPrefix + c.org
	}
	return spacePrefix + fakeCredentialSpace
}

func (c integrationCredentialCase) address() string {
	return "mondoo_" + c.name + ".test"
}

func (c integrationCredentialCase) credentialAddress(name string) string {
	return "mondoo_credential_" + c.credential.resources[0] + "." + name
}

func (c integrationCredentialCase) integration(attributes ...string) string {
	return fmt.Sprintf("resource \"mondoo_%s\" \"test\" {\nname = \"credential-test\"\n%s\n%s\n%s\n}\n",
		c.name, c.orgAttribute(), c.config, strings.Join(attributes, "\n"))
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
	return fmt.Sprintf("resource \"mondoo_credential_%s\" %q {\nname = \"credential-test-%s%s\"\n%s\n%s\n}\n", c.credential.resources[0], name, name, c.run, c.orgAttribute(), c.stored),
		"credential_mrn = " + c.credentialAddress(name) + ".mrn"
}

// otherCredential is like storedCredential, for a credential of the other kind.
func (c integrationCredentialCase) otherCredential() (config, ref string) {
	address := "mondoo_credential_" + c.otherKind
	return fmt.Sprintf("resource %q \"other\" {\nname = \"credential-test-other\"\n%s\n}\n", address, c.otherStored),
		"credential_mrn = " + address + ".other.mrn"
}

func (c integrationCredentialCase) withStoredCredential(name string) string {
	config, ref := c.storedCredential(name)
	return config + c.integration(ref)
}

// fakeIntegrationAPI adds integrations to fakeCredentialAPI. Like the real API,
// it stores an inline secret as a credential of its own (minted), writes a new
// inline secret into the credential in use, and refuses to switch an
// integration that keeps its secret itself or needs none, or to a credential of
// another kind. The integrationCredentialCase has the exceptions.
type fakeIntegrationAPI struct {
	*fakeCredentialAPI
	integrations sync.Mutex
	noMint       bool
	failReads    bool
	created      int
	inUse        map[string]string           // integration to credential
	names        map[string]string           // integration to name
	options      map[string]map[string]any   // integration to its options
	overwritten  []string                    // credentials that an inline secret was written into
	requests     []map[string]map[string]any // configuration options received
}

func (f *fakeIntegrationAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	var req graphqlRequest
	var input struct {
		Mrn, Name, ScopeMrn  string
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

	var tc integrationCredentialCase
	var ref, secret string
	var keyless bool
	var options map[string]any
	for name, sent := range input.ConfigurationOptions {
		// Some integrations have an object for each way to authenticate.
		options = maps.Clone(sent)
		for _, v := range sent {
			if object, ok := v.(map[string]any); ok {
				maps.Copy(options, object)
			}
		}
		if object, ok := sent["wifCredential"].(map[string]any); ok {
			options["wifAudience"], options["wifRoleArn"] = object["audience"], object["roleArn"]
		}
		f.requests = append(f.requests, map[string]map[string]any{name: options})
		options = maps.Clone(options)

		for _, tc = range integrationCredentialCases() {
			if tc.options == name {
				break
			}
		}
		ref, _ = options["credentialMrn"].(string)
		secret, _ = options[tc.secretKey].(string)
		useWif, _ := options["useWif"].(bool)
		wifAudience, _ := options["wifAudience"].(string)
		keyless = useWif || wifAudience != "" || options["wifCredential"] != nil || options["roleCredential"] != nil
	}
	if (ref != "" && secret != "") || (keyless && ref+secret != "") {
		fail("mutually exclusive")
		return
	}
	// A stored credential has its own value for what the request leaves empty.
	for name, value := range f.credentialValues(ref) {
		if sent, ok := options[name]; ok && sent == "" {
			options[name] = value
		}
	}

	switch {
	case strings.Contains(req.Query, "createClientIntegration("):
		if ref+secret == "" && !keyless {
			fail("a credential is required")
			return
		}
		f.created++
		scope, isOrg := strings.CutPrefix(input.ScopeMrn, orgPrefix)
		if isOrg {
			scope = "organizations/" + scope
		} else {
			scope = "spaces/" + fakeCredentialSpace
		}
		mrn := fmt.Sprintf("//integration.api.mondoo.app/%s/integrations/i%d", scope, f.created)
		if secret != "" && !f.noMint && !tc.neverStored {
			ref = f.mint("//captain.api.mondoo.app/"+scope, fmt.Sprintf("minted-i%d", f.created), tc.credential.resources[0])
		}
		f.inUse[mrn], f.names[mrn], f.options[mrn] = ref, input.Name, options
		answer("createClientIntegration", map[string]any{"integration": map[string]any{"mrn": mrn, "name": input.Name}})
	case strings.Contains(req.Query, "updateClientIntegrationConfiguration("):
		current := f.inUse[input.Mrn]
		switch {
		case ref != "" && current == "" && !tc.alwaysInPlace:
			fail("a separate migration")
			return
		case ref != "" && tc.otherKind != "" && f.kind(ref) != f.kind(current):
			fail("cannot be re-pointed")
			return
		case ref != "":
			f.inUse[input.Mrn] = ref
		case secret != "" && current != "":
			f.overwritten = append(f.overwritten, current)
		}
		f.names[input.Mrn], f.options[input.Mrn] = input.Name, options
		answer("updateClientIntegrationConfiguration", map[string]any{"name": input.Name})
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
		readable := map[string]any{}
		for key, v := range f.options[mrn] {
			if regexp.MustCompile(`[{,]` + key + `[,}]`).MatchString(req.Query) {
				readable[key] = v
			}
		}
		integration := map[string]any{"configurationOptions": readable}
		if asksCredentials {
			credentials := []any{}
			if inUse := f.inUse[mrn]; inUse != "" {
				credentials = append(credentials, map[string]any{"purpose": "default", "mrn": inUse})
			}
			integration["mrn"], integration["name"], integration["credentials"] = mrn, f.names[mrn], credentials
		}
		answer("clientIntegration", map[string]any{"integration": integration})
	default:
		fail("unexpected request: " + req.Query)
	}
}

// mint stores a credential for an inline secret.
func (f *fakeIntegrationAPI) mint(scope, id, resource string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := &fakeCredential{mrn: scope + "/credentials/" + id, scope: scope, name: id, secret: map[string]map[string]string{}}
	for _, tc := range credentialCases {
		if tc.suffix == resource {
			c.secret[tc.input] = map[string]string{}
		}
	}
	f.credentials[c.mrn] = c
	return c.mrn
}

func (f *fakeIntegrationAPI) kind(mrn string) any {
	f.mu.Lock()
	defer f.mu.Unlock()
	if c, ok := f.credentials[mrn]; ok {
		return c.node()["kind"]
	}
	return nil
}

func (f *fakeIntegrationAPI) credentialValues(mrn string) map[string]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	values := map[string]string{}
	if c, ok := f.credentials[mrn]; ok {
		for _, fields := range c.secret {
			maps.Copy(values, fields)
		}
	}
	return values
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
	t        *testing.T
	recorder *planRecorder
}

func (s recordingServer) ValidateResourceConfig(ctx context.Context, req *tfprotov6.ValidateResourceConfigRequest) (*tfprotov6.ValidateResourceConfigResponse, error) {
	resp, err := s.ProviderServer.ValidateResourceConfig(ctx, req)
	if resp != nil {
		s.checkNoSecrets(req.TypeName, resp.Diagnostics)
	}
	return resp, err
}

// checkNoSecrets fails the test if a message points at an inline secret, or at
// an object that has one. Terraform prints the source of what a message points
// at, also if it is sensitive.
func (s recordingServer) checkNoSecrets(typeName string, diags []*tfprotov6.Diagnostic) {
	for _, tc := range integrationCredentialCases() {
		if tc.address() != typeName+".test" {
			continue
		}
		for _, d := range diags {
			var names []string
			for _, step := range d.Attribute.Steps() {
				names = append(names, fmt.Sprint(step))
			}
			at := strings.Join(names, ".")
			for _, option := range tc.credential.inline {
				for _, secret := range option.secrets {
					if at != "" && strings.HasPrefix(secret.String()+".", at+".") {
						s.t.Errorf("%s: %q points at %s, so Terraform prints the secret", tc.name, d.Summary, at)
					}
				}
			}
		}
	}
}

func (s recordingServer) PlanResourceChange(ctx context.Context, req *tfprotov6.PlanResourceChangeRequest) (*tfprotov6.PlanResourceChangeResponse, error) {
	resp, err := s.ProviderServer.PlanResourceChange(ctx, req)
	if resp != nil {
		s.checkNoSecrets(req.TypeName, resp.Diagnostics)
		s.recorder.mu.Lock()
		defer s.recorder.mu.Unlock()
		for _, d := range resp.Diagnostics {
			if d.Severity == tfprotov6.DiagnosticSeverityWarning {
				s.recorder.warnings = append(s.recorder.warnings, d.Summary+": "+d.Detail)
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
		names:             map[string]string{},
		options:           map[string]map[string]any{},
	}
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	client, err := mondoov1.NewClient(option.WithEndpoint(srv.URL), option.WithoutAuthentication())
	require.NoError(t, err)

	recorder := &planRecorder{}
	return api, recorder, map[string]func() (tfprotov6.ProviderServer, error){
		"mondoo": func() (tfprotov6.ProviderServer, error) {
			// Like the real provider, a new client for every Terraform command.
			server, err := fakeCredentialFactories(&ExtendedGqlClient{Client: client, space: fakeCredentialSpace})["mondoo"]()
			return recordingServer{server, t, recorder}, err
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
			require.Contains(t, resp.Schema.Attributes, "credential_mrn")
			for _, option := range tc.credential.inline {
				for _, p := range []path.Path{option.path, path.Empty().AtName(option.path.Steps()[0].String())} {
					attribute, diags := resp.Schema.AttributeAtPath(context.Background(), p)
					require.False(t, diags.HasError(), diags)
					assert.True(t, attribute.IsOptional(), "%s is optional", p)
				}
				for _, p := range option.secrets {
					secret, diags := resp.Schema.AttributeAtPath(context.Background(), p)
					require.False(t, diags.HasError(), diags)
					assert.True(t, secret.IsSensitive(), "%s is sensitive", p)
				}
			}
			for _, o := range tc.credential.owned {
				attribute, ok := resp.Schema.Attributes[o.name].(schema.StringAttribute)
				require.True(t, ok, o.name)
				assert.True(t, attribute.Optional, "%s is optional", o.name)
			}
		})
	}
}

// TestIntegrationCredentialCasesAreComplete makes sure that the tests of this
// file cover every resource with a credential_mrn.
func TestIntegrationCredentialCasesAreComplete(t *testing.T) {
	ctx := context.Background()
	covered := map[string]bool{}
	for _, tc := range integrationCredentialCases() {
		covered["mondoo_"+tc.name] = true
	}
	for _, newResource := range New("test")().Resources(ctx) {
		r := newResource()
		name, s := &fwresource.MetadataResponse{}, &fwresource.SchemaResponse{}
		r.Metadata(ctx, fwresource.MetadataRequest{ProviderTypeName: "mondoo"}, name)
		r.Schema(ctx, fwresource.SchemaRequest{}, s)
		if _, ok := s.Schema.Attributes["credential_mrn"]; ok {
			assert.True(t, covered[name.TypeName], "add %s to integrationCredentialCases", name.TypeName)
		}
	}
}

// TestIntegrationCredentialOptions validates an integration with several inline
// options: two in the same object, one of them without a secret, and one next
// to it.
func TestIntegrationCredentialOptions(t *testing.T) {
	ctx := context.Background()
	object := path.Root("credentials")
	c := integrationCredential{
		resources: []string{"aws"},
		inline: []inlineCredential{
			{path: object.AtName("key"), secrets: []path.Path{object.AtName("key").AtName("secret_key")}},
			{path: object.AtName("role")},
			{path: path.Root("inline_key"), secrets: []path.Path{path.Root("inline_key")}},
			{path: path.Root("keyless")},
		},
	}
	key := schema.SingleNestedAttribute{Optional: true, Attributes: map[string]schema.Attribute{
		"secret_key": schema.StringAttribute{Optional: true, Sensitive: true},
	}}
	s := schema.Schema{Attributes: map[string]schema.Attribute{
		"credential_mrn": c.attribute(),
		"inline_key":     schema.StringAttribute{Optional: true, Sensitive: true},
		"keyless":        schema.BoolAttribute{Optional: true},
		"credentials": schema.SingleNestedAttribute{Optional: true, Attributes: map[string]schema.Attribute{
			"key": key, "role": schema.StringAttribute{Optional: true},
		}},
	}}
	root := s.Type().TerraformType(ctx).(tftypes.Object)
	credentialsType := root.AttributeTypes["credentials"].(tftypes.Object)
	keyType := credentialsType.AttributeTypes["key"]
	str := func(v any) tftypes.Value { return tftypes.NewValue(tftypes.String, v) }
	noKey := tftypes.NewValue(keyType, nil)
	secretKey := tftypes.NewValue(keyType, map[string]tftypes.Value{"secret_key": str("placeholder")})
	credentials := func(key, role tftypes.Value) tftypes.Value {
		return tftypes.NewValue(credentialsType, map[string]tftypes.Value{"key": key, "role": role})
	}
	none, unknown := tftypes.NewValue(credentialsType, nil), tftypes.NewValue(credentialsType, tftypes.UnknownValue)

	const missing, conflict = "Missing Credential", "Conflicting Credentials"
	for name, tc := range map[string]struct {
		ref, inlineKey any
		keyless        any
		credentials    tftypes.Value
		validate, plan string // expected error
		secret         string // recommended to be replaced
	}{
		"nothing":                     {credentials: none, validate: missing, plan: missing},
		"empty object":                {credentials: credentials(noKey, str(nil)), validate: missing, plan: missing},
		"reference":                   {ref: "mrn", credentials: none},
		"secret":                      {credentials: credentials(secretKey, str(nil)), secret: "credentials.key.secret_key"},
		"option without a secret":     {credentials: credentials(noKey, str("role"))},
		"secret next to the object":   {inlineKey: "placeholder", credentials: none, secret: "inline_key"},
		"two options in the object":   {credentials: credentials(secretKey, str("role")), validate: conflict, plan: conflict, secret: "credentials.key.secret_key"},
		"two options, not the same":   {inlineKey: "placeholder", credentials: credentials(noKey, str("role")), validate: conflict, plan: conflict, secret: "inline_key"},
		"reference and no secret":     {ref: "mrn", credentials: credentials(noKey, str("role")), validate: conflict, plan: conflict},
		"switched on":                 {keyless: true, credentials: none},
		"switched off":                {keyless: false, credentials: none, validate: missing, plan: missing},
		"switched off, secret":        {keyless: false, inlineKey: "placeholder", credentials: none, secret: "inline_key"},
		"switched off, reference":     {keyless: false, ref: "mrn", credentials: none},
		"switched on, secret":         {keyless: true, inlineKey: "placeholder", credentials: none, validate: conflict, plan: conflict, secret: "inline_key"},
		"switched on, reference":      {keyless: true, ref: "mrn", credentials: none, validate: conflict, plan: conflict},
		"unknown switch, reference":   {keyless: tftypes.UnknownValue, ref: "mrn", credentials: none, plan: conflict},
		"unknown object":              {credentials: unknown},
		"reference, unknown object":   {ref: "mrn", credentials: unknown, plan: conflict},
		"unknown reference and a key": {ref: tftypes.UnknownValue, inlineKey: "placeholder", credentials: none, plan: conflict, secret: "inline_key"},
	} {
		t.Run(name, func(t *testing.T) {
			config := tfsdk.Config{Schema: s, Raw: tftypes.NewValue(root, map[string]tftypes.Value{
				"credential_mrn": str(tc.ref), "inline_key": str(tc.inlineKey), "credentials": tc.credentials,
				"keyless": tftypes.NewValue(tftypes.Bool, tc.keyless),
			})}
			for planning, want := range map[bool]string{false: tc.validate, true: tc.plan} {
				var got []string
				for _, d := range c.validate(ctx, config, planning) {
					got = append(got, d.Summary())
				}
				assert.Equal(t, want, strings.Join(got, ", "), "planning: %t", planning)
			}
			secret, diags := c.changedSecret(ctx, config, nil)
			require.False(t, diags.HasError(), diags)
			if tc.secret == "" {
				assert.Nil(t, secret)
			} else if assert.NotNil(t, secret) {
				assert.Equal(t, tc.secret, secret.String())
			}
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
					for _, key := range []string{"accessKey", "accessKeyId", "fingerprint", "useWif", "wifAudience"} {
						if wantRef && options[key] != nil {
							return fmt.Errorf("inline values next to the reference: %v", options)
						}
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

			switchAction, switchWarned := plancheck.ResourceActionUpdate, warned()
			beforeSwitch := []statecheck.StateCheck{mrn.same()}
			if tc.neverStored {
				switchAction, switchWarned, beforeSwitch = plancheck.ResourceActionReplace, warned(replacedWarning), nil
			}

			steps := []resource.TestStep{{
				Config:            inline,
				ConfigPlanChecks:  expectAction(tc.address(), plancheck.ResourceActionCreate),
				ConfigStateChecks: beforeSwitch,
				Check:             resource.ComposeTestCheckFunc(sent(tc.secret, false), warned(recommendedWarning)),
			}}
			if !tc.renameReplaces {
				steps = append(steps, resource.TestStep{
					// Unrelated changes don't repeat the recommendation.
					Config:           strings.Replace(inline, "credential-test", "renamed", 1),
					ConfigPlanChecks: expectAction(tc.address(), plancheck.ResourceActionUpdate),
					Check:            warned(),
				}, resource.TestStep{Config: inline})
			}
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: factories,
				Steps: append(steps, []resource.TestStep{
					{
						// The credential is created in the same apply, so its mrn is unknown.
						Config:            tc.withStoredCredential("a"),
						ConfigPlanChecks:  expectAction(tc.address(), switchAction),
						ConfigStateChecks: []statecheck.StateCheck{mrn.same()},
						Check: resource.ComposeTestCheckFunc(sent(nil, true), switchWarned,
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
						ExpectError: regexp.MustCompile(`Can't Go Back to an Inline Credential`),
					},
					{
						Config:           inline,
						Taint:            []string{tc.address()},
						ConfigPlanChecks: expectAction(tc.address(), plancheck.ResourceActionReplace),
						Check:            sent(tc.secret, false),
					},
				}...),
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
			action := plancheck.ResourceActionReplace
			if tc.alwaysInPlace {
				action = plancheck.ResourceActionUpdate
			}
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: factories,
				Steps: []resource.TestStep{
					{Config: tc.withInlineSecret()},
					{
						Config:           tc.withStoredCredential("a"),
						ConfigPlanChecks: expectAction(tc.address(), action),
						Check: func(*terraform.State) error {
							if got := plans.take(); strings.Contains(strings.Join(got, "\n"), replacedWarning) == tc.alwaysInPlace {
								return fmt.Errorf("unexpected warnings %q", got)
							}
							return nil
						},
					},
				},
			})
		})
	}
}

// TestIntegrationSwitchCredentialChecked switches an integration that keeps its
// secret itself to a credential that exists already. Terraform deletes the
// integration before the API sees the credential, so the plan has to refuse what
// the API would refuse.
func TestIntegrationSwitchCredentialChecked(t *testing.T) {
	const organization = orgPrefix + "other-org"
	for _, tc := range integrationCredentialCases() {
		space, accepted := tc.scope(), tc.credential.resources[0]
		for name, c := range map[string]struct {
			scope, resource string // of the credential
			before, after   string // where the integration is
			mrn             string // instead of the credential's own
			fail            string // error of the lookup
			want            string // expected error
			on              string // the integration to test, or all of them
			stored          bool   // the API stored the inline secret as a credential
		}{
			"same scope":        {scope: space, resource: accepted},
			"other scope":       {scope: organization, resource: accepted, want: `to\s+exactly\s+the\s+same`},
			"same organization": {scope: organization, resource: accepted, before: `org_id = "other-org"`, after: `org_id = "other-org"`, on: "integration_okta"},
			"space, in an organization": {
				scope: space, resource: accepted, before: `org_id = "other-org"`, after: `org_id = "other-org"`, want: `to\s+exactly\s+the\s+same`, on: "integration_okta",
			},
			"same scope_mrn": {
				scope: organization, resource: accepted, before: `scope_mrn = "` + organization + `"`, after: `scope_mrn = "` + organization + `"`, on: "export_bigquery",
			},
			"other scope_mrn": {
				scope: space, resource: accepted, before: `scope_mrn = "` + organization + `"`, after: `scope_mrn = "` + organization + `"`, want: `to\s+exactly\s+the\s+same`, on: "export_bigquery",
			},
			"moved with the credential": {scope: organization, resource: accepted, after: `org_id = "other-org"`, on: "integration_okta"},
			"unknown space": {
				scope: spacePrefix + "other-space", resource: accepted, after: "space_id = terraform_data.space.output", on: "integration_okta",
			},
			"other kind": {scope: space, resource: "slack", want: "is\\s+a\\s+`mondoo_credential_slack`", on: "integration_okta"},
			"missing":    {scope: space, resource: accepted, mrn: space + "/credentials/missing", want: `doesn't\s+exist`, on: "integration_okta"},
			"not an MRN": {scope: space, resource: accepted, mrn: "missing", want: `not\s+a\s+credential\s+MRN`, on: "integration_okta"},
			"other kind and scope": {
				scope: organization, resource: "entra_client_secret", want: `to\s+exactly\s+the\s+same`, on: "integration_azure", stored: true,
			},
			"lookup refused": {scope: space, resource: accepted, fail: "try again", want: `try\s+again`, on: "integration_okta"},
		} {
			if (c.on != "" && c.on != tc.name) || tc.credential.alwaysInPlace {
				continue
			}
			t.Run(tc.name+"/"+name, func(t *testing.T) {
				t.Parallel()
				api, _, factories := newFakeIntegrationAPI(t)
				api.noMint = !c.stored
				mrn := api.mint(c.scope, "known", c.resource)
				if c.mrn != "" {
					mrn = c.mrn
				}
				if c.fail != "" {
					api.fail["credentialsV2"] = c.fail
				}
				before := tc.integration(tc.owned, tc.inlineSecret(fmt.Sprintf("%q", tc.secret)), c.before)
				change := resource.TestStep{
					Config: "resource \"terraform_data\" \"space\" {\ninput = \"other-space\"\n}\n" +
						tc.integration(fmt.Sprintf("credential_mrn = %q", mrn), c.after),
				}
				if c.want == "" {
					change.ConfigPlanChecks = resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(tc.address(), plancheck.ResourceActionReplace),
					}}
				} else {
					change.ExpectError = regexp.MustCompile(`(?s)Can't Replace the Integration.*` + c.want)
				}
				steps := []resource.TestStep{{Config: before}, change}
				if c.want != "" {
					steps = append(steps, resource.TestStep{
						Config:           before,
						ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
					})
				}
				resource.UnitTest(t, resource.TestCase{ProtoV6ProviderFactories: factories, Steps: steps})
				if want := map[bool]int{true: 2, false: 1}[c.want == ""]; api.created != want {
					t.Errorf("created %d integrations, want %d", api.created, want)
				}
			})
		}
	}
}

// TestIntegrationSwitchCredentialKind switches between credentials of different
// kinds. If the plan can't tell the kind yet, the apply fails, and the next plan
// gets it right.
func TestIntegrationSwitchCredentialKind(t *testing.T) {
	for _, tc := range integrationCredentialCases() {
		if tc.otherKind == "" {
			continue
		}
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, plans, factories := newFakeIntegrationAPI(t)
			replaced := func(reason string) resource.TestCheckFunc {
				return func(*terraform.State) error {
					if got := strings.Join(plans.take(), "\n"); !strings.Contains(got, replacedWarning) || !strings.Contains(got, reason) {
						return fmt.Errorf("no warning with %q in %q", reason, got)
					}
					return nil
				}
			}
			const kind, notStored = "`mondoo_credential_%s`, and Mondoo can't switch it to a `mondoo_credential_%s`", "doesn't use a stored credential yet"
			fromInline := fmt.Sprintf(kind, tc.credential.resources[0], tc.otherKind)
			if tc.neverStored {
				fromInline = notStored
			}
			other, otherRef := tc.otherCredential()
			stored := other + tc.withStoredCredential("a")
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: factories,
				Steps: []resource.TestStep{
					{Config: other + tc.withInlineSecret()},
					{
						Config:           other + tc.integration(otherRef),
						ConfigPlanChecks: expectAction(tc.address(), plancheck.ResourceActionReplace),
						Check:            replaced(fromInline),
					},
					{
						Config: stored,
						ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
							plancheck.ExpectResourceAction(tc.address(), plancheck.ResourceActionUpdate),
						}},
						ExpectError: regexp.MustCompile(`(?s)Can't Switch the Integration in Place.*Apply\s+again`),
					},
					{
						Config:           stored,
						ConfigPlanChecks: expectAction(tc.address(), plancheck.ResourceActionReplace),
						Check:            replaced(fmt.Sprintf(kind, tc.otherKind, tc.credential.resources[0])),
					},
				},
			})
		})
	}
}

// TestIntegrationSwitchFromKeyless moves an integration that has no secret, such
// as one with workload identity federation, to a stored credential and back.
func TestIntegrationSwitchFromKeyless(t *testing.T) {
	for _, tc := range integrationCredentialCases() {
		if tc.keyless == "" {
			continue
		}
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, plans, factories := newFakeIntegrationAPI(t)
			warnings := func(want string) resource.TestCheckFunc {
				return func(*terraform.State) error {
					if got := strings.Join(plans.take(), "\n"); !strings.Contains(got, want) || (want == "") != (got == "") {
						return fmt.Errorf("got warnings %q, want %q", got, want)
					}
					return nil
				}
			}
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: factories,
				Steps: []resource.TestStep{
					{Config: tc.integration(tc.owned, tc.keyless), Check: warnings("")},
					{
						Config:           tc.withStoredCredential("a"),
						ConfigPlanChecks: expectAction(tc.address(), plancheck.ResourceActionReplace),
						Check:            warnings(replacedWarning),
					},
					{
						Config:      tc.integration(tc.owned, tc.keyless),
						ExpectError: regexp.MustCompile(`(?s)Can't Go Back to an Inline Credential.*keep\s+using\s+it`),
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

// TestIntegrationSwitchCredentialKindUnchecked fails the lookup of the kinds.
func TestIntegrationSwitchCredentialKindUnchecked(t *testing.T) {
	for _, tc := range integrationCredentialCases() {
		if tc.otherKind == "" || tc.neverStored {
			continue
		}
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			api, plans, factories := newFakeIntegrationAPI(t)
			known := api.mint("//captain.api.mondoo.app/spaces/"+fakeCredentialSpace, "known", tc.credential.resources[0])
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: factories,
				Steps: []resource.TestStep{
					{Config: tc.withInlineSecret()},
					{
						PreConfig:        func() { api.fail["credentialsV2"] = "try again" },
						Config:           tc.integration(fmt.Sprintf("credential_mrn = %q", known)),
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
		})
	}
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
			mrn := "//integration.api.mondoo.app/spaces/" + fakeCredentialSpace + "/integrations/existing"
			if tc.org != "" {
				mrn = "//integration.api.mondoo.app/organizations/" + tc.org + "/integrations/existing"
			}
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: factories,
				Steps:                    []resource.TestStep{{Config: tc.withInlineSecret()}},
			})
			api.inUse[mrn], api.names[mrn], api.options[mrn] = "minted-"+mrn, "credential-test", api.lastRequest(tc.options)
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
	attributeName := regexp.MustCompile(`(?m)^(\w+) = `)
	// What a stored credential also has, but an inline secret works without.
	optional := []string{"base_url", "cloud"}
	const either = `(?s)Conflicting Credentials.*Set\s+only\s+one\s+of`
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
			"empty reference":            {Config: tc.integration(tc.owned, `credential_mrn = ""`), ExpectError: regexp.MustCompile(`Missing Credential`)},
		}
		for _, match := range attributeName.FindAllStringSubmatch(tc.owned, -1) {
			if name := match[1]; !slices.Contains(optional, name) {
				missing := regexp.MustCompile("`" + name + "` is required")
				steps["inline secret without "+name] = resource.TestStep{Config: tc.integration(secret), ExpectError: missing}
				if tc.keyless != "" {
					steps["keyless without "+name] = resource.TestStep{Config: tc.integration(tc.keyless), ExpectError: missing}
				}
			}
		}
		if tc.keyless != "" {
			steps["both, keyless"] = resource.TestStep{Config: tc.integration(knownRef, tc.keyless), ExpectError: regexp.MustCompile(either)}
			steps["keyless, unknown reference"] = resource.TestStep{Config: credential + tc.integration(ref, tc.keyless), ExpectError: regexp.MustCompile(either)}
		}
		if tc.credential.inline[0].path.Steps()[0].Equal(path.PathStepAttributeName("credentials")) {
			// The API answers this one, because both attributes are optional and the
			// integration never checked them.
			if tc.name != "integration_sentinel_one" {
				steps["empty object"] = resource.TestStep{Config: tc.integration(tc.owned, "credentials = {}"), ExpectError: regexp.MustCompile(`Missing Credential|Incorrect\s+attribute\s+value\s+type`)}
			}
			steps["both, unknown object"] = resource.TestStep{
				Config:      "resource \"terraform_data\" \"test\" {\n" + strings.Replace(secret, "credentials", "input", 1) + "\n}\n" + tc.integration(knownRef, "credentials = terraform_data.test.output"),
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

		withScope := &fwresource.SchemaResponse{}
		tc.new().Schema(context.Background(), fwresource.SchemaRequest{}, withScope)
		if _, ok := withScope.Schema.Attributes["scope_mrn"]; ok {
			inPlatform := tc
			inPlatform.org = ""
			scope := fmt.Sprintf("scope_mrn = %q", platformMrn)
			refused := regexp.MustCompile(`No Stored Credentials at Platform Scope`)
			steps["platform"] = resource.TestStep{Config: inPlatform.integration(scope, knownRef), ExpectError: refused}
			steps["platform, unknown reference"] = resource.TestStep{Config: credential + inPlatform.integration(scope, ref), ExpectError: refused}
			steps["platform, inline secret"] = resource.TestStep{Config: inPlatform.integration(scope, secret)}
		}

		for name, step := range steps {
			// The plan has to fail, not the apply after it created the credential.
			step.PlanOnly = step.ExpectError != nil
			t.Run(tc.name+"/"+name, func(t *testing.T) {
				t.Parallel()
				_, plans, factories := newFakeIntegrationAPI(t)
				resource.UnitTest(t, resource.TestCase{ProtoV6ProviderFactories: factories, Steps: []resource.TestStep{step}})
				if strings.HasPrefix(name, "owned attribute") && step.ExpectError == nil {
					assert.Contains(t, strings.Join(plans.take(), "\n"), noEffectWarning)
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

func accIntegrationCredentialCases(t *testing.T) []integrationCredentialCase {
	t.Helper()
	orgID, err := getOrgId()
	require.NoError(t, err)
	// The organization is shared between concurrent test runs.
	run := "-" + acctest.RandStringFromCharSet(8, acctest.CharSetAlphaNum)
	cases := integrationCredentialCases()
	for i := range cases {
		cases[i].run = run
		if cases[i].org != "" {
			cases[i].org = orgID
		}
	}
	return cases
}

// TestAccIntegrationSwitchToCredential moves every integration from its inline
// secret to a credential that is created in the same apply, and back.
func TestAccIntegrationSwitchToCredential(t *testing.T) {
	cases := accIntegrationCredentialCases(t)
	provider := fmt.Sprintf("provider \"mondoo\" {\n  space = %q\n}\n", accSpace.ID())
	inline, stored := provider, provider
	created := map[string]string{} // integration to the credential that the API made from the inline secret

	var createChecks, switchChecks []plancheck.PlanCheck
	var sameBefore, sameAfter []statecheck.StateCheck
	for _, tc := range cases {
		inline += tc.withInlineSecret()
		stored += tc.withStoredCredential(tc.name)
		createChecks = append(createChecks, plancheck.ExpectResourceAction(tc.address(), plancheck.ResourceActionCreate))
		if tc.neverStored {
			switchChecks = append(switchChecks, plancheck.ExpectResourceAction(tc.address(), plancheck.ResourceActionReplace))
			continue
		}
		switchChecks = append(switchChecks, plancheck.ExpectResourceAction(tc.address(), plancheck.ResourceActionUpdate))
		mrn := newCompareMrn(tc.address())
		sameBefore, sameAfter = append(sameBefore, mrn.same()), append(sameAfter, mrn.same())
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
		want, err := credentialMrn(tc.credentialAddress(tc.name))(s)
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
				ConfigStateChecks: sameBefore,
				Check: eachIntegration(func(tc integrationCredentialCase, _ *terraform.State, inUse string) error {
					if (inUse == "") != tc.neverStored {
						return fmt.Errorf("the API stored the inline secret as credential %q", inUse)
					}
					created[tc.name] = inUse
					return nil
				}),
			},
			{
				Config:            stored,
				ConfigPlanChecks:  resource.ConfigPlanChecks{PreApply: switchChecks, PostApplyPostRefresh: noFurtherChange},
				ConfigStateChecks: sameAfter,
				Check:             usesStored,
			},
			{
				Config:      inline,
				ExpectError: regexp.MustCompile(`Can't Go Back to an Inline Credential`),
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
	for _, tc := range accIntegrationCredentialCases(t) {
		credential, ref := tc.storedCredential(tc.name)
		config += credential + tc.integration(ref)
		checks = append(checks, func(s *terraform.State) error {
			want, err := credentialMrn(tc.credentialAddress(tc.name))(s)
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
