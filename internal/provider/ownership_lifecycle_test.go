// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

// These tests run the provider through Terraform against a fake ownership API,
// for states the acceptance tests cannot set up: owners from an annotation or
// an integration, and resources that are gone.

const (
	fakeSpace = "//captain.api.mondoo.app/spaces/s1"
	fakeAsset = "//assets.api.mondoo.app/spaces/s1/assets/a1"
	fakeTeam  = fakeSpace + "/teams/ops"
	fakeOrg   = "//captain.api.mondoo.app/organizations/o1"
	// The fake's person MRNs end in the email.
	fakePeople = fakeOrg + "/shadowusers/"
)

type fakeOwner struct{ kind, ref, source string }

type fakeChannel struct {
	mrn, subject, address string
	primary               bool
}

// fakeOwnership keeps owners and channels as the API does: annotation owners
// hide the others, owners set through the API hide an integration's, and an
// integration's owner reads as MANUAL with integrationMrn set.
type fakeOwnership struct {
	sync.Mutex
	owners   []fakeOwner
	channels []fakeChannel
	// people holds each person's name by email. Naming someone as an owner
	// adds them.
	people map[string]string
	// added counts the channels ever added.
	added int
	// fail, when set, is the error every owners request gets.
	fail string
}

func (f *fakeOwnership) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.Lock()
	defer f.Unlock()
	var req struct {
		Query     string
		Variables struct {
			Input struct {
				Owners     []struct{ Type, Ref, Email string }
				SubjectMrn string
				Target     struct{ Email struct{ Address string } }
				Mrn        string
				Email      string
				Name       *string
			}
			SubjectMrn string
			Mrn        string
		}
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	data := func(field string, v any) {
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{field: v}})
	}
	failed := func(message string) {
		_ = json.NewEncoder(w).Encode(map[string]any{"data": nil, "errors": []any{map[string]any{"message": message}}})
	}
	in := req.Variables.Input
	switch {
	case f.fail != "" && strings.Contains(strings.ToLower(req.Query), "owners("):
		failed(f.fail)
	case strings.Contains(req.Query, "setOwners("):
		f.setOwners(in.Owners)
		data("setOwners", true)
	case strings.Contains(req.Query, "owners("):
		data("owners", []any{map[string]any{"owners": f.visibleOwners()}})
	case strings.Contains(req.Query, "createPerson("):
		email := strings.ToLower(in.Email)
		f.addPerson(email)
		if in.Name != nil && *in.Name != "" {
			f.people[email] = *in.Name
		}
		data("createPerson", f.person(email))
	case strings.Contains(req.Query, "updatePerson("):
		email := strings.TrimPrefix(in.Mrn, fakePeople)
		f.people[email] = *in.Name
		data("updatePerson", f.person(email))
	case strings.Contains(req.Query, "deletePerson("):
		email := strings.TrimPrefix(req.Variables.Mrn, fakePeople)
		for _, o := range f.owners {
			if o.ref == email {
				failed("rpc error: code = FailedPrecondition desc = this person still owns resources")
				return
			}
		}
		delete(f.people, email)
		data("deletePerson", true)
	case strings.Contains(req.Query, "person("):
		email := strings.TrimPrefix(req.Variables.Mrn, fakePeople)
		if _, ok := f.people[email]; !ok {
			failed("rpc error: code = NotFound desc = ShadowUser not found")
			return
		}
		data("person", f.person(email))
	case strings.Contains(req.Query, "addContactChannel("):
		f.added++
		c := fakeChannel{
			mrn:     fmt.Sprintf("%s/contactchannels/c%d", in.SubjectMrn, f.added),
			subject: in.SubjectMrn,
			address: strings.ToLower(in.Target.Email.Address),
		}
		f.channels = append(f.channels, c)
		data("addContactChannel", c.json())
	case strings.Contains(req.Query, "deleteContactChannel("):
		for i, c := range f.channels {
			if c.mrn == req.Variables.Mrn {
				f.channels = append(f.channels[:i], f.channels[i+1:]...)
				break
			}
		}
		data("deleteContactChannel", true)
	case strings.Contains(req.Query, "contactChannels("):
		edges := []any{}
		for _, c := range f.channels {
			if c.subject == req.Variables.SubjectMrn {
				edges = append(edges, map[string]any{"node": c.json()})
			}
		}
		data("contactChannels", map[string]any{"edges": edges, "pageInfo": map[string]any{"hasNextPage": false, "endCursor": ""}})
	default:
		failed("unexpected request: " + req.Query)
	}
}

