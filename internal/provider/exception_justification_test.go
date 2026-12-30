// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package provider

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestExceptionModifyPlanJustification(t *testing.T) {
	ctx := context.Background()
	var schemaResp resource.SchemaResponse
	(&exceptionResource{}).Schema(ctx, resource.SchemaRequest{}, &schemaResp)
	objectType, ok := schemaResp.Schema.Type().TerraformType(ctx).(tftypes.Object)
	require.True(t, ok)

	none := tftypes.NewValue(objectType, nil)
	// exception is a planned or stored exception. A nil justification is unset.
	exception := func(action string, justification any) tftypes.Value {
		values := map[string]tftypes.Value{}
		for name, attrType := range objectType.AttributeTypes {
			values[name] = tftypes.NewValue(attrType, nil)
		}
		values["action"] = tftypes.NewValue(tftypes.String, action)
		values["justification"] = tftypes.NewValue(tftypes.String, justification)
		return tftypes.NewValue(objectType, values)
	}

	cases := []struct {
		name        string
		state, plan tftypes.Value
		wantErr     bool
	}{
		{name: "create without one", state: none, plan: exception("RISK_ACCEPTED", nil), wantErr: true},
		{name: "create with only whitespace", state: none, plan: exception("RISK_ACCEPTED", " \n"), wantErr: true},
		{name: "create with one", state: none, plan: exception("RISK_ACCEPTED", "Other EDR is used")},
		{name: "create, not known yet", state: none, plan: exception("RISK_ACCEPTED", tftypes.UnknownValue)},
		{name: "create with another action", state: none, plan: exception("FALSE_POSITIVE", nil)},
		{name: "change to accepting the risk", state: exception("WORKAROUND", nil), plan: exception("RISK_ACCEPTED", nil), wantErr: true},
		{name: "snooze without one", state: none, plan: exception("SNOOZE", nil), wantErr: true},
		{name: "snooze with one", state: none, plan: exception("SNOOZE", "Fixed next month")},
		{name: "change a snooze, dropping it", state: exception("SNOOZE", "Fixed next month"), plan: exception("SNOOZE", nil), wantErr: true},
		{name: "no change to a stored snooze without", state: exception("SNOOZE", nil), plan: exception("SNOOZE", nil)},
		{name: "no change to a stored one without", state: exception("RISK_ACCEPTED", nil), plan: exception("RISK_ACCEPTED", nil)},
		{name: "destroy a stored one without", state: exception("RISK_ACCEPTED", nil), plan: none},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plan := tfsdk.Plan{Schema: schemaResp.Schema, Raw: tc.plan}
			resp := resource.ModifyPlanResponse{Plan: plan}
			(&exceptionResource{}).ModifyPlan(ctx, resource.ModifyPlanRequest{
				Plan:  plan,
				State: tfsdk.State{Schema: schemaResp.Schema, Raw: tc.state},
			}, &resp)
			assert.Equal(t, tc.wantErr, resp.Diagnostics.HasError(), "diagnostics: %v", resp.Diagnostics)
		})
	}
}
