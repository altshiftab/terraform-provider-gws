package provider

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"strings"

	"github.com/altshiftab/utils_go/pkg/cloud/gws/gmail"
	"github.com/altshiftab/utils_go/pkg/cloud/gws/gmail/types/send_as"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ resource.Resource                = &gmailSendAsResource{}
	_ resource.ResourceWithImportState = &gmailSendAsResource{}
)

type gmailSendAsResourceModel struct {
	UserId             types.String `tfsdk:"user_id"`
	SendAsEmail        types.String `tfsdk:"send_as_email"`
	DisplayName        types.String `tfsdk:"display_name"`
	ReplyToAddress     types.String `tfsdk:"reply_to_address"`
	Signature          types.String `tfsdk:"signature"`
	TreatAsAlias       types.Bool   `tfsdk:"treat_as_alias"`
	IsPrimary          types.Bool   `tfsdk:"is_primary"`
	IsDefault          types.Bool   `tfsdk:"is_default"`
	VerificationStatus types.String `tfsdk:"verification_status"`
}

type gmailSendAsResource struct {
	client       *gmail.Client
	providerData *gwsProviderData
}

func NewGmailSendAsResource() resource.Resource {
	return &gmailSendAsResource{}
}

func (r *gmailSendAsResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_gmail_send_as"
}

