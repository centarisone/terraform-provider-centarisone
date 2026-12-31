package provider

import (
	"context"
	"net/http"

	"github.com/centarisone/terraform-provider-centarisone/internal/client"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type oidcApplicationResource struct{ resourceClient }

type oidcApplicationModel struct {
	ClientID               types.String `tfsdk:"client_id"`
	ProjectNumber          types.String `tfsdk:"project_number"`
	Slug                   types.String `tfsdk:"slug"`
	Name                   types.String `tfsdk:"name"`
	ClientType             types.String `tfsdk:"client_type"`
	Status                 types.String `tfsdk:"status"`
	RedirectURIs           types.List   `tfsdk:"redirect_uris"`
	PostLogoutRedirectURIs types.List   `tfsdk:"post_logout_redirect_uris"`
	LogoutURI              types.String `tfsdk:"backchannel_logout_uri"`
	LogoutNeedsSession     types.Bool   `tfsdk:"backchannel_logout_session_required"`
	IdentityProviders      types.Set    `tfsdk:"identity_providers"`
	EmailSenderName        types.String `tfsdk:"email_sender_name"`
	EmailSenderAddress     types.String `tfsdk:"email_sender_address"`
	ClientSecret           types.String `tfsdk:"client_secret_wo"`
	ClientSecretVersion    types.Int64  `tfsdk:"client_secret_version"`
}

type oidcApplicationRecord struct {
	ClientID               string   `json:"client_id"`
	ProjectNumber          string   `json:"project_number"`
	Slug                   string   `json:"slug"`
	Name                   string   `json:"name"`
	Protocol               string   `json:"protocol"`
	ClientType             string   `json:"client_type"`
	Status                 string   `json:"status"`
	RedirectURIs           []string `json:"redirect_uris"`
	PostLogoutRedirectURIs []string `json:"post_logout_redirect_uris"`
	LogoutURI              *string  `json:"backchannel_logout_uri"`
	LogoutNeedsSession     bool     `json:"backchannel_logout_session_required"`
	IdentityProviders      []string `json:"identity_providers"`
	EmailSenderName        *string  `json:"email_sender_name"`
	EmailSenderAddress     *string  `json:"email_sender_address"`
}

func (m oidcApplicationModel) collection() string {
	return resourcePath("/projects", m.ProjectNumber) + "/applications"
}

func (m oidcApplicationModel) endpoint() string { return resourcePath(m.collection(), m.Slug) }

func NewOIDCApplicationResource() resource.Resource { return &oidcApplicationResource{} }

func (r *oidcApplicationResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_oidc_application"
}

func (r *oidcApplicationResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	useState := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	emptyList := listdefault.StaticValue(types.ListValueMust(types.StringType, nil))
	emptySet := setdefault.StaticValue(types.SetValueMust(types.StringType, nil))
	resp.Schema = schema.Schema{
		Description: "An OIDC application in a CentarisOne project.",
		Attributes: map[string]schema.Attribute{
			"client_id":                           schema.StringAttribute{Computed: true, PlanModifiers: useState},
			"project_number":                      schema.StringAttribute{Validators: numberValidator, Required: true, PlanModifiers: replaceOnChange},
			"slug":                                schema.StringAttribute{Validators: slugValidator, Description: "Unique across all projects and never reused, also after the application is deleted.", Required: true, PlanModifiers: replaceOnChange},
			"name":                                schema.StringAttribute{Validators: nameValidator, Required: true},
			"client_type":                         schema.StringAttribute{Validators: oneOf("public", "confidential"), Required: true, PlanModifiers: replaceOnChange, Description: "public or confidential."},
			"status":                              schema.StringAttribute{Validators: oneOf("active", "inactive"), Optional: true, Computed: true, Default: stringdefault.StaticString("active")},
			"redirect_uris":                       schema.ListAttribute{Optional: true, Computed: true, ElementType: types.StringType, Default: emptyList},
			"post_logout_redirect_uris":           schema.ListAttribute{Optional: true, Computed: true, ElementType: types.StringType, Default: emptyList},
			"backchannel_logout_uri":              schema.StringAttribute{Optional: true, Description: "HTTPS address of the application's server that CentarisOne calls when a session ends. Leave it out for none."},
			"backchannel_logout_session_required": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(false), Description: "Whether the application needs the session ID in the logout token."},
			"identity_providers":                  schema.SetAttribute{Description: "Slugs of the sign-in providers the application offers.", Optional: true, Computed: true, ElementType: types.StringType, Default: emptySet},
			"email_sender_name":                   schema.StringAttribute{Validators: senderNameValidator, Optional: true, Description: "Name that people see in the sign-in mail of this application. At the server of an organization, it counts only together with an email_sender_address on the domain of that server. Leave it out for the name of the mail server that sends."},
			"email_sender_address":                schema.StringAttribute{Validators: senderAddressValidator, Optional: true, Description: "Address of the sign-in mail of this application, on a domain that the CentarisOne server allows. It counts only on the domain of the mail server that sends. Leave it out for the address of that server."},
			"client_secret_wo":                    schema.StringAttribute{Optional: true, Sensitive: true, WriteOnly: true, Description: "Caller-supplied secret for confidential clients. Required on create or rotation."},
			"client_secret_version":               schema.Int64Attribute{Optional: true, Description: "Positive revision of the write-only client secret. Increment to rotate its value."},
		},
	}
}

