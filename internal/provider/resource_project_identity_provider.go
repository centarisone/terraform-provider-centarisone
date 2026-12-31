package provider

import (
	"context"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/centarisone/terraform-provider-centarisone/internal/client"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var credentialValidator = []validator.String{stringCheck{
	description: "Use 1 to 500 characters, with no leading or trailing whitespace and no invisible characters.",
	valid: func(value string) bool {
		return value != "" && value == strings.TrimSpace(value) && utf8.RuneCountInString(value) <= 500 && !strings.ContainsFunc(value, isInvisible)
	},
}}

func isInvisible(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }

type projectIdentityProviderResource struct{ resourceClient }

type projectIdentityProviderModel struct {
	ProjectNumber       types.String `tfsdk:"project_number"`
	IdentityProvider    types.String `tfsdk:"identity_provider"`
	ClientID            types.String `tfsdk:"client_id"`
	ClientSecret        types.String `tfsdk:"client_secret_wo"`
	ClientSecretVersion types.Int64  `tfsdk:"client_secret_version"`
}

type projectIdentityProviderRecord struct {
	ClientID string `json:"client_id"`
}

type projectIdentityProviderInput struct {
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret,omitempty"`
}

func NewProjectIdentityProviderResource() resource.Resource {
	return &projectIdentityProviderResource{}
}

func (r *projectIdentityProviderResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_project_identity_provider"
}

func (r *projectIdentityProviderResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "The own client of a project at an identity provider, such as Google. Without one the project uses the client of the server. Only an operator service account can manage it, and the built-in project has none.",
		Attributes: map[string]schema.Attribute{
			"project_number":        schema.StringAttribute{Validators: numberValidator, Required: true, PlanModifiers: replaceOnChange, Description: "The 16-digit number of the project."},
			"identity_provider":     schema.StringAttribute{Validators: slugValidator, Required: true, PlanModifiers: replaceOnChange, Description: "Slug of an identity provider with the brand google."},
			"client_id":             schema.StringAttribute{Validators: credentialValidator, Required: true, Description: "Client ID that the identity provider gave. Another one needs its secret and a higher client_secret_version."},
			"client_secret_wo":      schema.StringAttribute{Validators: credentialValidator, Required: true, Sensitive: true, WriteOnly: true, Description: "Client secret that the identity provider gave. It is not kept in the plan or the state."},
			"client_secret_version": schema.Int64Attribute{Required: true, Description: "Positive revision of the write-only client secret. Increment it to send the secret again."},
		},
	}
}

// ModifyPlan refuses a new client ID without its secret, which CentarisOne would refuse during the apply.
func (r *projectIdentityProviderResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	var plan projectIdentityProviderModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || plan.ClientSecretVersion.IsUnknown() {
		return
	}
	refuse := func(detail string) {
		resp.Diagnostics.AddAttributeError(path.Root("client_secret_version"), "Invalid CentarisOne secret version", detail)
	}
	version := plan.ClientSecretVersion.ValueInt64()
	if version < 1 {
		refuse("Use a positive client_secret_version.")
		return
	}
	if req.State.Raw.IsNull() {
		return
	}
	var state projectIdentityProviderModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	replaced := !plan.ProjectNumber.Equal(state.ProjectNumber) || !plan.IdentityProvider.Equal(state.IdentityProvider)
	if resp.Diagnostics.HasError() || replaced {
		return
	}
	otherClient := !plan.ClientID.IsUnknown() && !plan.ClientID.Equal(state.ClientID)
	switch {
	case version < state.ClientSecretVersion.ValueInt64():
		refuse("Increment client_secret_version to send the secret again.")
	case otherClient && plan.ClientSecretVersion.Equal(state.ClientSecretVersion):
		refuse("Another client_id needs its secret. Set client_secret_wo to that secret and increment client_secret_version. If you did not change client_id, somebody changed it outside Terraform.")
	}
}

