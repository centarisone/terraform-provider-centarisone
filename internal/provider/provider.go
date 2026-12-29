package provider

import (
	"context"
	"os"

	"github.com/centarisone/centarisone-go"
	"github.com/centarisone/terraform-provider-centarisone/internal/client"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type centarisOneProvider struct {
	version string
}

type configuration struct {
	Issuer       types.String `tfsdk:"issuer"`
	ClientID     types.String `tfsdk:"client_id"`
	ClientSecret types.String `tfsdk:"client_secret"`
	APIKey       types.String `tfsdk:"api_key"`
	Endpoint     types.String `tfsdk:"endpoint"`
}

// providerClients holds both API clients. Existing resources read OIDC.
// An API key alone must not replace that value.
type providerClients struct {
	OIDC *client.Client
	SDK  *centarisone.Client
}

func New(version string) func() provider.Provider {
	return func() provider.Provider {
		return &centarisOneProvider{version: version}
	}
}

func (p *centarisOneProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "centarisone"
	resp.Version = p.version
}

func (p *centarisOneProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manage projects and identity configuration in a CentarisOne instance. api_key and endpoint reach the public API. Existing resources still use the OIDC service account.",
		Attributes: map[string]schema.Attribute{
			"issuer": schema.StringAttribute{
				Optional: true, Description: "CentarisOne issuer URL for /api/v1. Defaults to CENTARISONE_ISSUER.",
			},
			"client_id": schema.StringAttribute{
				Optional: true, Description: "Service account client ID. Defaults to CENTARISONE_CLIENT_ID.",
			},
			"client_secret": schema.StringAttribute{
				Optional: true, Sensitive: true, Description: "Service account credential. Defaults to CENTARISONE_CLIENT_SECRET. Use an ephemeral value when setting this in Terraform.",
			},
			"api_key": schema.StringAttribute{
				Optional: true, Sensitive: true, Description: "API key for the public API. Defaults to CENTARIS_API_KEY. Use an ephemeral value when setting this in Terraform.",
			},
			"endpoint": schema.StringAttribute{
				Optional: true, Description: "Public API base URL. Defaults to CENTARIS_ENDPOINT, then https://api.centarisone.com.",
			},
		},
	}
}

func (p *centarisOneProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var config configuration
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if config.Issuer.IsUnknown() || config.ClientID.IsUnknown() || config.ClientSecret.IsUnknown() || config.APIKey.IsUnknown() || config.Endpoint.IsUnknown() {
		resp.Diagnostics.AddError("Unknown CentarisOne configuration", "The issuer, client ID, client secret, API key, and endpoint must be available when the provider is configured.")
		return
	}

	issuer := configuredValue(config.Issuer, "CENTARISONE_ISSUER")
	id := configuredValue(config.ClientID, "CENTARISONE_CLIENT_ID")
	secret := configuredValue(config.ClientSecret, "CENTARISONE_CLIENT_SECRET")
	apiKey := configuredValue(config.APIKey, "CENTARIS_API_KEY")
	endpoint := configuredValue(config.Endpoint, "CENTARIS_ENDPOINT")
	if endpoint == "" {
		endpoint = centarisone.DefaultBaseURL
	}

	clients := &providerClients{}
	filled := 0
	for _, value := range []string{issuer, id, secret} {
		if value != "" {
			filled++
		}
	}
	switch filled {
	case 0:
	case 3:
		api, err := client.New(issuer, id, secret)
		if err != nil {
			resp.Diagnostics.AddError("Invalid CentarisOne configuration", err.Error())
			return
		}
		clients.OIDC = api
	default:
		resp.Diagnostics.AddError("Incomplete CentarisOne OIDC configuration", "Set issuer, client_id, and client_secret together, or omit all three.")
		return
	}
	if apiKey != "" {
		clients.SDK = centarisone.NewClient(apiKey, centarisone.WithBaseURL(endpoint))
	}
	if clients.OIDC == nil && clients.SDK == nil {
		resp.Diagnostics.AddError("Missing CentarisOne credentials", "Set the OIDC service account (issuer, client_id, and client_secret) or an API key.")
		return
	}
	resp.ResourceData = clients
	resp.DataSourceData = clients
}

func configuredValue(value types.String, environmentVariable string) string {
	if value.IsNull() {
		return os.Getenv(environmentVariable)
	}
	return value.ValueString()
}

func (p *centarisOneProvider) Resources(_ context.Context) []func() resource.Resource {
	return []func() resource.Resource{
		NewProjectResource,
		NewProjectDomainResource,
		NewOrganizationSubscriptionResource,
		NewOIDCApplicationResource,
		NewApplicationServiceAccountResource,
	}
}

func (p *centarisOneProvider) DataSources(_ context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{NewOrganizationDataSource}
}
