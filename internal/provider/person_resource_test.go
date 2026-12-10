// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package provider

import (
	"context"
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	mondoov1 "go.mondoo.com/mondoo-go"
)

func TestAccPersonResource(t *testing.T) {
	orgID, err := getOrgId()
	require.NoError(t, err)
	// CI runs this on several Terraform versions at once in one organization, so
	// each run needs addresses of its own: a shared one is already a contact
	// channel when the second run creates it.
	suffix := acctest.RandStringFromCharSet(8, acctest.CharSetAlphaNum)
	personEmail := "Person-Test-Jane-" + suffix + "@example.com"
	config := func(name string) string {
		return fmt.Sprintf(`
resource "mondoo_person" "jane" {
  scope_mrn = %q
  email     = %q
  name      = %q
}

resource "mondoo_contact_channel" "mobile" {
  subject_mrn = mondoo_person.jane.mrn
  email       = %q
}
`, orgPrefix+orgID, personEmail, name, "person-test-jane-"+suffix+"@mobile.example.com")
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: config("Jane"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet("mondoo_person.jane", "mrn"),
					resource.TestCheckResourceAttr("mondoo_person.jane", "email", personEmail),
					resource.TestCheckResourceAttr("mondoo_person.jane", "name", "Jane"),
					resource.TestCheckResourceAttrPair("mondoo_contact_channel.mobile", "subject_mrn", "mondoo_person.jane", "mrn"),
				),
			},
			{
				Config: config("Jane Doe"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("mondoo_contact_channel.mobile", plancheck.ResourceActionNoop),
				}},
				Check: resource.TestCheckResourceAttr("mondoo_person.jane", "name", "Jane Doe"),
			},
			{
				ResourceName:                         "mondoo_person.jane",
				ImportState:                          true,
				ImportStateVerify:                    true,
				ImportStateVerifyIdentifierAttribute: "mrn",
				// Import reads the address as Mondoo stores it, lowercased.
				ImportStateVerifyIgnore: []string{"email"},
				ImportStateIdFunc: func(s *terraform.State) (string, error) {
					return s.RootModule().Resources["mondoo_person.jane"].Primary.Attributes["mrn"], nil
				},
			},
		},
	})
}

func fakePersonConfig(attrs string) string {
	return fmt.Sprintf("resource \"mondoo_person\" \"jane\" {\n  scope_mrn = %q\n  email     = \"Jane@example.com\"\n  %s\n}\n", fakeOrg, attrs)
}

const fakeJaneMobile = `
resource "mondoo_contact_channel" "mobile" {
  subject_mrn = mondoo_person.jane.mrn
  email       = "jane@mobile.example.com"
}
`

// A person's channel does not depend on what the person owns: it stays when
// they, or others, become or stop being an owner.
func TestPersonChannelSurvivesOwnerChanges(t *testing.T) {
	f := &fakeOwnership{}
	person := fakePersonConfig("") + fakeJaneMobile
	owners := func(attrs string) string { return person + fakeOwnersConfig("SPACE", fakeSpace, attrs) }
	kept := resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
		plancheck.ExpectResourceAction("mondoo_person.jane", plancheck.ResourceActionNoop),
		plancheck.ExpectResourceAction("mondoo_contact_channel.mobile", plancheck.ResourceActionNoop),
	}}
	testWithFake(t, f,
		// Before Jane owns anything.
		resource.TestStep{Config: person},
		resource.TestStep{Config: owners(`people = [mondoo_person.jane.email]`), ConfigPlanChecks: kept},
		resource.TestStep{Config: owners(fmt.Sprintf(`people = [mondoo_person.jane.email, "bob@example.com"]
  teams = [%q]`, fakeTeam)), ConfigPlanChecks: kept},
		resource.TestStep{Config: owners(`people = ["bob@example.com"]`), ConfigPlanChecks: kept},
		resource.TestStep{Config: person, ConfigPlanChecks: kept},
	)
	assert.Equal(t, 1, f.added, "the channel was added once")
	assert.NotContains(t, f.people, "jane@example.com")
}

// A person made an owner elsewhere is taken over with the name they have.
// They cannot be destroyed while they own something.
func TestPersonMadeOwnerElsewhere(t *testing.T) {
	f := &fakeOwnership{
		owners: []fakeOwner{{"PERSON", "jane@example.com", "MANUAL"}},
		people: map[string]string{"jane@example.com": "Jane"},
	}
	testWithFake(t, f,
		resource.TestStep{
			Config: fakePersonConfig("") + fakeJaneMobile,
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("mondoo_person.jane", "name", "Jane"),
				resource.TestCheckResourceAttr("mondoo_person.jane", "email", "Jane@example.com"),
			),
		},
		resource.TestStep{Config: fakePersonConfig("") + fakeJaneMobile, Destroy: true, ExpectError: regexp.MustCompile("still owns resources")},
		resource.TestStep{PreConfig: f.set(func() {
			assert.Len(t, f.owners, 1, "Jane still owns the resource")
			f.owners = nil
		}), Config: fakePersonConfig("")},
	)
}

