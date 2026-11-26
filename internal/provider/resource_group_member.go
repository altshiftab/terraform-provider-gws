package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/altshiftab/utils_go/pkg/cloud/gws/directory"
	"github.com/altshiftab/utils_go/pkg/cloud/gws/directory/types/member"
	altshiftErrors "github.com/altshiftab/utils_go/pkg/errors"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ resource.Resource                = &groupMemberResource{}
	_ resource.ResourceWithImportState = &groupMemberResource{}
	_ resource.ResourceWithModifyPlan  = &groupMemberResource{}
)

type groupMemberResourceModel struct {
	Id               types.String `tfsdk:"id"`
	GroupKey         types.String `tfsdk:"group_key"`
	Email            types.String `tfsdk:"email"`
	Role             types.String `tfsdk:"role"`
	Type             types.String `tfsdk:"type"`
	DeliverySettings types.String `tfsdk:"delivery_settings"`
	Etag             types.String `tfsdk:"etag"`
	Status           types.String `tfsdk:"status"`
}

type groupMemberResource struct {
	client       *directory.Client
	providerData *gwsProviderData
}

func NewGroupMemberResource() resource.Resource {
	return &groupMemberResource{}
}

func (r *groupMemberResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_group_member"
}

func (r *groupMemberResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages a member of a Google Workspace group.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:    true,
				Description: "The unique ID of the group member.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			groupKeyAttribute: schema.StringAttribute{
				Required:    true,
				Description: groupKeyDescription,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			emailAttribute: schema.StringAttribute{
				Required:    true,
				Description: "The member's email address.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"role": schema.StringAttribute{
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString("MEMBER"),
				Description: "The member's role in the group. OWNER, MANAGER, or MEMBER.",
			},
			"type": schema.StringAttribute{
				Computed:    true,
				Description: "The type of group member (USER, GROUP, etc.).",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"delivery_settings": schema.StringAttribute{
				Optional:    true,
				Computed:    true,
				Description: "Delivery settings for the member. ALL_MAIL, DAILY, DIGEST, DISABLED, or NONE.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"etag": schema.StringAttribute{
				Computed:    true,
				Description: etagDescription,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"status": schema.StringAttribute{
				Computed:    true,
				Description: "The status of the member.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
		},
	}
}

func (r *groupMemberResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	data := getProviderData(req.ProviderData, &resp.Diagnostics)
	if data == nil {
		return
	}
	r.client = data.directoryClient
	r.providerData = data
}

// ModifyPlan leaves the etag unknown when the membership changes: the update answers with a new one.
func (r *groupMemberResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}

	var state, plan groupMemberResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if !state.Role.Equal(plan.Role) || !state.DeliverySettings.Equal(plan.DeliverySettings) {
		plan.Etag = types.StringUnknown()
		resp.Diagnostics.Append(resp.Plan.Set(ctx, plan)...)
	}
}

