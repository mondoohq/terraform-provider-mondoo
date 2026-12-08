// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-log/tflog"
	mondoov1 "go.mondoo.com/mondoo-go"
)

// OwnerPayload is one owner of a resource as the owners query returns it.
type OwnerPayload struct {
	Type   mondoov1.OwnerType
	Ref    mondoov1.String
	Source mondoov1.String
	// IntegrationMrn is set when an integration set the owner. The API returns
	// such an owner with source MANUAL.
	IntegrationMrn *mondoov1.String
	Direct         mondoov1.Boolean
}

// ownerQuery names one resource whose owners are read: resourceMrn is empty
// for the platform, and scopeMrn is set for a finding only.
type ownerQuery struct {
	resourceType mondoov1.OwnedResourceType
	resourceMrn  string
	scopeMrn     string
}

func (q ownerQuery) input() mondoov1.OwnerQueryInput {
	in := mondoov1.OwnerQueryInput{ResourceType: q.resourceType}
	if q.resourceMrn != "" {
		in.ResourceMrn = mondoov1.NewStringPtr(mondoov1.String(q.resourceMrn))
	}
	if q.scopeMrn != "" {
		in.ScopeMrn = mondoov1.NewStringPtr(mondoov1.String(q.scopeMrn))
	}
	return in
}

// GetOwners returns the owners set on the resource itself, in its scope.
// Inherited owners are not included: they belong to the resource they are
// set on.
func (c *ExtendedGqlClient) GetOwners(ctx context.Context, q ownerQuery) ([]OwnerPayload, error) {
	var query struct {
		Owners []struct {
			Owners []OwnerPayload
		} `graphql:"owners(queries: $queries, effective: $effective)"`
	}
	variables := map[string]interface{}{
		"queries":   []mondoov1.OwnerQueryInput{q.input()},
		"effective": mondoov1.Boolean(false),
	}
	if err := c.Query(ctx, &query, variables); err != nil {
		return nil, err
	}
	var owners []OwnerPayload
	for _, r := range query.Owners {
		owners = append(owners, r.Owners...)
	}
	return owners, nil
}

// SetOwners replaces the owners of one resource. An empty list removes every
// owner set through the API; owners set by an asset's mondoo.com/owners
// annotation stay.
func (c *ExtendedGqlClient) SetOwners(ctx context.Context, q ownerQuery, owners []mondoov1.OwnerInput) error {
	var mutation struct {
		SetOwners bool `graphql:"setOwners(input: $input)"`
	}
	if owners == nil {
		owners = []mondoov1.OwnerInput{}
	}
	input := mondoov1.SetOwnersInput{ResourceType: q.resourceType, Owners: owners}
	if q.resourceMrn != "" {
		input.ResourceMrns = &[]mondoov1.String{mondoov1.String(q.resourceMrn)}
	}
	if q.scopeMrn != "" {
		input.ScopeMrn = mondoov1.NewStringPtr(mondoov1.String(q.scopeMrn))
	}
	tflog.Trace(ctx, "SetOwners", map[string]interface{}{"input": fmt.Sprintf("%+v", input)})
	return c.Mutate(ctx, &mutation, input, nil)
}

// ContactChannelPayload is a contact channel of a team or a person. Only
// email channels exist so far.
type ContactChannelPayload struct {
	Mrn    mondoov1.String
	Kind   mondoov1.String
	Target struct {
		EmailTarget struct {
			Address mondoov1.String
		} `graphql:"... on EmailTarget"`
	}
	Verified mondoov1.Boolean
	DoNotUse mondoov1.Boolean
	Primary  mondoov1.Boolean
}

// AddContactChannel adds an email channel to a team or a person. Unless the
// instance skips consent, Mondoo emails the address to verify it.
func (c *ExtendedGqlClient) AddContactChannel(ctx context.Context, subjectMrn, email string) (ContactChannelPayload, error) {
	var mutation struct {
		AddContactChannel ContactChannelPayload `graphql:"addContactChannel(input: $input)"`
	}
	input := mondoov1.AddContactChannelInput{
		SubjectMrn: mondoov1.String(subjectMrn),
		Target: mondoov1.ContactChannelTargetInput{
			Email: &mondoov1.EmailTargetInput{Address: mondoov1.String(email)},
		},
	}
	tflog.Trace(ctx, "AddContactChannel", map[string]interface{}{"input": fmt.Sprintf("%+v", input)})
	err := c.Mutate(ctx, &mutation, input, nil)
	return mutation.AddContactChannel, err
}

