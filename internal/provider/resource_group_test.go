//nolint:piilint // Google gives each group a non-editable alias at <domain>.test-google-a.com, here for example.com.
package provider

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// groupServer answers groups.update and groups.get as the Directory API does: an update keeps what
// it is not sent, and addresses come back lowercased.
func groupServer() *recorder {
	group := map[string]any{"id": "g1", "email": "team@example.com", "name": "Team", "description": "The team"}
	return &recorder{respond: func(w http.ResponseWriter, request *recordedRequest) {
		if request.method == http.MethodPut {
			var sent map[string]any
			_ = json.Unmarshal([]byte(request.body), &sent)
			for key, value := range sent {
				group[key] = value
			}
			group["email"] = strings.ToLower(group["email"].(string))
		}
		writeJson(w, group)
	}}
}

func groupAttributes(changes map[string]any) map[string]any {
	attributes := map[string]any{
		"id":           "g1",
		emailAttribute: "Team@Example.com",
		"name":         "Team",
		"description":  "The team",
		"etag":         "etag-1",
	}
	for name, value := range changes {
		attributes[name] = value
	}

	return attributes
}

func TestGroupResourceUpdateDescription(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name        string
		description any
		wantSent    string
		wantState   *string
	}{
		{name: "removed", description: nil, wantSent: `"description":""`},
		{name: "emptied", description: "", wantSent: `"description":""`, wantState: new(string)},
		{name: "changed", description: "A team", wantSent: `"description":"A team"`},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			server := groupServer()
			client, _, data := testClients(t, server)
			r := &groupResource{client: client, providerData: data}
			s := resourceSchemaOf(t, r)

			plan := groupAttributes(map[string]any{"description": testCase.description, "etag": tftypes.NewValue(tftypes.String, tftypes.UnknownValue)})
			resp := &resource.UpdateResponse{State: tfsdk.State{Schema: s}}
			r.Update(t.Context(), resource.UpdateRequest{
				State: tfsdk.State{Schema: s, Raw: rawValue(t, s, groupAttributes(nil))},
				Plan:  tfsdk.Plan{Schema: s, Raw: rawValue(t, s, plan)},
			}, resp)
			if resp.Diagnostics.HasError() {
				t.Fatalf("update: %v", resp.Diagnostics)
			}

			puts := server.sent(http.MethodPut, "/groups/Team@Example.com")
			if len(puts) != 1 || !strings.Contains(puts[0].body, testCase.wantSent) {
				t.Fatalf("updates %v, want one sending %s", puts, testCase.wantSent)
			}

			var state groupResourceModel
			resp.Diagnostics.Append(resp.State.Get(t.Context(), &state)...)
			if state.Email.ValueString() != "Team@Example.com" {
				t.Errorf("email = %q, want the configured spelling", state.Email.ValueString())
			}
			switch {
			case testCase.description == nil && !state.Description.IsNull():
				t.Errorf("description = %v, want null", state.Description)
			case testCase.description != nil && state.Description.ValueString() != testCase.description:
				t.Errorf("description = %v, want %q", state.Description, testCase.description)
			case testCase.wantState != nil && state.Description.IsNull():
				t.Error("description \"\" read back as null")
			}
		})
	}
}

func TestGroupResourceModifyPlanAliases(t *testing.T) {
	t.Parallel()

	r := &groupResource{}
	s := resourceSchemaOf(t, r)
	state := groupAttributes(map[string]any{"aliases": []string{"old@example.com"}, "non_editable_aliases": []string{"team@example.com.test-google-a.com"}})
	plan := groupAttributes(map[string]any{emailAttribute: "Squad@Example.com", "aliases": []string{"old@example.com"}, "non_editable_aliases": []string{"team@example.com.test-google-a.com"}})

	resp := &resource.ModifyPlanResponse{Plan: tfsdk.Plan{Schema: s, Raw: rawValue(t, s, plan)}}
	r.ModifyPlan(t.Context(), resource.ModifyPlanRequest{
		State: tfsdk.State{Schema: s, Raw: rawValue(t, s, state)},
		Plan:  tfsdk.Plan{Schema: s, Raw: rawValue(t, s, plan)},
	}, resp)

	var planned groupResourceModel
	resp.Diagnostics.Append(resp.Plan.Get(t.Context(), &planned)...)
	if resp.Diagnostics.HasError() {
		t.Fatalf("modify plan: %v", resp.Diagnostics)
	}
	if !planned.Aliases.IsUnknown() || !planned.NonEditableAliases.IsUnknown() {
		t.Errorf("aliases %v and non-editable aliases %v planned as known across an address change", planned.Aliases, planned.NonEditableAliases)
	}
}
