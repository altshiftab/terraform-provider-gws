package provider

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// Two pages as the Policy API sent them for 2-step verification and passkeys, identifiers invented: an ADMIN
// policy an administrator set, and the SYSTEM one standing in for a setting never set.
const (
	policiesFirstPage = `{
  "policies": [
    {
      "name": "policies/aaaa1",
      "customer": "customers/C00000000",
      "policyQuery": {
        "query": "entity.org_units.exists(org_unit, org_unit.org_unit_id == orgUnitId('00abc'))",
        "orgUnit": "orgUnits/00abc",
        "sortOrder": 201.00044
      },
      "setting": {"type": "settings/security.two_step_verification_device_trust", "value": { "allowTrustingDevice" : false }},
      "type": "ADMIN"
    }
  ],
  "nextPageToken": "page-2"
}`
	policiesSecondPage = `{
  "policies": [
    {
      "name": "policies/aaaa2",
      "customer": "customers/C00000000",
      "policyQuery": {"orgUnit": "orgUnits/00abc", "group": "groups/00def", "sortOrder": 100.00005},
      "setting": {"type": "settings/security.passkeys_restriction", "value": {"allowedPasskeysType": "ANY_DEVICE_OR_PLATFORM"}},
      "type": "SYSTEM"
    }
  ]
}`
)

func TestPoliciesDataSource(t *testing.T) {
	t.Parallel()

	const filter = `setting.type.matches(".*security\\.(two_step_verification|passkeys).*")`

	testCases := []struct {
		name    string
		filter  string
		pages   map[string]string
		status  int
		wantErr bool
		want    []*policyEntryModel
	}{
		{
			name:   "every page, values compacted",
			filter: filter,
			pages:  map[string]string{"": policiesFirstPage, "page-2": policiesSecondPage},
			want: []*policyEntryModel{
				{
					Name: str("policies/aaaa1"), Customer: str("customers/C00000000"), OrgUnit: str("orgUnits/00abc"), Group: str(""),
					Query:       str("entity.org_units.exists(org_unit, org_unit.org_unit_id == orgUnitId('00abc'))"),
					SortOrder:   float(201.00044),
					Type:        str("ADMIN"),
					SettingType: str("settings/security.two_step_verification_device_trust"),
					Value:       str(`{"allowTrustingDevice":false}`),
				},
				{
					Name: str("policies/aaaa2"), Customer: str("customers/C00000000"), OrgUnit: str("orgUnits/00abc"), Group: str("groups/00def"),
					Query:       str(""),
					SortOrder:   float(100.00005),
					Type:        str("SYSTEM"),
					SettingType: str("settings/security.passkeys_restriction"),
					Value:       str(`{"allowedPasskeysType":"ANY_DEVICE_OR_PLATFORM"}`),
				},
			},
		},
		{
			name:  "nothing chosen is an empty list",
			pages: map[string]string{"": `{}`},
			want:  []*policyEntryModel{},
		},
		{
			name:    "a refusal is an error",
			filter:  filter,
			pages:   map[string]string{"": `{"error":{"code":403,"message":"Request had insufficient authentication scopes.","status":"PERMISSION_DENIED"}}`},
			status:  http.StatusForbidden,
			wantErr: true,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			handler := &recorder{respond: func(w http.ResponseWriter, request *recordedRequest) {
				w.Header().Set("Content-Type", "application/json")
				if testCase.status != 0 {
					w.WriteHeader(testCase.status)
				}
				_, _ = w.Write([]byte(testCase.pages[request.query.Get("pageToken")]))
			}}
			_, _, data := testClients(t, handler)
			d := &policiesDataSource{client: data.policiesClient, providerData: data}

			attributes := map[string]string{}
			if testCase.filter != "" {
				attributes["filter"] = testCase.filter
			}
			config, state := dataSourceConfig(t, d, attributes)
			resp := &datasource.ReadResponse{State: state}
			d.Read(t.Context(), datasource.ReadRequest{Config: config}, resp)
			if resp.Diagnostics.HasError() != testCase.wantErr {
				t.Fatalf("read diagnostics %v, want an error: %t", resp.Diagnostics, testCase.wantErr)
			}
			if testCase.wantErr {
				if detail := resp.Diagnostics.Errors()[0].Detail(); !strings.Contains(detail, "insufficient authentication scopes") {
					t.Errorf("error %q does not carry Google's reason", detail)
				}
				return
			}

			var got policiesDataSourceModel
			resp.Diagnostics.Append(resp.State.Get(t.Context(), &got)...)
			if resp.Diagnostics.HasError() {
				t.Fatalf("state: %v", resp.Diagnostics)
			}
			if got.Policies == nil {
				t.Fatal("policies is null, want a list")
			}
			if !slices.EqualFunc(got.Policies, testCase.want, equalPolicyEntries) {
				t.Errorf("policies\n%+v\nwant\n%+v", deref(got.Policies), deref(testCase.want))
			}
			sent := handler.sent(http.MethodGet, "/v1/policies")
			if len(sent) != len(testCase.pages) {
				t.Errorf("%d requests, want one per page: %d", len(sent), len(testCase.pages))
			}
			for _, request := range sent {
				if filter := request.query.Get("filter"); filter != testCase.filter {
					t.Errorf("filter %q sent, want %q", filter, testCase.filter)
				}
			}
		})
	}
}

// A policy without a query reads as empty strings, not nulls, so that a comparison in a check holds.
func TestPoliciesDataSource_NoQuery(t *testing.T) {
	t.Parallel()

	handler := &recorder{respond: func(w http.ResponseWriter, _ *recordedRequest) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"policies":[{"name":"policies/aaaa3","setting":{"type":"settings/x","value":{"a":1}}}]}`))
	}}
	_, _, data := testClients(t, handler)
	d := &policiesDataSource{client: data.policiesClient, providerData: data}
	config, state := dataSourceConfig(t, d, nil)
	resp := &datasource.ReadResponse{State: state}
	d.Read(t.Context(), datasource.ReadRequest{Config: config}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("read: %v", resp.Diagnostics)
	}
	var got policiesDataSourceModel
	resp.Diagnostics.Append(resp.State.Get(t.Context(), &got)...)
	if len(got.Policies) != 1 || got.Policies[0].Value.ValueString() != `{"a":1}` || got.Policies[0].OrgUnit.ValueString() != "" {
		t.Errorf("a policy without a query: %+v", deref(got.Policies))
	}
}

// equalPolicyEntries compares through Equal: a Float64 holds a pointer, so == compares addresses.
func equalPolicyEntries(a, b *policyEntryModel) bool {
	return a.Name.Equal(b.Name) && a.Customer.Equal(b.Customer) && a.OrgUnit.Equal(b.OrgUnit) && a.Group.Equal(b.Group) &&
		a.Query.Equal(b.Query) && a.SortOrder.Equal(b.SortOrder) && a.Type.Equal(b.Type) &&
		a.SettingType.Equal(b.SettingType) && a.Value.Equal(b.Value)
}

func str(value string) types.String { return types.StringValue(value) }

func float(value float64) types.Float64 { return types.Float64Value(value) }

func deref(entries []*policyEntryModel) []policyEntryModel {
	values := make([]policyEntryModel, 0, len(entries))
	for _, entry := range entries {
		values = append(values, *entry)
	}
	return values
}
