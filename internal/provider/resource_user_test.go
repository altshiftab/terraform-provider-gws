package provider

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/altshiftab/utils_go/pkg/cloud/gws/directory/types/user"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// userServer answers the Directory API's user calls for one user, alice, whose
// changePasswordAtNextLogin is remoteFlag. isAdmin is output only, as on the real API: what an
// insert or update sends of it is ignored, and only makeAdmin changes it.
func userServer(remoteFlag bool) *recorder {
	isAdmin := false
	return &recorder{respond: func(w http.ResponseWriter, request *recordedRequest) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(request.path, "/makeAdmin"):
			var body struct {
				Status bool `json:"status"`
			}
			_ = json.Unmarshal([]byte(request.body), &body)
			isAdmin = body.Status
			w.WriteHeader(http.StatusNoContent)
			return
		case request.method == http.MethodDelete:
			writeNotFound(w)
			return
		}

		answer := map[string]any{}
		if request.body != "" {
			_ = json.Unmarshal([]byte(request.body), &answer)
		}
		if request.method == http.MethodGet {
			answer = map[string]any{"primaryEmail": "alice@example.com", "name": map[string]any{"givenName": "Alice", "familyName": "Doe"}}
		}
		email, _ := answer["primaryEmail"].(string)
		answer["id"] = "u1"
		answer["primaryEmail"] = strings.ToLower(email)
		answer["etag"] = "etag-" + request.method
		answer["isAdmin"] = isAdmin
		if request.method == http.MethodGet {
			answer["changePasswordAtNextLogin"] = remoteFlag
		}
		delete(answer, "password")
		delete(answer, "hashFunction")
		_ = json.NewEncoder(w).Encode(answer)
	}}
}

func userAttributes(changes map[string]any) map[string]any {
	attributes := map[string]any{
		"id":                                "u1",
		"primary_email":                     "Alice@Example.com",
		"given_name":                        "Alice",
		"family_name":                       "Doe",
		"password":                          "initial",
		"is_admin":                          false,
		"suspended":                         false,
		"archived":                          false,
		"change_password_at_next_login":     true,
		"ip_whitelisted":                    false,
		includeInGlobalAddressListAttribute: true,
	}
	for name, value := range changes {
		attributes[name] = value
	}

	return attributes
}

func TestUserResourceUpdate(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name         string
		state        map[string]any
		plan         map[string]any
		remoteFlag   bool
		wantPassword bool
		wantFlag     bool
		wantAdmin    []string
	}{
		{
			name:  "a rename sends no password, and the flag as Google has it",
			plan:  map[string]any{"given_name": "Alicia"},
			state: map[string]any{},
		},
		{
			name:       "a rename leaves a pending change of password pending",
			plan:       map[string]any{"given_name": "Alicia"},
			state:      map[string]any{},
			remoteFlag: true,
			wantFlag:   true,
		},
		{
			name:         "a changed password is sent, with the flag as configured",
			plan:         map[string]any{"password": "reset"},
			state:        map[string]any{},
			wantPassword: true,
			wantFlag:     true,
		},
		{
			name:  "after an import there is no password to compare with, and none is sent",
			plan:  map[string]any{},
			state: map[string]any{"password": nil},
		},
		{
			name:      "is_admin goes through makeAdmin",
			plan:      map[string]any{"is_admin": true},
			state:     map[string]any{},
			wantAdmin: []string{`{"status":true}`},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			server := userServer(testCase.remoteFlag)
			client, _, data := testClients(t, server)
			r := &userResource{client: client, providerData: data}
			s := resourceSchemaOf(t, r)

			resp := &resource.UpdateResponse{State: tfsdk.State{Schema: s}}
			r.Update(t.Context(), resource.UpdateRequest{
				State: tfsdk.State{Schema: s, Raw: rawValue(t, s, userAttributes(testCase.state))},
				Plan:  tfsdk.Plan{Schema: s, Raw: rawValue(t, s, userAttributes(testCase.plan))},
			}, resp)
			if resp.Diagnostics.HasError() {
				t.Fatalf("update: %v", resp.Diagnostics)
			}

			puts := server.sent(http.MethodPut, "/users/Alice@Example.com")
			if len(puts) != 1 {
				t.Fatalf("%d updates sent", len(puts))
			}
			var sent map[string]any
			if err := json.Unmarshal([]byte(puts[0].body), &sent); err != nil {
				t.Fatalf("update body %s: %v", puts[0].body, err)
			}
			if _, present := sent["password"]; present != testCase.wantPassword {
				t.Errorf("password sent: %v, want %v", present, testCase.wantPassword)
			}
			if flag, _ := sent["changePasswordAtNextLogin"].(bool); flag != testCase.wantFlag {
				t.Errorf("changePasswordAtNextLogin sent: %v, want %v", flag, testCase.wantFlag)
			}
			if _, present := sent["isAdmin"]; present && sent["isAdmin"] == true {
				t.Error("isAdmin, which the update ignores, was sent as the way to change it")
			}

			admin := server.sent(http.MethodPost, "/makeAdmin")
			if len(admin) != len(testCase.wantAdmin) {
				t.Fatalf("%d makeAdmin calls, want %d", len(admin), len(testCase.wantAdmin))
			}
			for i, want := range testCase.wantAdmin {
				if strings.TrimSpace(admin[i].body) != want {
					t.Errorf("makeAdmin body %s, want %s", admin[i].body, want)
				}
			}

			var state userResourceModel
			resp.Diagnostics.Append(resp.State.Get(t.Context(), &state)...)
			if state.PrimaryEmail.ValueString() != "Alice@Example.com" {
				t.Errorf("primary_email = %q, want the configured spelling", state.PrimaryEmail.ValueString())
			}
			if want := testCase.plan["is_admin"] == true; state.IsAdmin.ValueBool() != want {
				t.Errorf("is_admin = %v, want %v", state.IsAdmin.ValueBool(), want)
			}
			if !state.ChangePasswordAtNextLogin.ValueBool() {
				t.Error("change_password_at_next_login read as false, though configured true")
			}
		})
	}
}