func (f *fakeOwnership) addPerson(email string) {
	if f.people == nil {
		f.people = map[string]string{}
	}
	if _, ok := f.people[email]; !ok {
		f.people[email] = ""
	}
}

func (f *fakeOwnership) person(email string) map[string]any {
	v := map[string]any{"mrn": fakePeople + email, "scopeMrn": fakeOrg, "email": email, "name": nil}
	if name := f.people[email]; name != "" {
		v["name"] = name
	}
	return v
}

func (c fakeChannel) json() map[string]any {
	return map[string]any{
		"mrn": c.mrn, "kind": "EMAIL", "target": map[string]any{"address": c.address},
		"verified": false, "doNotUse": false, "primary": c.primary,
	}
}

func (f *fakeOwnership) setOwners(in []struct{ Type, Ref, Email string }) {
	var owners []fakeOwner
	for _, o := range f.owners {
		if o.source != "MANUAL" {
			owners = append(owners, o)
		}
	}
	for _, o := range in {
		ref := o.Ref
		if o.Type == "PERSON" {
			ref = strings.ToLower(o.Email)
			f.addPerson(ref)
		}
		owners = append(owners, fakeOwner{o.Type, ref, "MANUAL"})
	}
	f.owners = owners
}

func (f *fakeOwnership) visibleOwners() []any {
	has := map[string]bool{}
	for _, o := range f.owners {
		has[o.source] = true
	}
	out := []any{}
	for _, o := range f.owners {
		if has["ANNOTATION"] && o.source != "ANNOTATION" || has["MANUAL"] && o.source == "INTEGRATION" {
			continue
		}
		v := map[string]any{"type": o.kind, "ref": o.ref, "source": o.source, "integrationMrn": nil, "direct": true}
		if o.source == "INTEGRATION" {
			v["source"], v["integrationMrn"] = "MANUAL", "//integration.api.mondoo.app/spaces/s1/integrations/i1"
		}
		out = append(out, v)
	}
	return out
}

// set changes the fake between two steps.
func (f *fakeOwnership) set(change func()) func() {
	return func() {
		f.Lock()
		defer f.Unlock()
		change()
	}
}

// stored returns the refs of the owners set through the API.
func (f *fakeOwnership) stored() []string {
	f.Lock()
	defer f.Unlock()
	out := []string{}
	for _, o := range f.owners {
		if o.source == "MANUAL" {
			out = append(out, o.ref)
		}
	}
	return out
}

func testWithFake(t *testing.T, f *fakeOwnership, steps ...resource.TestStep) {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	t.Setenv("MONDOO_CONFIG_BASE64", "")
	t.Setenv("MONDOO_CONFIG_PATH", "")
	t.Setenv("MONDOO_API_TOKEN", "fake")
	t.Setenv("MONDOO_API_ENDPOINT", srv.URL)
	resource.UnitTest(t, resource.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories, Steps: steps})
}

func fakeOwnersConfig(resourceType, mrn, attrs string) string {
	return fmt.Sprintf("resource \"mondoo_owners\" \"test\" {\n  resource_type = %q\n  resource_mrn  = %q\n  %s\n}\n", resourceType, mrn, attrs)
}

// While an asset has annotation owners the API does not return the ones set
// here. They are still stored, and no plan shows a difference.
func TestOwnersWithAnnotationOwners(t *testing.T) {
	const other = fakeSpace + "/teams/other"
	fromAnnotation := fakeOwner{"TEAM", fakeSpace + "/teams/annotated", "ANNOTATION"}
	f := &fakeOwnership{owners: []fakeOwner{fromAnnotation}}
	config := func(team string) string {
		return fakeOwnersConfig("ASSET", fakeAsset, fmt.Sprintf("teams = [%q]", team))
	}
	testWithFake(t, f,
		resource.TestStep{Config: config(fakeTeam), Check: resource.TestCheckResourceAttr("mondoo_owners.test", "teams.0", fakeTeam)},
		resource.TestStep{Config: config(other), Check: resource.TestCheckResourceAttr("mondoo_owners.test", "teams.0", other)},
		// Without the annotation the stored owners are back, and are the
		// configured ones.
		resource.TestStep{PreConfig: f.set(func() { f.owners = []fakeOwner{{"TEAM", other, "MANUAL"}} }), Config: config(other), PlanOnly: true},
		// The annotation is set after the owners.
		resource.TestStep{PreConfig: f.set(func() { f.owners = append(f.owners, fromAnnotation) }), Config: config(other), PlanOnly: true},
	)
	if got := f.stored(); len(got) != 0 {
		t.Errorf("destroy left owners: %v", got)
	}
}

