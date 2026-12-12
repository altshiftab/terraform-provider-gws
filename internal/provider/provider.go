package provider

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"os"
	"time"

	altshiftGcp "github.com/altshiftab/utils_go/pkg/cloud/gcp"
	"github.com/altshiftab/utils_go/pkg/cloud/gcp/types/credentials_file"
	domainWideDelegationTokenSource "github.com/altshiftab/utils_go/pkg/cloud/gcp/types/token_source/domain_wide_delegation_token_source"
	serviceAccountTokenSource "github.com/altshiftab/utils_go/pkg/cloud/gcp/types/token_source/service_account_token_source"
	"github.com/altshiftab/utils_go/pkg/cloud/google_api"
	"github.com/altshiftab/utils_go/pkg/cloud/gws/directory"
	"github.com/altshiftab/utils_go/pkg/cloud/gws/drive"
	"github.com/altshiftab/utils_go/pkg/cloud/gws/drive/drive_config"
	"github.com/altshiftab/utils_go/pkg/cloud/gws/gmail"
	"github.com/altshiftab/utils_go/pkg/cloud/gws/groups_settings"
	"github.com/altshiftab/utils_go/pkg/cloud/gws/policies"
	"github.com/altshiftab/utils_go/pkg/http/types/fetch_config"
	"github.com/altshiftab/utils_go/pkg/http/types/fetch_config/retry_config"
	oauth2Config "github.com/altshiftab/utils_go/pkg/oauth2/types/config"
	"github.com/altshiftab/utils_go/pkg/oauth2/types/endpoint"
	"github.com/altshiftab/utils_go/pkg/oauth2/types/token"
	"github.com/altshiftab/utils_go/pkg/oauth2/types/token_source"
	altshiftOauth2Transport "github.com/altshiftab/utils_go/pkg/oauth2/types/transport"
	"github.com/altshiftab/utils_go/pkg/utils"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

const googleTokenURL = "https://oauth2.googleapis.com/token" //nolint:gosec // G101: a public endpoint, not a credential

// accessTokenEnvironmentVariable names an access token that signs the
// impersonation assertions in place of Application Default Credentials. It is
// the variable the google provider reads for the same purpose, so one token,
// minted by a wrapper around the whole run, serves both providers.
const accessTokenEnvironmentVariable = "GOOGLE_OAUTH_ACCESS_TOKEN" //nolint:gosec // the name of a variable, not a credential

// impersonationSigner returns the credential that calls signJwt on the
// delegating service account: accessToken when one is given, and otherwise what
// findDefaultCredentials -- Application Default Credentials -- finds. The token
// is used as it is and never refreshed; whoever minted it decides how long a run
// may last.
func impersonationSigner(
	ctx context.Context,
	accessToken string,
	findDefaultCredentials func(context.Context, []string, ...fetch_config.Option) (token_source.TokenSource, error),
) (token_source.TokenSource, error) {
	if accessToken != "" {
		return token_source.NewStatic(&token.Token{AccessToken: accessToken, TokenType: "Bearer"}), nil
	}

	signer, err := findDefaultCredentials(ctx, []string{"https://www.googleapis.com/auth/cloud-platform"})
	if err != nil {
		return nil, fmt.Errorf("find default credentials: %w", err)
	}

	return signer, nil
}

// defaultScopes covers every resource the provider offers. It is what Application
// Default Credentials without a block ask for; the service_account and
// impersonation blocks require theirs to be named.
var defaultScopes = []string{
	"https://www.googleapis.com/auth/admin.directory.user",
	"https://www.googleapis.com/auth/admin.directory.group",
	"https://www.googleapis.com/auth/admin.directory.group.member",
	"https://www.googleapis.com/auth/apps.groups.settings",
	"https://www.googleapis.com/auth/gmail.settings.basic",
	"https://www.googleapis.com/auth/gmail.settings.sharing",
	"https://www.googleapis.com/auth/cloud-identity.policies.readonly",
	drive.ScopeDrive,
}