func (r *groupMemberResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan groupMemberResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	apiMember := &member.Member{
		Email:            plan.Email.ValueString(),
		Role:             plan.Role.ValueString(),
		DeliverySettings: plan.DeliverySettings.ValueString(),
	}

	groupKey := plan.GroupKey.ValueString()
	// A group created in the same apply answers 404 here for a while; see awaitConsistent.
	var createdMember *member.Member
	err := awaitConsistent(ctx, func() error {
		var err error
		createdMember, err = r.client.CreateMember(ctx, groupKey, apiMember, fetchOptions(r.providerData)...)
		return err
	})
	if err != nil {
		resp.Diagnostics.AddError(
			"Error creating group member",
			fmt.Sprintf("Could not add %s to group %s: %s", plan.Email.ValueString(), groupKey, apiErrorDetail(err)),
		)
		return
	}

	// members.insert omits the member ID for an address outside the Workspace
	// domain, and Read cannot fall back to the email for such a member, since
	// members.get returns 404 for it. Take the ID from the member list instead.
	// Failing to is not worth aborting a membership that was created: Read
	// resolves the ID the same way, so state repairs itself on the next refresh.
	if createdMember != nil && createdMember.Id == "" {
		if listed, listErr := r.findMember(ctx, groupKey, createdMember.Email); listErr == nil && listed != nil {
			createdMember.Id = listed.Id
		}
	}

	mapMemberToState(createdMember, &plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *groupMemberResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state groupMemberResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	groupKey := state.GroupKey.ValueString()
	email := state.Email.ValueString()
	// Prefer the member ID: members.get returns 404 by email for external members
	// (a different domain), but always resolves by the stable member ID.
	memberKey := state.Id.ValueString()
	if memberKey == "" {
		memberKey = email
	}

	apiMember, err := r.client.GetMember(ctx, groupKey, memberKey, fetchOptions(r.providerData)...)
	if err != nil {
		if !isNotFound(err) {
			resp.Diagnostics.AddError(
				"Error reading group member",
				fmt.Sprintf("Could not read member %s in group %s: %s", memberKey, groupKey, apiErrorDetail(err)),
			)
			return
		}

		// A 404 does not settle it. The lookup key may be an email that
		// members.get refuses to resolve because the member is external, and an ID
		// can go stale when a membership is recreated out of band. The member list
		// answers both cases, and mapping its result back into state records the
		// ID that later reads need.
		apiMember, err = r.findMember(ctx, groupKey, email)
		if isNotFound(err) {
			// The group itself is gone, and the membership with it.
			resp.State.RemoveResource(ctx)
			return
		}
		if err != nil {
			resp.Diagnostics.AddError(
				"Error reading group member",
				fmt.Sprintf("Could not read member %s in group %s: %s", email, groupKey, apiErrorDetail(err)),
			)
			return
		}
	}

	if apiMember == nil {
		resp.State.RemoveResource(ctx)
		return
	}

	mapMemberToState(apiMember, &state)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *groupMemberResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan groupMemberResourceModel
	var state groupMemberResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	groupKey := state.GroupKey.ValueString()
	memberKey := state.Id.ValueString()
	if memberKey == "" {
		memberKey = state.Email.ValueString()
	}

	apiMember := &member.Member{
		Email:            plan.Email.ValueString(),
		Role:             plan.Role.ValueString(),
		DeliverySettings: plan.DeliverySettings.ValueString(),
	}

	updatedMember, err := r.client.UpdateMember(ctx, groupKey, memberKey, apiMember, fetchOptions(r.providerData)...)
	if err != nil {
		resp.Diagnostics.AddError(
			"Error updating group member",
			fmt.Sprintf("Could not update member %s in group %s: %s", memberKey, groupKey, apiErrorDetail(err)),
		)
		return
	}

	mapMemberToState(updatedMember, &plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *groupMemberResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state groupMemberResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	groupKey := state.GroupKey.ValueString()
	memberKey := state.Id.ValueString()
	if memberKey == "" {
		memberKey = state.Email.ValueString()
	}

	err := r.client.DeleteMember(ctx, groupKey, memberKey, fetchOptions(r.providerData)...)
	if err != nil && !isNotFound(err) {
		resp.Diagnostics.AddError(
			"Error deleting group member",
			fmt.Sprintf("Could not remove member %s from group %s: %s", memberKey, groupKey, apiErrorDetail(err)),
		)
		return
	}
}

func (r *groupMemberResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts := strings.SplitN(req.ID, "/", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		resp.Diagnostics.AddError(
			"Invalid import ID",
			fmt.Sprintf("Expected format: group_key/member_email (member_id also accepted), got: %s", req.ID),
		)
		return
	}
	groupKey := parts[0]
	memberKey := parts[1]

	// members.get returns 404 by email for external members (a different domain),
	// so resolve the member via the member list and key state on the stable member
	// ID. memberKey may be an email or an ID.
	match, err := r.findMember(ctx, groupKey, memberKey)
	if err != nil {
		resp.Diagnostics.AddError(
			"Error listing group members for import",
			fmt.Sprintf("Could not list members of group %s: %s", groupKey, apiErrorDetail(err)),
		)
		return
	}

	if match == nil {
		resp.Diagnostics.AddError(
			"Group member not found",
			fmt.Sprintf("No member %q found in group %s.", memberKey, groupKey),
		)
		return
	}

	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(groupKeyAttribute), groupKey)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(emailAttribute), match.Email)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), match.Id)...)
}

func (r *groupMemberResource) findMember(ctx context.Context, groupKey string, memberKey string) (*member.Member, error) {
	return findGroupMember(ctx, r.client, r.providerData, groupKey, memberKey)
}

// findGroupMember locates a member of a group by ID or email address through the
// member list, the one lookup that works for every member: members.get resolves
// an external member by ID alone, and members.insert does not report that ID.
// A member the group does not have is reported as a nil member and no error.
func findGroupMember(ctx context.Context, client *directory.Client, data *gwsProviderData, groupKey string, memberKey string) (*member.Member, error) {
	members, err := client.ListMembers(ctx, groupKey, fetchOptions(data)...)
	if err != nil {
		return nil, altshiftErrors.New(fmt.Errorf("list members: %w", err), groupKey)
	}

	for _, m := range members {
		if m == nil {
			continue
		}
		if m.Id == memberKey || strings.EqualFold(m.Email, memberKey) {
			return m, nil
		}
	}

	return nil, nil
}

func mapMemberToState(m *member.Member, state *groupMemberResourceModel) {
	if m == nil {
		return
	}

	state.Id = types.StringValue(m.Id)
	state.Email = addressValue(m.Email, state.Email)
	state.Role = types.StringValue(m.Role)
	state.Type = types.StringValue(m.Type)
	state.Status = types.StringValue(m.Status)
	state.Etag = types.StringValue(m.Etag)
	state.DeliverySettings = types.StringValue(m.DeliverySettings)
}
