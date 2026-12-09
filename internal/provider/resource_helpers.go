package provider

import (
	"context"
	"net/url"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/centarisone/terraform-provider-centarisone/internal/client"
)

type adminAPI interface {
	Do(context.Context, string, string, any, any) error
}

type resourceClient struct {
	api adminAPI
}

func (r *resourceClient) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if api := configuredClient(req.ProviderData, &resp.Diagnostics); api != nil {
		r.api = api
	}
}

func configuredClient(data any, diagnostics *diag.Diagnostics) *client.Client {
	if data == nil {
		return nil
	}
	api, ok := data.(*client.Client)
	if !ok {
		diagnostics.AddError("Invalid CentarisOne provider configuration", "The provider did not supply an API client.")
	}
	return api
}

func resourcePath(collection string, id types.String) string {
	return collection + "/" + url.PathEscape(id.ValueString())
}

func addAPIError(diagnostics *diag.Diagnostics, action string, err error) {
	diagnostics.AddError(action, err.Error())
}

func clientReady(api adminAPI, diagnostics *diag.Diagnostics) bool {
	if api != nil {
		return true
	}
	diagnostics.AddError("CentarisOne provider is unconfigured", "Configure provider authentication before managing resources.")
	return false
}