// With create_before_destroy, a person can get another address, and can be
// removed, in the same apply as the owners that refer to them.
func TestPersonReplacedAndRemovedWithOwnership(t *testing.T) {
	f := &fakeOwnership{}
	person := func(email string) string {
		return fmt.Sprintf(`
resource "mondoo_person" "jane" {
  scope_mrn = %q
  email     = %q
  lifecycle {
    create_before_destroy = true
  }
}
`, fakeOrg, email)
	}
	owners := func(people string) string { return fakeOwnersConfig("SPACE", fakeSpace, "people = ["+people+"]") }
	testWithFake(t, f,
		resource.TestStep{Config: person("jane@example.com") + fakeJaneMobile + owners("mondoo_person.jane.email")},
		resource.TestStep{
			Config: person("jane.doe@example.com") + fakeJaneMobile + owners("mondoo_person.jane.email"),
			Check: func(*terraform.State) error {
				f.Lock()
				defer f.Unlock()
				assert.NotContains(t, f.people, "jane@example.com")
				assert.Contains(t, f.people, "jane.doe@example.com")
				return nil
			},
		},
		resource.TestStep{
			Config: owners(`"bob@example.com"`),
			Check: func(*terraform.State) error {
				f.Lock()
				defer f.Unlock()
				assert.NotContains(t, f.people, "jane.doe@example.com")
				return nil
			},
		},
	)
}

func TestPersonName(t *testing.T) {
	name := func(v string) resource.TestCheckFunc {
		return resource.TestCheckResourceAttr("mondoo_person.jane", "name", v)
	}
	f := &fakeOwnership{people: map[string]string{"jane@example.com": "From the console"}}
	testWithFake(t, f,
		resource.TestStep{Config: fakePersonConfig(`name = ""`), Check: name("")},
		resource.TestStep{Config: fakePersonConfig(`name = "Jane"`), Check: name("Jane")},
		resource.TestStep{Config: fakePersonConfig(""), Check: name("Jane")},
		// Changed outside Terraform: put back when configured, kept when not.
		resource.TestStep{PreConfig: f.set(func() { f.people["jane@example.com"] = "JD" }), Config: fakePersonConfig(""), Check: name("JD")},
		resource.TestStep{Config: fakePersonConfig(`name = "Jane"`), Check: name("Jane")},
		// Deleted outside Terraform: created again.
		resource.TestStep{PreConfig: f.set(func() { f.people = nil }), Config: fakePersonConfig(`name = "Jane"`), Check: name("Jane")},
		resource.TestStep{
			ResourceName: "mondoo_person.jane", ImportState: true, ImportStateId: fakePeople + "jane@example.com",
			ImportStateVerify: true, ImportStateVerifyIdentifierAttribute: "mrn", ImportStateVerifyIgnore: []string{"email"},
		},
	)
}

func TestPersonRequests(t *testing.T) {
	ctx := context.Background()
	const jane = `{"mrn":"//captain.api.mondoo.app/organizations/o1/shadowusers/p1","scopeMrn":"//captain.api.mondoo.app/organizations/o1","email":"jane@example.com","name":null}`
	const mrn = "//captain.api.mondoo.app/organizations/o1/shadowusers/p1"

	c, got := newGraphqlTestClient(t, `{"data":{"createPerson":`+jane+`}}`)
	p, err := c.CreatePerson(ctx, CreatePersonInput{ScopeMrn: fakeOrg, Email: "jane@example.com"})
	require.NoError(t, err)
	assert.Nil(t, p.Name)
	assert.Equal(t, `mutation($input:CreatePersonInput!){createPerson(input: $input){mrn,scopeMrn,email,name}}`, got.Query)
	assert.JSONEq(t, `{"scopeMrn":"//captain.api.mondoo.app/organizations/o1","email":"jane@example.com"}`, string(got.Variables["input"]))

	c, got = newGraphqlTestClient(t, `{"data":{"person":`+jane+`}}`)
	_, err = c.GetPerson(ctx, mrn)
	require.NoError(t, err)
	assert.Equal(t, `query($mrn:String!){person(mrn: $mrn){mrn,scopeMrn,email,name}}`, got.Query)

	c, got = newGraphqlTestClient(t, `{"data":{"updatePerson":`+jane+`}}`)
	_, err = c.UpdatePerson(ctx, UpdatePersonInput{Mrn: mondoov1.String(mrn)})
	require.NoError(t, err)
	assert.Equal(t, `mutation($input:UpdatePersonInput!){updatePerson(input: $input){mrn,scopeMrn,email,name}}`, got.Query)
	assert.JSONEq(t, `{"mrn":"`+mrn+`","name":""}`, string(got.Variables["input"]), "an empty name is sent")

	c, got = newGraphqlTestClient(t, `{"data":{"deletePerson":true}}`)
	require.NoError(t, c.DeletePerson(ctx, mrn))
	assert.Equal(t, `mutation($mrn:String!){deletePerson(mrn: $mrn)}`, got.Query)
}
