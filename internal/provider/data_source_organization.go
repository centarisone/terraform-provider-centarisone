package provider

import (
	"context"
	"net/http"
	"net/url"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type organizationDataSource struct{ api adminAPI }

type organizationDataModel struct {
	ID   types.String `tfsdk:"id"`
	Slug types.String `tfsdk:"slug"`
}

func NewOrganizationDataSource() datasource.DataSource { return &organizationDataSource{} }

func (d *organizationDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_organization"
}

func (d *organizationDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Finds an existing CentarisOne organization by exact slug.",
		Attributes: map[string]schema.Attribute{
			"id":   schema.StringAttribute{Computed: true},
			"slug": schema.StringAttribute{Required: true},
		},
	}
}

func (d *organizationDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if api := configuredClient(req.ProviderData, &resp.Diagnostics); api != nil {
		d.api = api
	}
}

func (d *organizationDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var config organizationDataModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() || !clientReady(d.api, &resp.Diagnostics) {
		return
	}
	slug := config.Slug.ValueString()
	query := url.Values{"q": {slug}}
	seen := make(map[string]bool)
	for {
		var page struct {
			Items  []organizationRecord `json:"items"`
			Cursor struct {
				Next string `json:"next"`
			} `json:"cursor"`
		}
		if err := d.api.Do(ctx, http.MethodGet, "/organizations?"+query.Encode(), nil, &page); err != nil {
			addAPIError(&resp.Diagnostics, "Find CentarisOne organization", err)
			return
		}
		for _, item := range page.Items {
			if item.Slug == slug {
				config.ID = types.StringValue(item.ID)
				resp.Diagnostics.Append(resp.State.Set(ctx, config)...)
				return
			}
		}
		next := page.Cursor.Next
		if next == "" {
			resp.Diagnostics.AddError("CentarisOne organization not found", "No visible organization has slug "+slug+".")
			return
		}
		if seen[next] {
			resp.Diagnostics.AddError("Invalid CentarisOne organization pagination", "The server repeated a search cursor.")
			return
		}
		seen[next] = true
		query.Set("cursor", next)
	}
}
