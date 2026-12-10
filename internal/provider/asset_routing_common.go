// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package provider

import (
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	mondoov1 "go.mondoo.com/mondoo-go"
)

// routingTagLabel is the reserved label the server stores a routing tag under.
const routingTagLabel = "mondoo.com/routing-tag"

// routingTagSchemaAttribute is the routing_tag attribute shared by
// mondoo_registration_token and mondoo_service_account.
func routingTagSchemaAttribute(description string, planModifiers ...planmodifier.String) schema.StringAttribute {
	return schema.StringAttribute{
		MarkdownDescription: description + " Organization scope only: set `org_id`. A lowercase slug (a-z, 0-9, -), at most 63 characters. An organization routing rule (`mondoo_asset_routing_rule`, field `LABEL`, key `" + routingTagLabel + "`) matches it to a space.",
		Optional:            true,
		Validators: []validator.String{
			stringvalidator.RegexMatches(regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`), "must be lowercase letters, numbers and dashes, starting with a letter or number, at most 63 characters"),
			stringvalidator.AlsoRequires(path.MatchRoot("org_id")),
		},
		PlanModifiers: planModifiers,
	}
}

// AssetRoutingConditionModel is the Terraform model for a single routing condition.
// Shared between mondoo_asset_routing_table and mondoo_asset_routing_rule.
type AssetRoutingConditionModel struct {
	Field    types.String `tfsdk:"field"`
	Operator types.String `tfsdk:"operator"`
	Values   types.List   `tfsdk:"values"`
	Key      types.String `tfsdk:"key"`
}

// assetRoutingConditionSchemaBlock returns a ListNestedBlock for routing conditions,
// reusable by both the table and rule resources.
func assetRoutingConditionSchemaBlock() schema.ListNestedBlock {
	return schema.ListNestedBlock{
		MarkdownDescription: "Conditions that must all match for this rule to apply (AND logic). If empty, the rule matches all assets (catch-all).",
		NestedObject: schema.NestedBlockObject{
			Attributes: map[string]schema.Attribute{
				"field": schema.StringAttribute{
					MarkdownDescription: "The field to match on. Valid values: `HOSTNAME`, `PLATFORM`, `LABEL`.",
					Required:            true,
					Validators: []validator.String{
						stringvalidator.OneOf("HOSTNAME", "PLATFORM", "LABEL"),
					},
				},
				"operator": schema.StringAttribute{
					MarkdownDescription: "The comparison operator. Valid values: `EQUAL`, `NOT_EQUAL`, `CONTAINS`, `MATCHES`.",
					Required:            true,
					Validators: []validator.String{
						stringvalidator.OneOf("EQUAL", "NOT_EQUAL", "CONTAINS", "MATCHES"),
					},
				},
				"values": schema.ListAttribute{
					MarkdownDescription: "List of values to match against. A condition matches if the field matches any of the listed values (OR logic).",
					Required:            true,
					ElementType:         types.StringType,
				},
				"key": schema.StringAttribute{
					MarkdownDescription: "The label key to match on. Required when `field` is `LABEL`.",
					Optional:            true,
				},
			},
		},
	}
}

// conditionsFromModel converts Terraform condition models to GraphQL input types.
func conditionsFromModel(conditions []AssetRoutingConditionModel) []AssetRoutingConditionInput {
	result := make([]AssetRoutingConditionInput, len(conditions))
	for i, c := range conditions {
		values := make([]mondoov1.String, 0)
		if !c.Values.IsNull() && !c.Values.IsUnknown() {
			for _, v := range c.Values.Elements() {
				if sv, ok := v.(types.String); ok {
					values = append(values, mondoov1.String(sv.ValueString()))
				}
			}
		}

		input := AssetRoutingConditionInput{
			Field:    AssetRoutingConditionField(c.Field.ValueString()),
			Operator: AssetRoutingConditionOperator(c.Operator.ValueString()),
			Values:   values,
		}
		if !c.Key.IsNull() && !c.Key.IsUnknown() && c.Key.ValueString() != "" {
			key := mondoov1.String(c.Key.ValueString())
			input.Key = &key
		}
		result[i] = input
	}
	return result
}

func isNotFoundError(err error) bool {
	return err != nil && strings.Contains(err.Error(), "code = NotFound")
}

// conditionsToModel converts GraphQL condition payloads to Terraform models.
func conditionsToModel(conditions []AssetRoutingConditionPayload) []AssetRoutingConditionModel {
	result := make([]AssetRoutingConditionModel, len(conditions))
	for i, c := range conditions {
		values := make([]string, len(c.Values))
		copy(values, c.Values)

		model := AssetRoutingConditionModel{
			Field:    types.StringValue(c.Field),
			Operator: types.StringValue(c.Operator),
			Values:   ConvertListValue(values),
		}
		if c.Key != "" {
			model.Key = types.StringValue(c.Key)
		} else {
			model.Key = types.StringNull()
		}
		result[i] = model
	}
	return result
}