func (m projectIdentityProviderModel) endpoint() string {
	return resourcePath(resourcePath("/projects", m.ProjectNumber)+"/identity-providers", m.IdentityProvider)
}

func (m projectIdentityProviderModel) importHint() string {
	return "import it with " + m.ProjectNumber.ValueString() + ":" + m.IdentityProvider.ValueString() + "."
}

func (r *projectIdentityProviderResource) save(ctx context.Context, model *projectIdentityProviderModel, secret types.String) error {
	model.ClientSecret = types.StringNull()
	input := projectIdentityProviderInput{model.ClientID.ValueString(), secret.ValueString()}
	return r.api.Do(ctx, http.MethodPut, model.endpoint(), input, &projectIdentityProviderRecord{})
}

func configuredSecret(ctx context.Context, config tfsdk.Config, diags *diag.Diagnostics) types.String {
	var secret types.String
	diags.Append(config.GetAttribute(ctx, path.Root("client_secret_wo"), &secret)...)
	if !diags.HasError() && secret.ValueString() == "" {
		diags.AddAttributeError(path.Root("client_secret_wo"), "Missing CentarisOne client secret", "Set client_secret_wo to the secret of client_id.")
	}
	return secret
}

func (r *projectIdentityProviderResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	const action = "Set CentarisOne client of a project"
	var plan projectIdentityProviderModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || !clientReady(r.api, &resp.Diagnostics) {
		return
	}
	secret := configuredSecret(ctx, req.Config, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	// The PUT below would replace a client that somebody else set.
	err := r.api.Do(ctx, http.MethodGet, plan.endpoint(), nil, &projectIdentityProviderRecord{})
	if err == nil {
		resp.Diagnostics.AddError(action, "The project already has a client at this identity provider. To manage it here, "+plan.importHint())
		return
	}
	if !client.IsNotFound(err) {
		addAPIError(&resp.Diagnostics, action, err)
		return
	}
	if err := r.save(ctx, &plan, secret); err != nil {
		detail := err.Error()
		if client.IsUnconfirmed(err) {
			detail += "\n\nCentarisOne may have saved it. If it exists, " + plan.importHint()
		}
		resp.Diagnostics.AddError(action, detail)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *projectIdentityProviderResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state projectIdentityProviderModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || !clientReady(r.api, &resp.Diagnostics) {
		return
	}
	var record projectIdentityProviderRecord
	err := r.api.Do(ctx, http.MethodGet, state.endpoint(), nil, &record)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, "Read CentarisOne client of a project", err)
		return
	}
	if record.ClientID == "" {
		resp.Diagnostics.AddError("Read CentarisOne client of a project", "The answer has no client_id.")
		return
	}
	state.ClientID = types.StringValue(record.ClientID)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *projectIdentityProviderResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state projectIdentityProviderModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || !clientReady(r.api, &resp.Diagnostics) {
		return
	}
	secret := types.StringNull()
	if !plan.ClientSecretVersion.Equal(state.ClientSecretVersion) {
		secret = configuredSecret(ctx, req.Config, &resp.Diagnostics)
		if resp.Diagnostics.HasError() {
			return
		}
	}
	if err := r.save(ctx, &plan, secret); err != nil {
		detail := err.Error()
		if client.IsUnconfirmed(err) {
			detail += "\n\nCentarisOne may already use the new client. Apply again to set it for certain."
		}
		resp.Diagnostics.AddError("Update CentarisOne client of a project", detail)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *projectIdentityProviderResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state projectIdentityProviderModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || !clientReady(r.api, &resp.Diagnostics) {
		return
	}
	if err := r.api.Do(ctx, http.MethodDelete, state.endpoint(), nil, nil); err != nil && !client.IsNotFound(err) {
		addAPIError(&resp.Diagnostics, "Remove CentarisOne client of a project", err)
	}
}

func (r *projectIdentityProviderResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importInProject(ctx, req, resp, "identity_provider")
}