func TestUserResourceCreateAdmin(t *testing.T) {
	t.Parallel()

	server := userServer(false)
	client, _, data := testClients(t, server)
	r := &userResource{client: client, providerData: data}
	s := resourceSchemaOf(t, r)

	attributes := userAttributes(map[string]any{"is_admin": true, "id": tftypes.NewValue(tftypes.String, tftypes.UnknownValue)})
	resp := &resource.CreateResponse{State: tfsdk.State{Schema: s}}
	r.Create(t.Context(), resource.CreateRequest{Plan: tfsdk.Plan{Schema: s, Raw: rawValue(t, s, attributes)}}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("create: %v", resp.Diagnostics)
	}
	if calls := server.sent(http.MethodPost, "/makeAdmin"); len(calls) != 1 {
		t.Errorf("%d makeAdmin calls, want 1", len(calls))
	}

	var state userResourceModel
	resp.Diagnostics.Append(resp.State.Get(t.Context(), &state)...)
	if !state.IsAdmin.ValueBool() {
		t.Error("a user created with is_admin = true is in state as no admin")
	}
}

func TestUserResourceDeleteGone(t *testing.T) {
	t.Parallel()

	client, _, data := testClients(t, userServer(false))
	r := &userResource{client: client, providerData: data}
	s := resourceSchemaOf(t, r)

	resp := &resource.DeleteResponse{}
	r.Delete(t.Context(), resource.DeleteRequest{State: tfsdk.State{Schema: s, Raw: rawValue(t, s, userAttributes(nil))}}, resp)
	if resp.Diagnostics.HasError() {
		t.Errorf("deleting a user already gone: %v", resp.Diagnostics)
	}
}

func TestUserResourceModifyPlan(t *testing.T) {
	t.Parallel()

	computed := map[string]any{"etag": "etag-1", "full_name": "Alice Doe", "suspension_reason": ""}
	testCases := []struct {
		name        string
		changes     map[string]any
		wantUnknown []string
	}{
		{name: "nothing changes", changes: map[string]any{}},
		{name: "a rename", changes: map[string]any{"given_name": "Alicia"}, wantUnknown: []string{"etag", "full_name"}},
		{name: "a suspension", changes: map[string]any{"suspended": true}, wantUnknown: []string{"etag", "suspension_reason"}},
		{name: "another setting", changes: map[string]any{"org_unit_path": "/Staff"}, wantUnknown: []string{"etag"}},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			r := &userResource{}
			s := resourceSchemaOf(t, r)
			state := userAttributes(computed)
			plan := userAttributes(computed)
			for name, value := range testCase.changes {
				plan[name] = value
			}

			resp := &resource.ModifyPlanResponse{Plan: tfsdk.Plan{Schema: s, Raw: rawValue(t, s, plan)}}
			r.ModifyPlan(t.Context(), resource.ModifyPlanRequest{
				State: tfsdk.State{Schema: s, Raw: rawValue(t, s, state)},
				Plan:  tfsdk.Plan{Schema: s, Raw: rawValue(t, s, plan)},
			}, resp)
			if resp.Diagnostics.HasError() {
				t.Fatalf("modify plan: %v", resp.Diagnostics)
			}

			var planned userResourceModel
			resp.Diagnostics.Append(resp.Plan.Get(t.Context(), &planned)...)
			unknown := map[string]bool{
				"etag":              planned.Etag.IsUnknown(),
				"full_name":         planned.FullName.IsUnknown(),
				"suspension_reason": planned.SuspensionReason.IsUnknown(),
			}
			for name, isUnknown := range unknown {
				want := false
				for _, wanted := range testCase.wantUnknown {
					want = want || wanted == name
				}
				if isUnknown != want {
					t.Errorf("%s unknown: %v, want %v", name, isUnknown, want)
				}
			}
		})
	}
}

func TestMapUserToState_ChangePasswordFlag(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name   string
		prior  bool
		remote bool
		want   bool
	}{
		{name: "the user has changed their password", prior: true, remote: false, want: true},
		{name: "asked out of band", prior: false, remote: true, want: true},
		{name: "never asked", prior: false, remote: false, want: false},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			state := &userResourceModel{ChangePasswordAtNextLogin: types.BoolValue(testCase.prior)}
			mapUserToState(&user.User{ChangePasswordAtNextLogin: testCase.remote}, state)
			if state.ChangePasswordAtNextLogin.ValueBool() != testCase.want {
				t.Errorf("got %v, want %v", state.ChangePasswordAtNextLogin.ValueBool(), testCase.want)
			}
		})
	}
}
