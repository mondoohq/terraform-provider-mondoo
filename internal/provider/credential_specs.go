// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package provider

import (
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	mondoov1 "go.mondoo.com/mondoo-go"
)

// credentialSpec describes one credential kind and its resource,
// mondoo_credential_<suffix>.
type credentialSpec struct {
	suffix      string
	kind        mondoov1.CredentialV2Kind
	description string
	fields      []credentialField
	secretInput func(credentialValues) mondoov1.CredentialV2SecretInput
}

// credentialResourceName names the resource for a credential kind, for a
// sentence.
func credentialResourceName(kind mondoov1.CredentialV2Kind) string {
	for _, spec := range credentialSpecs {
		if spec.kind == kind {
			return "`mondoo_credential_" + spec.suffix + "`"
		}
	}
	return string(kind) + " credential"
}

// credentialField is a field of a credential kind. All of them are strings.
type credentialField struct {
	name        string
	description string
	secret      bool
	optional    bool
	// rewritten marks a field that the API stores in another form than it was
	// given, such as a URL for a region name. State keeps the configured value,
	// because the stored one would show up as a change in every plan.
	rewritten  bool
	validators []validator.String
}

// apiName is the attribute name in camel case, as the API spells it.
func (f credentialField) apiName() string {
	words := strings.Split(f.name, "_")
	for i, word := range words[1:] {
		words[i+1] = strings.ToUpper(word[:1]) + word[1:]
	}
	return strings.Join(words, "")
}

// The API trims these identifiers, so a padded one would never match its
// configuration again.
var noWhitespace = stringvalidator.RegexMatches(regexp.MustCompile(`^\S+$`), "must not contain whitespace")

var entraTenantID = credentialField{
	name:        "tenant_id",
	description: "Directory (tenant) ID, as a GUID or a domain name such as `contoso.onmicrosoft.com`.",
	validators:  []validator.String{noWhitespace},
}

var entraClientID = credentialField{
	name:        "client_id",
	description: "Application (client) ID of the app registration.",
	validators:  []validator.String{noWhitespace},
}

