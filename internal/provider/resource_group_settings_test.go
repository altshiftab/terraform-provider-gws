package provider

import (
	"encoding/json/v2"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestBuildGroupSettingsFromPlan_Cleared(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name       string
		plan       *groupSettingsModel
		wantForced []string
		wantSent   string
	}{
		{
			name:       "a footer configured empty is sent empty",
			plan:       &groupSettingsModel{CustomFooterText: types.StringValue(""), WhoCanJoin: types.StringValue("INVITED_CAN_JOIN")},
			wantForced: []string{"customFooterText"},
			wantSent:   `"customFooterText":""`,
		},
		{
			name: "a setting left unconfigured is left out",
			plan: &groupSettingsModel{CustomFooterText: types.StringNull(), WhoCanJoin: types.StringUnknown()},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			settings := buildGroupSettingsFromPlan(testCase.plan)
			if !slices.Equal(settings.ForceSendFields, testCase.wantForced) {
				t.Errorf("forced %v, want %v", settings.ForceSendFields, testCase.wantForced)
			}
			encoded, err := json.Marshal(settings)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			if testCase.wantSent != "" && !strings.Contains(string(encoded), testCase.wantSent) {
				t.Errorf("sent %s, want %s in it", encoded, testCase.wantSent)
			}
			if testCase.wantSent == "" && strings.Contains(string(encoded), "customFooterText") {
				t.Errorf("sent %s, with a footer nobody configured", encoded)
			}
		})
	}
}
