package provider

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type organizationDataSource struct{ api adminAPI }

type organizationDataModel struct {
	OrganizationNumber types.String `tfsdk:"organization_number"`
	HomeProjectNumber  types.String `tfsdk:"home_project_number"`
	Slug               types.String `tfsdk:"slug"`
}

func NewOrganizationDataSource() datasource.DataSource { return &organizationDataSource{} }

func (d *organizationDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_organization"
}

func (d *organizationDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Finds an existing CentarisOne organization by exact slug.",
		Attributes: map[string]schema.Attribute{
			"organization_number": schema.StringAttribute{Computed: true},
			"home_project_number": schema.StringAttribute{
				Validators: numberValidator, Optional: true, Computed: true,
				Description: "The project that the organization belongs to. A slug is unique only within it, so set this when two projects use the same slug.",
			},
			"slug": schema.StringAttribute{Validators: slugValidator, Required: true},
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
	slug, home := config.Slug.ValueString(), config.HomeProjectNumber.ValueString()
	found, err := d.find(ctx, slug, home)
	switch {
	case err != nil:
		addAPIError(&resp.Diagnostics, "Find CentarisOne organization", err)
	case len(found) == 0:
		resp.Diagnostics.AddError("CentarisOne organization not found", "No visible organization has slug "+slug+".")
	case len(found) > 1:
		resp.Diagnostics.AddAttributeError(path.Root("home_project_number"), "More than one CentarisOne organization found",
			"Organizations of several projects have slug "+slug+". Set home_project_number.")
	default:
		config.OrganizationNumber = types.StringValue(found[0].OrganizationNumber)
		config.HomeProjectNumber = types.StringValue(found[0].HomeProjectNumber)
		resp.Diagnostics.Append(resp.State.Set(ctx, config)...)
	}
}

func (d *organizationDataSource) find(ctx context.Context, slug, home string) ([]organizationRecord, error) {
	query := url.Values{"page_size": {"100"}}
	if len(slug) > 1 { // CentarisOne refuses a shorter search.
		query.Set("q", slug)
	}
	var found []organizationRecord
	seen := map[string]bool{"": true}
	for {
		var page struct {
			Items         []organizationRecord `json:"items"`
			NextPageToken string               `json:"next_page_token"`
		}
		if err := d.api.Do(ctx, http.MethodGet, "/organizations?"+query.Encode(), nil, &page); err != nil {
			return nil, err
		}
		for _, item := range page.Items {
			if item.Slug == slug && (home == "" || item.HomeProjectNumber == home) {
				found = append(found, item)
			}
		}
		if page.NextPageToken == "" {
			return found, nil
		}
		if seen[page.NextPageToken] {
			return nil, errors.New("the server repeated a page token")
		}
		seen[page.NextPageToken] = true
		query.Set("page_token", page.NextPageToken)
	}
}
