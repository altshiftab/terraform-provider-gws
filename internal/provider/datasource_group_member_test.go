package provider

import (
	"testing"

	"github.com/altshiftab/utils_go/pkg/cloud/gws/directory/types/member"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

func dataSourceConfig(t *testing.T, d datasource.DataSource, attributes map[string]string) (tfsdk.Config, tfsdk.State) {
	t.Helper()

	schemaResp := &datasource.SchemaResponse{}
	d.Schema(t.Context(), datasource.SchemaRequest{}, schemaResp)
	objectType, ok := schemaResp.Schema.Type().TerraformType(t.Context()).(tftypes.Object)
	if !ok {
		t.Fatal("schema type is not an object")
	}
	values := make(map[string]tftypes.Value, len(objectType.AttributeTypes))
	for name, attributeType := range objectType.AttributeTypes {
		if value, named := attributes[name]; named {
			values[name] = tftypes.NewValue(attributeType, value)
			continue
		}
		values[name] = tftypes.NewValue(attributeType, nil)
	}

	return tfsdk.Config{Schema: schemaResp.Schema, Raw: tftypes.NewValue(objectType, values)}, tfsdk.State{Schema: schemaResp.Schema}
}

// TestGroupMemberDataSource_External reads a member outside the domain, which members.get will not
// resolve by address.
func TestGroupMemberDataSource_External(t *testing.T) {
	t.Parallel()

	handler := &memberHandler{list: []*member.Member{{Id: testMemberId, Email: testMemberEmail, Role: "MEMBER", Type: "USER"}}}
	client, _, data := testClients(t, handler)
	d := &groupMemberDataSource{client: client, providerData: data}

	config, state := dataSourceConfig(t, d, map[string]string{groupKeyAttribute: testGroupKey, emailAttribute: testMemberEmail})
	resp := &datasource.ReadResponse{State: state}
	d.Read(t.Context(), datasource.ReadRequest{Config: config}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("read: %v", resp.Diagnostics)
	}
	if got := stateAttribute(t, resp.State, "id"); got != testMemberId {
		t.Errorf("id = %q, want %q", got, testMemberId)
	}
}

// TestGroupMembersDataSource_Empty reads a group without members, whose list has to be empty
// rather than null for length() and for_each to take it.
func TestGroupMembersDataSource_Empty(t *testing.T) {
	t.Parallel()

	client, _, data := testClients(t, &memberHandler{})
	d := &groupMembersDataSource{client: client, providerData: data}

	config, state := dataSourceConfig(t, d, map[string]string{groupKeyAttribute: testGroupKey})
	resp := &datasource.ReadResponse{State: state}
	d.Read(t.Context(), datasource.ReadRequest{Config: config}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatalf("read: %v", resp.Diagnostics)
	}

	var model groupMembersDataSourceModel
	resp.Diagnostics.Append(resp.State.Get(t.Context(), &model)...)
	if resp.Diagnostics.HasError() {
		t.Fatalf("state: %v", resp.Diagnostics)
	}
	if model.Members == nil {
		t.Error("members of an empty group read as null")
	}
}
