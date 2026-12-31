package provider

import (
	"context"
	"os"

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
		Description: "Manage projects and identity configuration in a CentarisOne instance.",
		Attributes: map[string]schema.Attribute{
			"issuer": schema.StringAttribute{
				Optional: true, Description: "CentarisOne issuer URL. Defaults to CENTARISONE_ISSUER.",
			},
			"client_id": schema.StringAttribute{
				Optional: true, Description: "Service account client ID. Defaults to CENTARISONE_CLIENT_ID.",
			},
			"client_secret": schema.StringAttribute{
				Optional: true, Sensitive: true, Description: "Service account credential. Defaults to CENTARISONE_CLIENT_SECRET. Use an ephemeral value when setting this in Terraform.",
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

	if config.Issuer.IsUnknown() || config.ClientID.IsUnknown() || config.ClientSecret.IsUnknown() {
		resp.Diagnostics.AddError("Unknown CentarisOne configuration", "The issuer, client ID, and client secret must be available when the provider is configured.")
		return
	}

	issuer := configuredValue(config.Issuer, "CENTARISONE_ISSUER")
	id := configuredValue(config.ClientID, "CENTARISONE_CLIENT_ID")
	secret := configuredValue(config.ClientSecret, "CENTARISONE_CLIENT_SECRET")
	if issuer == "" || id == "" || secret == "" {
		resp.Diagnostics.AddError("Missing CentarisOne credentials", "Set issuer, client_id, and client_secret of a service account.")
		return
	}

	api, err := client.New(issuer, id, secret)
	if err != nil {
		resp.Diagnostics.AddError("Invalid CentarisOne configuration", err.Error())
		return
	}
	resp.ResourceData = api
	resp.DataSourceData = api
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
		NewProjectIdentityProviderResource,
		NewProjectMailServerResource,
		NewProjectPlatformMailResource,
		NewPermissionResource,
		NewRoleResource,
		NewPolicyResource,
		NewGroupResource,
		NewOrganizationSubscriptionResource,
		NewOIDCApplicationResource,
		NewApplicationServiceAccountResource,
	}
}

func (p *centarisOneProvider) DataSources(_ context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{NewOrganizationDataSource}
}