// ModifyPlan stops a replacement that would delete the application and then fail on its used slug.
func (r *oidcApplicationResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var plan, state oidcApplicationModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	replaced := !plan.ProjectNumber.Equal(state.ProjectNumber) || !plan.ClientType.Equal(state.ClientType)
	if replaced && plan.Slug.Equal(state.Slug) {
		resp.Diagnostics.AddAttributeError(path.Root("slug"), "Replace CentarisOne OIDC application",
			"Another project or client_type needs a new application, and a slug is never free again. Choose another slug.")
	}
}

func (record oidcApplicationRecord) populate(ctx context.Context, target *oidcApplicationModel, diags *diag.Diagnostics) {
	if record.Protocol != "oidc" {
		diags.AddError("CentarisOne application is not OIDC", "Only OIDC applications can be managed by this resource.")
		return
	}
	target.ClientID = types.StringValue(record.ClientID)
	target.ProjectNumber = types.StringValue(record.ProjectNumber)
	target.Slug = types.StringValue(record.Slug)
	target.Name = types.StringValue(record.Name)
	target.ClientType = types.StringValue(record.ClientType)
	target.Status = types.StringValue(record.Status)
	target.LogoutURI = types.StringPointerValue(record.LogoutURI)
	target.LogoutNeedsSession = types.BoolValue(record.LogoutNeedsSession)
	target.EmailSenderName = types.StringPointerValue(record.EmailSenderName)
	target.EmailSenderAddress = types.StringPointerValue(record.EmailSenderAddress)
	target.ClientSecret = types.StringNull()
	var conversion diag.Diagnostics
	target.RedirectURIs, conversion = types.ListValueFrom(ctx, types.StringType, nonNilStrings(record.RedirectURIs))
	diags.Append(conversion...)
	target.PostLogoutRedirectURIs, conversion = types.ListValueFrom(ctx, types.StringType, nonNilStrings(record.PostLogoutRedirectURIs))
	diags.Append(conversion...)
	target.IdentityProviders, conversion = types.SetValueFrom(ctx, types.StringType, nonNilStrings(record.IdentityProviders))
	diags.Append(conversion...)
}

func nonNilStrings(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

func applicationSecret(ctx context.Context, config tfsdk.Config, model oidcApplicationModel, rotate bool, diags *diag.Diagnostics) types.String {
	var secret types.String
	diags.Append(config.GetAttribute(ctx, path.Root("client_secret_wo"), &secret)...)
	if diags.HasError() {
		return secret
	}
	if model.ClientType.ValueString() != "confidential" {
		if !secret.IsNull() || !model.ClientSecretVersion.IsNull() {
			diags.AddError("Unexpected CentarisOne client secret", "Only a confidential application accepts a client secret and version.")
		}
	} else if rotate && (secret.IsNull() || secret.IsUnknown() || model.ClientSecretVersion.ValueInt64() < 1) {
		diags.AddError("Missing CentarisOne client secret", "Set client_secret_wo and a positive client_secret_version for a confidential application.")
	}
	return secret
}

func applicationSettings(ctx context.Context, model oidcApplicationModel, diags *diag.Diagnostics) map[string]any {
	var redirects, logout, providers []string
	diags.Append(model.RedirectURIs.ElementsAs(ctx, &redirects, false)...)
	diags.Append(model.PostLogoutRedirectURIs.ElementsAs(ctx, &logout, false)...)
	diags.Append(model.IdentityProviders.ElementsAs(ctx, &providers, false)...)
	return map[string]any{
		"name":                                model.Name.ValueString(),
		"status":                              model.Status.ValueString(),
		"redirect_uris":                       nonNilStrings(redirects),
		"post_logout_redirect_uris":           nonNilStrings(logout),
		"backchannel_logout_uri":              model.LogoutURI.ValueStringPointer(),
		"backchannel_logout_session_required": model.LogoutNeedsSession.ValueBool(),
		"identity_providers":                  nonNilStrings(providers),
		"email_sender_name":                   model.EmailSenderName.ValueStringPointer(),
		"email_sender_address":                model.EmailSenderAddress.ValueStringPointer(),
	}
}

func (r *oidcApplicationResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan oidcApplicationModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || !clientReady(r.api, &resp.Diagnostics) {
		return
	}
	secret := applicationSecret(ctx, req.Config, plan, true, &resp.Diagnostics)
	input := applicationSettings(ctx, plan, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	input["slug"] = plan.Slug.ValueString()
	input["protocol"] = "oidc"
	input["client_type"] = plan.ClientType.ValueString()
	if !secret.IsNull() {
		input["client_secret"] = secret.ValueString()
	}

	var record oidcApplicationRecord
	if err := r.api.Do(ctx, http.MethodPost, plan.collection(), input, &record); err != nil {
		addCreateError(&resp.Diagnostics, "Create CentarisOne OIDC application", plan.ProjectNumber.ValueString()+":"+plan.Slug.ValueString(), err)
		return
	}
	record.populate(ctx, &plan, &resp.Diagnostics)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
	}
}

func (r *oidcApplicationResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state oidcApplicationModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || !clientReady(r.api, &resp.Diagnostics) {
		return
	}
	var record oidcApplicationRecord
	err := r.api.Do(ctx, http.MethodGet, state.endpoint(), nil, &record)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, "Read CentarisOne OIDC application", err)
		return
	}
	record.populate(ctx, &state, &resp.Diagnostics)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
	}
}