var credentialSpecs = []credentialSpec{
	{
		suffix:      "aws",
		kind:        mondoov1.CredentialV2KindAws,
		description: "AWS access key, stored in Mondoo.",
		fields: []credentialField{
			{name: "access_key_id", description: "AWS access key ID."},
			{name: "secret_access_key", description: "AWS secret access key.", secret: true},
			{name: "region", description: "Default AWS region. If not set, `us-east-1` is used.", optional: true},
		},
		secretInput: func(v credentialValues) mondoov1.CredentialV2SecretInput {
			return mondoov1.CredentialV2SecretInput{Aws: &mondoov1.AwsCredentialV2Input{
				AccessKeyId:     v.required("access_key_id"),
				SecretAccessKey: v.required("secret_access_key"),
				Region:          v.optional("region"),
			}}
		},
	},
	{
		suffix:      "gcp_service_account",
		kind:        mondoov1.CredentialV2KindGcpServiceAccount,
		description: "Google Cloud service account key, stored in Mondoo.",
		fields: []credentialField{
			{
				name:        "credentials_json",
				description: "Service account key as JSON: the unchanged file that Google Cloud creates for the key, with `\"type\": \"service_account\"`.",
				secret:      true,
			},
		},
		secretInput: func(v credentialValues) mondoov1.CredentialV2SecretInput {
			return mondoov1.CredentialV2SecretInput{GcpServiceAccount: &mondoov1.GcpServiceAccountCredentialV2Input{
				CredentialsJson: v.required("credentials_json"),
			}}
		},
	},
	{
		suffix:      "entra_client_secret",
		kind:        mondoov1.CredentialV2KindEntraClientSecret,
		description: "Microsoft Entra ID app registration with a client secret, stored in Mondoo.",
		fields: []credentialField{
			entraTenantID,
			entraClientID,
			{name: "client_secret", description: "Value of the client secret, not its secret ID.", secret: true},
		},
		secretInput: func(v credentialValues) mondoov1.CredentialV2SecretInput {
			return mondoov1.CredentialV2SecretInput{EntraClientSecret: &mondoov1.EntraClientSecretCredentialV2Input{
				TenantId:     v.required("tenant_id"),
				ClientId:     v.required("client_id"),
				ClientSecret: v.required("client_secret"),
			}}
		},
	},
	{
		suffix:      "entra_certificate",
		kind:        mondoov1.CredentialV2KindEntraCertificate,
		description: "Microsoft Entra ID app registration with a certificate, stored in Mondoo.",
		fields: []credentialField{
			entraTenantID,
			entraClientID,
			{
				name:        "certificate",
				description: "The certificate registered on the app and its private key, together in PEM format. The key must be an unencrypted RSA key (PKCS#1 or PKCS#8).",
				secret:      true,
			},
		},
		secretInput: func(v credentialValues) mondoov1.CredentialV2SecretInput {
			return mondoov1.CredentialV2SecretInput{EntraCertificate: &mondoov1.EntraCertificateCredentialV2Input{
				TenantId:    v.required("tenant_id"),
				ClientId:    v.required("client_id"),
				Certificate: v.required("certificate"),
			}}
		},
	},
	{
		suffix:      "github_pat",
		kind:        mondoov1.CredentialV2KindGithubPat,
		description: "GitHub personal access token, stored in Mondoo.",
		fields: []credentialField{
			{name: "token", description: "GitHub personal access token.", secret: true},
			{
				name:        "base_url",
				description: "URL of the GitHub Enterprise Server that the token belongs to, for example `https://github.example.com`. Leave it out for github.com.",
				optional:    true,
			},
		},
		secretInput: func(v credentialValues) mondoov1.CredentialV2SecretInput {
			return mondoov1.CredentialV2SecretInput{GithubPat: &mondoov1.GithubPatCredentialV2Input{
				Token:   v.required("token"),
				BaseUrl: v.optional("base_url"),
			}}
		},
	},
	{
		suffix:      "gitlab_token",
		kind:        mondoov1.CredentialV2KindGitlabToken,
		description: "GitLab personal, group or project access token, stored in Mondoo.",
		fields: []credentialField{
			{name: "token", description: "GitLab access token.", secret: true},
			{
				name:        "base_url",
				description: "URL of the self-managed GitLab instance that the token belongs to, for example `https://gitlab.example.com`. Leave it out for gitlab.com.",
				optional:    true,
			},
		},
		secretInput: func(v credentialValues) mondoov1.CredentialV2SecretInput {
			return mondoov1.CredentialV2SecretInput{GitlabToken: &mondoov1.GitlabTokenCredentialV2Input{
				Token:   v.required("token"),
				BaseUrl: v.optional("base_url"),
			}}
		},
	},
	{
		suffix:      "slack",
		kind:        mondoov1.CredentialV2KindSlack,
		description: "Slack bot token, stored in Mondoo.",
		fields: []credentialField{
			{name: "bot_token", description: "Slack bot token.", secret: true},
		},
		secretInput: func(v credentialValues) mondoov1.CredentialV2SecretInput {
			return mondoov1.CredentialV2SecretInput{Slack: &mondoov1.SlackCredentialV2Input{
				BotToken: v.required("bot_token"),
			}}
		},
	},
	{
		suffix:      "shodan_api_key",
		kind:        mondoov1.CredentialV2KindShodanApiKey,
		description: "Shodan API key, stored in Mondoo.",
		fields: []credentialField{
			{name: "api_key", description: "Shodan API key, from the Shodan account page.", secret: true},
		},
		secretInput: func(v credentialValues) mondoov1.CredentialV2SecretInput {
			return mondoov1.CredentialV2SecretInput{ShodanApiKey: &mondoov1.ShodanApiKeyCredentialV2Input{
				ApiKey: v.required("api_key"),
			}}
		},
	},
	{
		suffix:      "okta_api_token",
		kind:        mondoov1.CredentialV2KindOktaApiToken,
		description: "Okta API token, stored in Mondoo.",
		fields: []credentialField{
			{name: "domain", description: "Domain of the Okta organization that the token belongs to, for example `dev-123456.okta.com`."},
			{name: "api_token", description: "Okta API token.", secret: true},
		},
		secretInput: func(v credentialValues) mondoov1.CredentialV2SecretInput {
			return mondoov1.CredentialV2SecretInput{OktaApiToken: &mondoov1.OktaApiTokenCredentialV2Input{
				Domain:   v.required("domain"),
				ApiToken: v.required("api_token"),
			}}
		},
	},
	{
		suffix:      "oci_api_key",
		kind:        mondoov1.CredentialV2KindOciApiKey,
		description: "Oracle Cloud Infrastructure (OCI) API signing key, stored in Mondoo.",
		fields: []credentialField{
			{name: "tenancy_ocid", description: "OCID of the tenancy that the user belongs to."},
			{name: "user_ocid", description: "OCID of the user that the API key was uploaded for."},
			{name: "region", description: "Home region of the tenancy, for example `us-phoenix-1`."},
			{name: "fingerprint", description: "Fingerprint of the API key, as shown in the OCI console."},
			{
				name:        "private_key",
				description: "Private key of the API key in PEM format, including the `BEGIN` and `END` lines. Must be an RSA key (PKCS#1 or PKCS#8) without a passphrase.",
				secret:      true,
			},
		},
		secretInput: func(v credentialValues) mondoov1.CredentialV2SecretInput {
			return mondoov1.CredentialV2SecretInput{OciApiKey: &mondoov1.OciApiKeyCredentialV2Input{
				TenancyOcid: v.required("tenancy_ocid"),
				UserOcid:    v.required("user_ocid"),
				Region:      v.required("region"),
				Fingerprint: v.required("fingerprint"),
				PrivateKey:  v.required("private_key"),
			}}
		},
	},
	{
		suffix:      "crowdstrike",
		kind:        mondoov1.CredentialV2KindCrowdstrike,
		description: "CrowdStrike Falcon API client, stored in Mondoo.",
		fields: []credentialField{
			{name: "client_id", description: "Client ID of the Falcon API client."},
			{name: "client_secret", description: "Client secret of the Falcon API client.", secret: true},
			{
				name: "base_url",
				description: "CrowdStrike cloud to connect to: a region (`us-1`, `us-2`, `us-3`, `eu-1`, `us-gov-1` or `us-gov-2`), " +
					"the URL of the Falcon console, or the `https://` URL of a custom API endpoint, which receives the client secret. " +
					"Leave it out to detect the region (recommended).",
				optional:  true,
				rewritten: true,
			},
		},
		secretInput: func(v credentialValues) mondoov1.CredentialV2SecretInput {
			return mondoov1.CredentialV2SecretInput{Crowdstrike: &mondoov1.CrowdstrikeCredentialV2Input{
				ClientId:     v.required("client_id"),
				ClientSecret: v.required("client_secret"),
				BaseUrl:      v.optional("base_url"),
			}}
		},
	},
	{
		suffix:      "sentinelone",
		kind:        mondoov1.CredentialV2KindSentinelone,
		description: "SentinelOne API token, stored in Mondoo.",
		fields: []credentialField{
			{name: "host", description: "URL of the SentinelOne management console, for example `https://example.sentinelone.net`.", rewritten: true},
			{name: "api_token", description: "API token of a SentinelOne service user.", secret: true},
		},
		secretInput: func(v credentialValues) mondoov1.CredentialV2SecretInput {
			return mondoov1.CredentialV2SecretInput{Sentinelone: &mondoov1.SentineloneCredentialV2Input{
				Host:     v.required("host"),
				ApiToken: v.required("api_token"),
			}}
		},
	},
	{
		suffix:      "jira",
		kind:        mondoov1.CredentialV2KindJira,
		description: "Jira Cloud account email and API token, stored in Mondoo.",
		fields: []credentialField{
			{name: "host", description: "URL of the Jira site, for example `https://example.atlassian.net`."},
			{name: "email", description: "Email address of the Atlassian account that created the token."},
			{name: "api_token", description: "Atlassian API token.", secret: true},
			{
				name:        "cloud_id",
				description: "Cloud ID of the Jira site, from `https://<site>/_edge/tenant_info`. Required if the API token has scopes.",
				optional:    true,
			},
		},
		secretInput: func(v credentialValues) mondoov1.CredentialV2SecretInput {
			return mondoov1.CredentialV2SecretInput{Jira: &mondoov1.JiraCredentialV2Input{
				Host:     v.required("host"),
				Email:    v.required("email"),
				ApiToken: v.required("api_token"),
				CloudId:  v.optional("cloud_id"),
			}}
		},
	},
	{
		suffix:      "jira_data_center_basic",
		kind:        mondoov1.CredentialV2KindJiraDataCenterBasic,
		description: "Jira Data Center username and password, stored in Mondoo.",
		fields: []credentialField{
			{name: "host", description: "URL of the Jira site including its context path, if it has one, for example `https://jira.example.com`."},
			{name: "username", description: "Username of the Jira account."},
			{name: "password", description: "Password of the Jira account.", secret: true},
		},
		secretInput: func(v credentialValues) mondoov1.CredentialV2SecretInput {
			return mondoov1.CredentialV2SecretInput{JiraDataCenterBasic: &mondoov1.JiraDataCenterBasicCredentialV2Input{
				Host:     v.required("host"),
				Username: v.required("username"),
				Password: v.required("password"),
			}}
		},
	},
	{
		suffix:      "jira_data_center_pat",
		kind:        mondoov1.CredentialV2KindJiraDataCenterPat,
		description: "Jira Data Center personal access token, stored in Mondoo.",
		fields: []credentialField{
			{name: "host", description: "URL of the Jira site including its context path, if it has one, for example `https://jira.example.com`."},
			{name: "token", description: "Jira personal access token.", secret: true},
		},
		secretInput: func(v credentialValues) mondoov1.CredentialV2SecretInput {
			return mondoov1.CredentialV2SecretInput{JiraDataCenterPat: &mondoov1.JiraDataCenterPatCredentialV2Input{
				Host:  v.required("host"),
				Token: v.required("token"),
			}}
		},
	},
}