func (r *gmailSendAsResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages a Gmail send-as alias for a Google Workspace user.",
		Attributes: map[string]schema.Attribute{
			gmailUserIdAttribute: schema.StringAttribute{
				Required:    true,
				Description: gmailUserIdDescription,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"send_as_email": schema.StringAttribute{
				Required:    true,
				Description: "The email address that appears in the \"From:\" header for mail sent using this alias.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"display_name": schema.StringAttribute{
				Optional:    true,
				Description: "A name that appears in the \"From:\" header for mail sent using this alias.",
			},
			"reply_to_address": schema.StringAttribute{
				Optional:    true,
				Description: "An optional email address that is included in a \"Reply-To:\" header for mail sent using this alias.",
			},
			"signature": schema.StringAttribute{
				Optional:    true,
				Description: "An optional HTML signature that is included in messages composed with this alias in the Gmail web UI.",
			},
			"treat_as_alias": schema.BoolAttribute{
				Optional:    true,
				Computed:    true,
				Description: "Whether Gmail should treat this address as an alias for the user's primary email address.",
				PlanModifiers: []planmodifier.Bool{
					boolplanmodifier.UseStateForUnknown(),
				},
			},
			"is_primary": schema.BoolAttribute{
				Computed:    true,
				Description: "Whether this address is the primary address used to login to the account.",
				PlanModifiers: []planmodifier.Bool{
					boolplanmodifier.UseStateForUnknown(),
				},
			},
			"is_default": schema.BoolAttribute{
				Computed:    true,
				Description: "Whether this address is selected as the default \"From:\" address in situations such as composing a new message or sending a vacation auto-reply.",
				PlanModifiers: []planmodifier.Bool{
					boolplanmodifier.UseStateForUnknown(),
				},
			},
			verificationStatusAttribute: schema.StringAttribute{
				Computed:    true,
				Description: "Indicates whether this address has been verified for use as a send-as alias.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
		},
	}
}

func (r *gmailSendAsResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	data := getProviderData(req.ProviderData, &resp.Diagnostics)
	if data == nil {
		return
	}
	r.client = data.gmailClient
	r.providerData = data
}

func (r *gmailSendAsResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan gmailSendAsResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	apiSendAs := buildSendAsFromPlan(&plan)

	userId := plan.UserId.ValueString()
	created, err := r.client.CreateSendAs(ctx, userId, apiSendAs, fetchOptions(r.providerData)...)
	if err != nil {
		resp.Diagnostics.AddError(
			"Error creating Gmail send-as alias",
			fmt.Sprintf("Could not create send-as alias %s for user %s: %s", plan.SendAsEmail.ValueString(), userId, apiErrorDetail(err)),
		)
		return
	}

	configured := plan.Signature
	mapSendAsToState(created, &plan)
	resp.Diagnostics.Append(keepConfiguredSignature(ctx, configured, &plan, resp.Private)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *gmailSendAsResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state gmailSendAsResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	userId := state.UserId.ValueString()
	sendAsEmail := state.SendAsEmail.ValueString()

	apiSendAs, err := r.client.GetSendAs(ctx, userId, sendAsEmail, fetchOptions(r.providerData)...)
	if err != nil {
		handleReadError(ctx, resp, err, "Error reading Gmail send-as alias", fmt.Sprintf("Could not read send-as alias %s for user %s", sendAsEmail, userId))
		return
	}

	if apiSendAs == nil {
		resp.State.RemoveResource(ctx)
		return
	}

	mapSendAsToState(apiSendAs, &state)
	resp.Diagnostics.Append(readSignature(ctx, &state, req.Private, resp.Private)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *gmailSendAsResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan gmailSendAsResourceModel
	var state gmailSendAsResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	apiSendAs := buildSendAsFromPlan(&plan)

	userId := state.UserId.ValueString()
	sendAsEmail := state.SendAsEmail.ValueString()

	updated, err := r.client.UpdateSendAs(ctx, userId, sendAsEmail, apiSendAs, fetchOptions(r.providerData)...)
	if err != nil {
		resp.Diagnostics.AddError(
			"Error updating Gmail send-as alias",
			fmt.Sprintf("Could not update send-as alias %s for user %s: %s", sendAsEmail, userId, apiErrorDetail(err)),
		)
		return
	}

	configured := plan.Signature
	mapSendAsToState(updated, &plan)
	resp.Diagnostics.Append(keepConfiguredSignature(ctx, configured, &plan, resp.Private)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *gmailSendAsResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state gmailSendAsResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	userId := state.UserId.ValueString()
	sendAsEmail := state.SendAsEmail.ValueString()

	err := r.client.DeleteSendAs(ctx, userId, sendAsEmail, fetchOptions(r.providerData)...)
	if err != nil && !isNotFound(err) {
		resp.Diagnostics.AddError(
			"Error deleting Gmail send-as alias",
			fmt.Sprintf("Could not delete send-as alias %s for user %s: %s", sendAsEmail, userId, apiErrorDetail(err)),
		)
		return
	}
}

func (r *gmailSendAsResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts := strings.SplitN(req.ID, "/", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		resp.Diagnostics.AddError(
			"Invalid import ID",
			fmt.Sprintf("Expected format: user_id/send_as_email, got: %s", req.ID),
		)
		return
	}

	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(gmailUserIdAttribute), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("send_as_email"), parts[1])...)
}

func buildSendAsFromPlan(plan *gmailSendAsResourceModel) *send_as.SendAs {
	s := &send_as.SendAs{
		SendAsEmail: plan.SendAsEmail.ValueString(),
	}

	if !plan.DisplayName.IsNull() && !plan.DisplayName.IsUnknown() {
		s.DisplayName = plan.DisplayName.ValueString()
	}
	if !plan.ReplyToAddress.IsNull() && !plan.ReplyToAddress.IsUnknown() {
		s.ReplyToAddress = plan.ReplyToAddress.ValueString()
	}
	if !plan.Signature.IsNull() && !plan.Signature.IsUnknown() {
		s.Signature = plan.Signature.ValueString()
	}
	if !plan.TreatAsAlias.IsNull() && !plan.TreatAsAlias.IsUnknown() {
		s.TreatAsAlias = plan.TreatAsAlias.ValueBool()
	}

	return s
}

func mapSendAsToState(s *send_as.SendAs, state *gmailSendAsResourceModel) {
	if s == nil {
		return
	}

	state.SendAsEmail = addressValue(s.SendAsEmail, state.SendAsEmail)

	// These are optional (not computed); an empty string from the API stays as configured, null or "".
	state.DisplayName = optionalStringValue(s.DisplayName, state.DisplayName)
	state.ReplyToAddress = optionalStringValue(s.ReplyToAddress, state.ReplyToAddress)
	state.Signature = optionalStringValue(s.Signature, state.Signature)

	state.TreatAsAlias = types.BoolValue(s.TreatAsAlias)
	state.IsPrimary = types.BoolValue(s.IsPrimary)
	state.IsDefault = types.BoolValue(s.IsDefault)
	state.VerificationStatus = types.StringValue(s.VerificationStatus)
}

// signatureKey names the private state that records how Gmail stored the configured signature.
const signatureKey = "signature"

// storedSignature is a signature as configured and as Gmail stored it. Gmail sanitises the HTML of
// a signature before it stores it, so what it answers with can differ from what it was given while
// meaning the same.
type storedSignature struct {
	Configured string `json:"configured"`
	Stored     string `json:"stored"`
}

type privateState interface {
	GetKey(ctx context.Context, key string) ([]byte, diag.Diagnostics)
	SetKey(ctx context.Context, key string, value []byte) diag.Diagnostics
}

// keepConfiguredSignature writes the configured signature to state in place of the one Gmail
// stored, and records the pair, so that Read can tell Gmail's sanitising from a signature changed
// out of band.
func keepConfiguredSignature(ctx context.Context, configured types.String, state *gmailSendAsResourceModel, private privateState) diag.Diagnostics {
	if configured.IsNull() || configured.IsUnknown() || state.Signature.Equal(configured) {
		return private.SetKey(ctx, signatureKey, nil)
	}

	recorded, err := json.Marshal(&storedSignature{Configured: configured.ValueString(), Stored: state.Signature.ValueString()})
	if err != nil {
		return diag.Diagnostics{diag.NewErrorDiagnostic("Error recording the stored signature", err.Error())}
	}
	state.Signature = configured

	return private.SetKey(ctx, signatureKey, recorded)
}

// readSignature reads back as configured a signature Gmail still holds as it stored it.
func readSignature(ctx context.Context, state *gmailSendAsResourceModel, previous privateState, next privateState) diag.Diagnostics {
	recorded, diagnostics := previous.GetKey(ctx, signatureKey)
	if diagnostics.HasError() || len(recorded) == 0 {
		return diagnostics
	}

	var signature storedSignature
	if err := json.Unmarshal(recorded, &signature); err != nil {
		return append(diagnostics, next.SetKey(ctx, signatureKey, nil)...)
	}
	if state.Signature.ValueString() == signature.Stored {
		state.Signature = types.StringValue(signature.Configured)
		return diagnostics
	}

	return append(diagnostics, next.SetKey(ctx, signatureKey, nil)...)
}