// resolveScopes returns the scopes the configuration asks for. There is no
// default to fall back on: with domain-wide delegation the set requested is the
// measure of what the account may do, so leaving it unsaid would decide the
// blast radius by omission rather than by intent.
func resolveScopes(ctx context.Context, configured types.List) ([]string, diag.Diagnostics) {
	diagnostics := diag.Diagnostics{}

	if configured.IsNull() || configured.IsUnknown() {
		diagnostics.AddError(
			"Scopes not known",
			"`scopes` must be set to a known list of OAuth scopes.",
		)
		return nil, diagnostics
	}

	var scopes []string
	diagnostics.Append(configured.ElementsAs(ctx, &scopes, false)...)
	if diagnostics.HasError() {
		return nil, diagnostics
	}

	if len(scopes) == 0 {
		diagnostics.AddError(
			"No scopes requested",
			"`scopes` was set to an empty list. Name the scopes the configuration needs: there is no default.",
		)
		return nil, diagnostics
	}

	return scopes, diagnostics
}

var _ provider.Provider = &gwsProvider{}

type gwsProviderOauth2Model struct {
	ClientId     types.String `tfsdk:"client_id"`
	ClientSecret types.String `tfsdk:"client_secret"`
	RefreshToken types.String `tfsdk:"refresh_token"`
	TokenUrl     types.String `tfsdk:"token_url"`
}

type gwsProviderServiceAccountModel struct {
	Credentials types.String `tfsdk:"credentials"`
	Subject     types.String `tfsdk:"subject"`
	Scopes      types.List   `tfsdk:"scopes"`
}

type gwsProviderImpersonationModel struct {
	ServiceAccount types.String `tfsdk:"service_account"`
	Subject        types.String `tfsdk:"subject"`
	Scopes         types.List   `tfsdk:"scopes"`
}

type gwsProviderModel struct {
	Oauth2         *gwsProviderOauth2Model         `tfsdk:"oauth2"`
	ServiceAccount *gwsProviderServiceAccountModel `tfsdk:"service_account"`
	Impersonation  *gwsProviderImpersonationModel  `tfsdk:"impersonation"`
}

type gwsProviderData struct {
	directoryClient      *directory.Client
	groupsSettingsClient *groups_settings.Client
	gmailClient          *gmail.Client
	driveClient          *drive.Client
	policiesClient       *policies.Client
	fetchOption          fetch_config.Option
}

type gwsProvider struct {
	version string
}

func New(version string) func() provider.Provider {
	return func() provider.Provider {
		return &gwsProvider{
			version: version,
		}
	}
}

func (p *gwsProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "gws"
	resp.Version = p.version
}

func (p *gwsProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Terraform provider for Google Workspace.",
		Attributes: map[string]schema.Attribute{
			"oauth2": schema.SingleNestedAttribute{
				Optional:    true,
				Description: "OAuth2 credentials for authenticating as a specific user via a refresh token. When omitted, Application Default Credentials are used.",
				Attributes: map[string]schema.Attribute{
					"client_id": schema.StringAttribute{
						Required:    true,
						Description: "OAuth2 client ID.",
					},
					"client_secret": schema.StringAttribute{
						Required:    true,
						Sensitive:   true,
						Description: "OAuth2 client secret.",
					},
					"refresh_token": schema.StringAttribute{
						Required:    true,
						Sensitive:   true,
						Description: "Refresh token granted to the OAuth2 client for the target user.",
					},
					"token_url": schema.StringAttribute{
						Optional:    true,
						Description: "Token endpoint URL. Defaults to Google's endpoint.",
					},
				},
			},
			"service_account": schema.SingleNestedAttribute{
				Optional:    true,
				Description: "Service account credentials with Google Workspace domain-wide delegation; the service account impersonates `subject`. Required for Gmail send-as, which is only available to DWD service account clients. Mutually exclusive with `oauth2`.",
				Attributes: map[string]schema.Attribute{
					"credentials": schema.StringAttribute{
						Required:    true,
						Sensitive:   true,
						Description: "Service account key JSON.",
					},
					"subject": schema.StringAttribute{
						Required:    true,
						Description: "Email address of the user to impersonate (the mailbox to act on).",
					},
					"scopes": schema.ListAttribute{
						ElementType: types.StringType,
						Required:    true,
						Description: "OAuth scopes to request, named rather than defaulted, as for `impersonation`. Each must also be granted to the account in the Admin console, or the token request is refused.",
					},
				},
			},
			"impersonation": schema.SingleNestedAttribute{
				Optional:    true,
				Description: "Keyless Google Workspace domain-wide delegation. The provider's Application Default Credentials impersonate `service_account` (via IAM signJwt) to act as `subject` — no key is used. An access token in `GOOGLE_OAUTH_ACCESS_TOKEN`, the variable the google provider reads, is used in place of ADC when set. Whichever identity signs needs roles/iam.serviceAccountTokenCreator on the service account, and iamcredentials.googleapis.com must be enabled. Mutually exclusive with `oauth2` and `service_account`.",
				Attributes: map[string]schema.Attribute{
					"service_account": schema.StringAttribute{
						Required:    true,
						Description: "Email of the service account that has domain-wide delegation.",
					},
					"subject": schema.StringAttribute{
						Required:    true,
						Description: "Email address of the user to impersonate (the mailbox to act on).",
					},
					"scopes": schema.ListAttribute{
						ElementType: types.StringType,
						Required:    true,
						Description: "OAuth scopes to request. Domain-wide delegation authorises a service account for an exact set, so this is the measure of what the account is able to do, and it is named rather than defaulted: a configuration that says nothing would otherwise be granted everything any resource might want. Each scope here must also be granted to the account in the Admin console, or the token request is refused.",
					},
				},
			},
		},
	}
}