// GetContactChannel returns the channel with this MRN among its subject's
// channels, or nil when the subject has no such channel.
func (c *ExtendedGqlClient) GetContactChannel(ctx context.Context, subjectMrn, channelMrn string) (*ContactChannelPayload, error) {
	var after *mondoov1.String
	for {
		var query struct {
			ContactChannels struct {
				Edges []struct {
					Node ContactChannelPayload
				}
				PageInfo struct {
					HasNextPage mondoov1.Boolean
					EndCursor   mondoov1.String
				}
			} `graphql:"contactChannels(subjectMrn: $subjectMrn, first: $first, after: $after)"`
		}
		variables := map[string]interface{}{
			"subjectMrn": mondoov1.String(subjectMrn),
			"first":      mondoov1.Int(100),
			"after":      after,
		}
		if err := c.Query(ctx, &query, variables); err != nil {
			return nil, err
		}
		for _, e := range query.ContactChannels.Edges {
			if string(e.Node.Mrn) == channelMrn {
				node := e.Node
				return &node, nil
			}
		}
		if !query.ContactChannels.PageInfo.HasNextPage {
			return nil, nil
		}
		cursor := query.ContactChannels.PageInfo.EndCursor
		after = &cursor
	}
}

// DeleteContactChannel removes a team's or a person's channel.
func (c *ExtendedGqlClient) DeleteContactChannel(ctx context.Context, channelMrn string) error {
	var mutation struct {
		DeleteContactChannel bool `graphql:"deleteContactChannel(mrn: $mrn)"`
	}
	variables := map[string]interface{}{"mrn": mondoov1.String(channelMrn)}
	return c.Mutate(ctx, &mutation, nil, variables)
}

// CreatePersonInput finds or creates an organization's person.
type CreatePersonInput struct {
	ScopeMrn mondoov1.String `json:"scopeMrn"`
	Email    mondoov1.String `json:"email"`
	// Name nil leaves the name of a person who already exists.
	Name *mondoov1.String `json:"name,omitempty"`
}

// UpdatePersonInput changes a person's name. An empty name removes it.
type UpdatePersonInput struct {
	Mrn  mondoov1.String `json:"mrn"`
	Name mondoov1.String `json:"name"`
}

// PersonPayload is an organization's record of a person.
type PersonPayload struct {
	Mrn      mondoov1.String
	ScopeMrn mondoov1.String
	Email    mondoov1.String
	Name     *mondoov1.String
}

// CreatePerson finds or creates the person for an email address.
func (c *ExtendedGqlClient) CreatePerson(ctx context.Context, input CreatePersonInput) (PersonPayload, error) {
	var mutation struct {
		CreatePerson PersonPayload `graphql:"createPerson(input: $input)"`
	}
	err := c.Mutate(ctx, &mutation, input, nil)
	return mutation.CreatePerson, err
}

// GetPerson reads a person as the organization entered them.
func (c *ExtendedGqlClient) GetPerson(ctx context.Context, mrn string) (PersonPayload, error) {
	var query struct {
		Person PersonPayload `graphql:"person(mrn: $mrn)"`
	}
	err := c.Query(ctx, &query, map[string]interface{}{"mrn": mondoov1.String(mrn)})
	return query.Person, err
}

// UpdatePerson changes a person's name.
func (c *ExtendedGqlClient) UpdatePerson(ctx context.Context, input UpdatePersonInput) (PersonPayload, error) {
	var mutation struct {
		UpdatePerson PersonPayload `graphql:"updatePerson(input: $input)"`
	}
	err := c.Mutate(ctx, &mutation, input, nil)
	return mutation.UpdatePerson, err
}

// DeletePerson deletes a person and their channels. The API refuses while the
// person owns anything.
func (c *ExtendedGqlClient) DeletePerson(ctx context.Context, mrn string) error {
	var mutation struct {
		DeletePerson bool `graphql:"deletePerson(mrn: $mrn)"`
	}
	return c.Mutate(ctx, &mutation, nil, map[string]interface{}{"mrn": mondoov1.String(mrn)})
}
