package provider

import (
	"context"
	"errors"
	"net/url"
	"strings"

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
	api, ok := data.(*client.Client)
	if !ok {
		diagnostics.AddError("CentarisOne client is not configured", "Set issuer, client_id, and client_secret before managing this resource.")
		return nil
	}
	return api
}

func resourcePath(collection string, id types.String) string {
	return collection + "/" + url.PathEscape(id.ValueString())
}

func addAPIError(diagnostics *diag.Diagnostics, action string, err error) {
	diagnostics.AddError(action, err.Error())
}

var errIncompleteAnswer = errors.New("the answer of CentarisOne is not complete")

func addIncompleteAnswer(diagnostics *diag.Diagnostics, action string) {
	addAPIError(diagnostics, action, errIncompleteAnswer)
}

func addCreateError(diagnostics *diag.Diagnostics, action, importID string, err error) {
	detail := err.Error()
	if client.IsUnconfirmed(err) {
		detail += "\n\nCentarisOne may have created it. Look before you apply again. If it exists, import it with " + importID + "."
	}
	diagnostics.AddError(action, detail)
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
	importUnder(ctx, req, resp, "project_number", attribute, isSlug)
}

func importUnder(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse, parent, attribute string, valid func(string) bool) {
	number, name, _ := strings.Cut(req.ID, ":")
	if !resourceNumber.MatchString(number) || !valid(name) {
		resp.Diagnostics.AddError("Invalid CentarisOne import ID", "Expected "+parent+":"+attribute+".")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(parent), types.StringValue(number))...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(attribute), types.StringValue(name))...)
}