// An integration's owner is not one of the configured ones.
func TestOwnersWithIntegrationOwner(t *testing.T) {
	f := &fakeOwnership{owners: []fakeOwner{{"PERSON", "device-user@example.com", "INTEGRATION"}}}
	testWithFake(t, f,
		resource.TestStep{
			Config: fakeOwnersConfig("ASSET", fakeAsset, "teams = []"),
			Check:  resource.TestCheckNoResourceAttr("mondoo_owners.test", "people.#"),
		},
		resource.TestStep{Config: fakeOwnersConfig("ASSET", fakeAsset, fmt.Sprintf("teams = [%q]", fakeTeam))},
	)
}

// Owners whose space is gone leave the state, and can be destroyed.
func TestOwnersOfDeletedSpace(t *testing.T) {
	f := &fakeOwnership{}
	gone := f.set(func() { f.fail = "rpc error: code = NotFound desc = space mrn is invalid" })
	config := fakeOwnersConfig("SPACE", fakeSpace, fmt.Sprintf("teams = [%q]", fakeTeam))
	testWithFake(t, f,
		resource.TestStep{Config: config},
		resource.TestStep{PreConfig: gone, RefreshState: true, ExpectNonEmptyPlan: true},
	)
}

// A lost permission is not a deleted space: the owners stay in the state.
func TestOwnersReadDenied(t *testing.T) {
	f := &fakeOwnership{}
	config := fakeOwnersConfig("SPACE", fakeSpace, fmt.Sprintf("teams = [%q]", fakeTeam))
	testWithFake(t, f,
		resource.TestStep{Config: config},
		resource.TestStep{
			PreConfig:    f.set(func() { f.fail = "rpc error: code = PermissionDenied desc = no valid permissions" }),
			RefreshState: true,
			ExpectError:  regexp.MustCompile("PermissionDenied"),
		},
		resource.TestStep{PreConfig: f.set(func() { f.fail = "" }), Config: config, PlanOnly: true},
	)
}

// A channel stays when only the spelling of its address changes, and is
// replaced for another address.
func TestContactChannelEmailChange(t *testing.T) {
	config := func(email string) string {
		return fmt.Sprintf("resource \"mondoo_contact_channel\" \"test\" {\n  subject_mrn = %q\n  email       = %q\n}\n", fakeTeam, email)
	}
	expect := func(a plancheck.ResourceActionType) resource.ConfigPlanChecks {
		return resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("mondoo_contact_channel.test", a)}}
	}
	testWithFake(t, &fakeOwnership{},
		resource.TestStep{Config: config("oncall@example.com")},
		resource.TestStep{Config: config("OnCall@example.com"), ConfigPlanChecks: expect(plancheck.ResourceActionUpdate)},
		resource.TestStep{Config: config("other@example.com"), ConfigPlanChecks: expect(plancheck.ResourceActionDestroyBeforeCreate)},
	)
}

// A primary email could never be destroyed, so it is not imported.
func TestContactChannelImportPrimary(t *testing.T) {
	primary := fakeChannel{mrn: fakeTeam + "/contactchannels/p", subject: fakeTeam, address: "ops@example.com", primary: true}
	testWithFake(t, &fakeOwnership{channels: []fakeChannel{primary}}, resource.TestStep{
		Config:        fmt.Sprintf("resource \"mondoo_contact_channel\" \"test\" {\n  subject_mrn = %q\n  email       = \"ops@example.com\"\n}\n", fakeTeam),
		ResourceName:  "mondoo_contact_channel.test",
		ImportState:   true,
		ImportStateId: primary.mrn,
		ExpectError:   regexp.MustCompile("Cannot import a primary email"),
	})
}
