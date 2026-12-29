package provider

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"github.com/centarisone/centarisone-go"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/centarisone/terraform-provider-centarisone/internal/client"
)

var replaceOnChange = []planmodifier.String{stringplanmodifier.RequiresReplace()}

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
	clients, ok := data.(*providerClients)
	if !ok || clients.OIDC == nil {
		diagnostics.AddError("CentarisOne OIDC client is not configured", "Set issuer, client_id, and client_secret before managing this resource. An API key does not authenticate /api/v1.")
		return nil
	}
	return clients.OIDC
}

func addSDKError(diagnostics *diag.Diagnostics, summary string, err error) {
	var apiErr *centarisone.Error
	if !errors.As(err, &apiErr) {
		diagnostics.AddError(summary, err.Error())
		return
	}
	detail := apiErr.Message
	if detail == "" {
		detail = apiErr.Error()
	}
	if apiErr.RequestID != "" && !strings.Contains(detail, apiErr.RequestID) {
		detail += " (request_id=" + apiErr.RequestID + ")"
	}
	param := ""
	if apiErr.Param != nil {
		param = *apiErr.Param
	}
	if param == "api_key" || param == "endpoint" {
		diagnostics.AddAttributeError(path.Root(param), summary, detail)
		return
	}
	diagnostics.AddError(summary, detail)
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

func importProjectNumber(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !resourceNumber.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid CentarisOne import ID", "Expected the 16-digit project number.")
		return
	}
	resource.ImportStatePassthroughID(ctx, path.Root("project_number"), req, resp)
}

func importInProject(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse, attribute string) {
	project, name, _ := strings.Cut(req.ID, ":")
	if !resourceNumber.MatchString(project) || !isSlug(name) {
		resp.Diagnostics.AddError("Invalid CentarisOne import ID", "Expected project_number:"+attribute+".")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("project_number"), types.StringValue(project))...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(attribute), types.StringValue(name))...)
}