func (p *gwsProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var config gwsProviderModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}

	authModes := 0
	if config.Oauth2 != nil {
		authModes++
	}
	if config.ServiceAccount != nil {
		authModes++
	}
	if config.Impersonation != nil {
		authModes++
	}
	if authModes > 1 {
		resp.Diagnostics.AddError(
			"Conflicting authentication configuration",
			"At most one of `oauth2`, `service_account`, or `impersonation` may be set.",
		)
		return
	}

	// The token sources refresh with the context they are made with, long after Configure's own is
	// cancelled; they keep its values and drop its cancellation.
	credentialsCtx := context.WithoutCancel(ctx)

	var tokenSource token_source.TokenSource
	switch {
	case config.Oauth2 != nil:
		tokenUrl := config.Oauth2.TokenUrl.ValueString()
		if tokenUrl == "" {
			tokenUrl = googleTokenURL
		}
		cfg := &oauth2Config.Config{
			ClientID:     config.Oauth2.ClientId.ValueString(),
			ClientSecret: config.Oauth2.ClientSecret.ValueString(),
			Endpoint: endpoint.Endpoint{
				TokenURL:  tokenUrl,
				AuthStyle: endpoint.AuthStyleInParams,
			},
		}
		tokenSource = cfg.TokenSource(
			credentialsCtx,
			&token.Token{RefreshToken: config.Oauth2.RefreshToken.ValueString()},
		)
	case config.ServiceAccount != nil:
		scopes, scopeDiagnostics := resolveScopes(ctx, config.ServiceAccount.Scopes)
		resp.Diagnostics.Append(scopeDiagnostics...)
		if resp.Diagnostics.HasError() {
			return
		}

		var credentialsFile credentials_file.File
		if err := json.Unmarshal([]byte(config.ServiceAccount.Credentials.ValueString()), &credentialsFile); err != nil {
			resp.Diagnostics.AddError(
				"Invalid service account credentials",
				fmt.Sprintf("Could not parse the service account key JSON: %s", err),
			)
			return
		}
		ts, err := serviceAccountTokenSource.NewFromCredentialsFileWithSubject(
			credentialsCtx,
			googleTokenURL,
			&credentialsFile,
			scopes,
			config.ServiceAccount.Subject.ValueString(),
		)
		if err != nil {
			resp.Diagnostics.AddError(
				"An error occurred when building the service account token source.",
				fmt.Sprintf("Could not build service account token source: %s", apiErrorDetail(err)),
			)
			return
		}
		if utils.IsNil(ts) {
			resp.Diagnostics.AddError(
				"The service account token source is nil.",
				"",
			)
			return
		}
		tokenSource = token_source.NewReusable(nil, ts)
	case config.Impersonation != nil:
		scopes, scopeDiagnostics := resolveScopes(ctx, config.Impersonation.Scopes)
		resp.Diagnostics.Append(scopeDiagnostics...)
		if resp.Diagnostics.HasError() {
			return
		}

		signer, err := impersonationSigner(
			credentialsCtx,
			os.Getenv(accessTokenEnvironmentVariable),
			altshiftGcp.NewClient().FindDefaultCredentials,
		)
		if err != nil {
			resp.Diagnostics.AddError(
				"An error occurred when finding default credentials for impersonation.",
				fmt.Sprintf("Application Default Credentials not found: %s", apiErrorDetail(err)),
			)
			return
		}
		if utils.IsNil(signer) {
			resp.Diagnostics.AddError(
				"The default credentials token source is nil.",
				"",
			)
			return
		}
		ts, err := domainWideDelegationTokenSource.New(
			credentialsCtx,
			signer,
			config.Impersonation.ServiceAccount.ValueString(),
			config.Impersonation.Subject.ValueString(),
			scopes,
			googleTokenURL,
		)
		if err != nil {
			resp.Diagnostics.AddError(
				"An error occurred when building the impersonation token source.",
				fmt.Sprintf("Could not build impersonation token source: %s", apiErrorDetail(err)),
			)
			return
		}
		tokenSource = ts
	default:
		gcpClient := altshiftGcp.NewClient()
		ts, err := gcpClient.FindDefaultCredentials(
			credentialsCtx,
			[]string{
				"https://www.googleapis.com/auth/admin.directory.user",
				"https://www.googleapis.com/auth/admin.directory.group",
				"https://www.googleapis.com/auth/admin.directory.group.member",
				"https://www.googleapis.com/auth/apps.groups.settings",
				"https://www.googleapis.com/auth/gmail.settings.basic",
				drive.ScopeDrive,
			},
		)
		if err != nil {
			resp.Diagnostics.AddError(
				"An error occurred when finding default credentials.",
				fmt.Sprintf("Application Default Credentials not found: %s", apiErrorDetail(err)),
			)
			return
		}
		if utils.IsNil(ts) {
			resp.Diagnostics.AddError(
				"The default credentials token source is nil.",
				"",
			)
			return
		}
		tokenSource = ts
	}

	providerData := &gwsProviderData{
		directoryClient:      directory.NewClient(),
		groupsSettingsClient: groups_settings.NewClient(),
		gmailClient:          gmail.NewClient(),
		driveClient:          drive.NewClient(drive_config.WithSupportsAllDrives(true)),
		policiesClient:       policies.NewClient(),
		fetchOption: fetch_config.WithHttpClient(
			&http.Client{
				Transport: &altshiftOauth2Transport.Transport{Source: tokenSource},
			},
		),
	}

	resp.DataSourceData = providerData
	resp.ResourceData = providerData
}

