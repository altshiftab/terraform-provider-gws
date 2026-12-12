package provider

import (
	"context"
	"fmt"
	"slices"

	"github.com/altshiftab/utils_go/pkg/cloud/gws/policies"
	"github.com/altshiftab/utils_go/pkg/cloud/gws/policies/types/policy"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var _ datasource.DataSource = &policiesDataSource{}

type policiesDataSourceModel struct {
	Filter   types.String        `tfsdk:"filter"`
	Policies []*policyEntryModel `tfsdk:"policies"`
}

type policyEntryModel struct {
	Name        types.String  `tfsdk:"name"`
	Customer    types.String  `tfsdk:"customer"`
	OrgUnit     types.String  `tfsdk:"org_unit"`
	Group       types.String  `tfsdk:"group"`
	Query       types.String  `tfsdk:"query"`
	SortOrder   types.Float64 `tfsdk:"sort_order"`
	Type        types.String  `tfsdk:"type"`
	SettingType types.String  `tfsdk:"setting_type"`
	Value       types.String  `tfsdk:"value"`
}

type policiesDataSource struct {
	client       *policies.Client
	providerData *gwsProviderData
}

func NewPoliciesDataSource() datasource.DataSource {
	return &policiesDataSource{}
}

func (d *policiesDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_policies"
}

func (d *policiesDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Lists the Workspace settings the Cloud Identity Policy API reports, as policies: 2-step verification, passkeys and the other applications' settings, on organizational units and groups. " +
			"A setting an administrator set is an ADMIN policy; one never set is reported as Google's default, a SYSTEM policy. " +
			"Needs the scope https://www.googleapis.com/auth/cloud-identity.policies.readonly (or cloud-identity.policies).",
		Attributes: map[string]schema.Attribute{
			"filter": schema.StringAttribute{
				Optional: true,
				Description: "A CEL expression choosing the policies, such as " +
					"`setting.type.matches(\".*security\\\\.two_step_verification.*\")`; every policy when unset.",
			},
			"policies": schema.ListNestedAttribute{
				Computed:    true,
				Description: "The policies the filter chose, in the order the API lists them.",
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"name":            schema.StringAttribute{Computed: true, Description: "The policy's identifier, `policies/{policy}`."},
						customerAttribute: schema.StringAttribute{Computed: true, Description: "The customer, `customers/{customerId}`."},
						"org_unit":        schema.StringAttribute{Computed: true, Description: "The organizational unit the policy applies to, `orgUnits/{orgUnitId}`."},
						"group":           schema.StringAttribute{Computed: true, Description: "The group the policy applies to, `groups/{groupId}`; empty unless the policy targets one group."},
						queryAttribute:    schema.StringAttribute{Computed: true, Description: "The CEL expression choosing whom the policy applies to."},
						"sort_order": schema.Float64Attribute{
							Computed:    true,
							Description: "Orders the customer's policies of one setting type; no two share a value.",
						},
						"type":         schema.StringAttribute{Computed: true, Description: "`ADMIN` for a setting an administrator set, `SYSTEM` for Google's default."},
						"setting_type": schema.StringAttribute{Computed: true, Description: "The setting, such as `settings/security.two_step_verification_enforcement`."},
						"value": schema.StringAttribute{
							Computed:    true,
							Description: "The setting's fields as compact JSON, such as `{\"allowTrustingDevice\":false}`; read them with `jsondecode`.",
						},
					},
				},
			},
		},
	}
}

func (d *policiesDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}

	data, ok := req.ProviderData.(*gwsProviderData)
	if !ok {
		resp.Diagnostics.AddError(
			"Unexpected data source configure type",
			fmt.Sprintf("Expected *gwsProviderData, got %T", req.ProviderData),
		)
		return
	}

	d.client = data.policiesClient
	d.providerData = data
}

func (d *policiesDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var config policiesDataSourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}

	filter := config.Filter.ValueString()
	listed, err := d.client.List(ctx, filter, fetchOptions(d.providerData)...)
	if err != nil {
		resp.Diagnostics.AddError(
			"Error listing policies",
			fmt.Sprintf("Could not list the policies for filter %q: %s", filter, apiErrorDetail(err)),
		)
		return
	}

	// Empty rather than nil: a filter that chooses nothing gives an empty list, not a null one.
	entries := make([]*policyEntryModel, 0, len(listed))
	for _, p := range listed {
		if p == nil {
			continue
		}
		entry, err := policyEntry(p)
		if err != nil {
			resp.Diagnostics.AddError("Unreadable policy", fmt.Sprintf("Policy %s: %s", p.Name, err))
			return
		}
		entries = append(entries, entry)
	}

	config.Policies = entries
	resp.Diagnostics.Append(resp.State.Set(ctx, config)...)
}

// policyEntry is p as the data source reports it, its value compacted so that the API's spacing never shows
// as a change.
func policyEntry(p *policy.Policy) (*policyEntryModel, error) {
	entry := &policyEntryModel{
		Name:        types.StringValue(p.Name),
		Customer:    types.StringValue(p.Customer),
		OrgUnit:     types.StringValue(""),
		Group:       types.StringValue(""),
		Query:       types.StringValue(""),
		SortOrder:   types.Float64Value(0),
		Type:        types.StringValue(p.Type),
		SettingType: types.StringNull(),
		Value:       types.StringNull(),
	}
	if query := p.PolicyQuery; query != nil {
		entry.OrgUnit = types.StringValue(query.OrgUnit)
		entry.Group = types.StringValue(query.Group)
		entry.Query = types.StringValue(query.Query)
		entry.SortOrder = types.Float64Value(query.SortOrder)
	}
	if setting := p.Setting; setting != nil {
		entry.SettingType = types.StringValue(setting.Type)
		if len(setting.Value) != 0 {
			value := slices.Clone(setting.Value)
			if err := value.Compact(); err != nil {
				return nil, fmt.Errorf("value of %s: %w", setting.Type, err)
			}
			entry.Value = types.StringValue(string(value))
		}
	}

	return entry, nil
}