func (r *oidcApplicationResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, prior oidcApplicationModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() || !clientReady(r.api, &resp.Diagnostics) {
		return
	}
	rotate := !plan.ClientSecretVersion.Equal(prior.ClientSecretVersion)
	secret := applicationSecret(ctx, req.Config, plan, rotate, &resp.Diagnostics)
	if rotate && !prior.ClientSecretVersion.IsNull() && plan.ClientSecretVersion.ValueInt64() <= prior.ClientSecretVersion.ValueInt64() {
		resp.Diagnostics.AddError("Invalid CentarisOne secret version", "Increment client_secret_version to rotate the secret.")
	}
	if resp.Diagnostics.HasError() {
		return
	}

	endpoint := plan.endpoint()
	changed := !plan.Name.Equal(prior.Name) || !plan.Status.Equal(prior.Status) ||
		!plan.RedirectURIs.Equal(prior.RedirectURIs) || !plan.PostLogoutRedirectURIs.Equal(prior.PostLogoutRedirectURIs) ||
		!plan.LogoutURI.Equal(prior.LogoutURI) || !plan.LogoutNeedsSession.Equal(prior.LogoutNeedsSession) ||
		!plan.IdentityProviders.Equal(prior.IdentityProviders) ||
		!plan.EmailSenderName.Equal(prior.EmailSenderName) || !plan.EmailSenderAddress.Equal(prior.EmailSenderAddress)
	if changed {
		input := applicationSettings(ctx, plan, &resp.Diagnostics)
		if resp.Diagnostics.HasError() {
			return
		}
		var record oidcApplicationRecord
		if err := r.api.Do(ctx, http.MethodPatch, endpoint, input, &record); err != nil {
			addAPIError(&resp.Diagnostics, "Update CentarisOne OIDC application", err)
			return
		}
		record.populate(ctx, &plan, &resp.Diagnostics)
		if resp.Diagnostics.HasError() {
			return
		}
	}
	if rotate {
		input := map[string]string{"client_secret": secret.ValueString()}
		if err := r.api.Do(ctx, http.MethodPost, endpoint+"/rotate-secret", input, nil); err != nil {
			plan.ClientSecretVersion = prior.ClientSecretVersion
			resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
			detail := err.Error()
			if client.IsUnconfirmed(err) {
				detail += "\n\nCentarisOne may already use the new secret. Apply again to set it for certain."
			}
			resp.Diagnostics.AddError("Rotate CentarisOne OIDC client secret", detail)
			return
		}
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *oidcApplicationResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state oidcApplicationModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || !clientReady(r.api, &resp.Diagnostics) {
		return
	}
	if err := r.api.Do(ctx, http.MethodDelete, state.endpoint(), nil, nil); err != nil && !client.IsNotFound(err) {
		addAPIError(&resp.Diagnostics, "Delete CentarisOne OIDC application", err)
	}
}

func (r *oidcApplicationResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importInProject(ctx, req, resp, "slug")
}