func (p *gwsProvider) Resources(_ context.Context) []func() resource.Resource {
	return []func() resource.Resource{
		NewUserResource,
		NewGroupResource,
		NewGroupMemberResource,
		NewGroupSettingsResource,
		NewGmailSendAsResource,
		NewGmailFilterResource,
		NewGmailForwardingAddressResource,
		NewDrivePermissionResource,
	}
}

func (p *gwsProvider) DataSources(_ context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{
		NewUserDataSource,
		NewUsersDataSource,
		NewGroupDataSource,
		NewGroupsDataSource,
		NewGroupMemberDataSource,
		NewGroupMembersDataSource,
		NewGroupSettingsDataSource,
		NewGmailSendAsDataSource,
		NewGmailFilterDataSource,
		NewGmailForwardingAddressDataSource,
		NewDrivePermissionDataSource,
		NewPoliciesDataSource,
	}
}

func getProviderData(providerData any, resp interface{ AddError(string, string) }) *gwsProviderData {
	if providerData == nil {
		return nil
	}

	data, ok := providerData.(*gwsProviderData)
	if !ok {
		resp.AddError(
			"Unexpected provider data type",
			fmt.Sprintf("Expected *gwsProviderData, got %T", providerData),
		)
		return nil
	}

	return data
}

// retryConfig is what every call this provider makes is retried under.
//
// The Workspace APIs, and the Groups Settings API above all, answer 503 often
// enough that a single attempt is not a fair test of whether a thing worked. A
// read that fails is not a read that is wrong: Terraform refreshes before it
// plans, so a transient failure on a resource nobody is changing aborts an
// apply that was about to change something else entirely.
//
// Google's checker retries 429, every 5xx and a request that never got an
// answer, and also the 403 the Workspace APIs refuse a caller who asks too often
// with, which only its reason tells apart from a refusal for permission: many
// members applied at Terraform's parallelism meet it. What is set besides is
// patience: more than the default two attempts, and a ceiling so that a service
// which is genuinely down fails in good time rather than holding an apply open.
var retryConfig = retry_config.New(
	retry_config.WithCount(4),
	retry_config.WithBaseDelay(time.Second),
	retry_config.WithMaximumWaitTime(30*time.Second),
	retry_config.WithResponseChecker(google_api.RetryResponseChecker),
)

func fetchOptions(data *gwsProviderData) []fetch_config.Option {
	return []fetch_config.Option{data.fetchOption, fetch_config.WithRetryConfig(retryConfig)}
}
