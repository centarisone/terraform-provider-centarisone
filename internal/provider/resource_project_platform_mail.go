package provider

import (
	"context"
	"math"
	"net/http"

	"github.com/centarisone/terraform-provider-centarisone/internal/client"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type mailLimit struct{}

func (mailLimit) Description(context.Context) string {
	return "Use 1 to 2147483647, or leave it out for no limit."
}

func (v mailLimit) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (v mailLimit) ValidateInt64(ctx context.Context, req validator.Int64Request, resp *validator.Int64Response) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if limit := req.ConfigValue.ValueInt64(); limit < 1 || limit > math.MaxInt32 {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid CentarisOne attribute", v.Description(ctx))
	}
}

type projectPlatformMailResource struct{ resourceClient }

type projectPlatformMailModel struct {
	ProjectNumber types.String `tfsdk:"project_number"`
	PlatformMail  types.Bool   `tfsdk:"platform_mail"`
	Limit         types.Int64  `tfsdk:"platform_mail_limit"`
}

func NewProjectPlatformMailResource() resource.Resource { return &projectPlatformMailResource{} }

func (r *projectPlatformMailResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_project_platform_mail"
}

func (r *projectPlatformMailResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Whether a project may send through the mail server of Platform. A project with a mail server of its own needs it too: mail to set a password, add an address, connect an account or change the second factor goes only this way. My Account can always send these mails, also without this setting. Every project has this setting: a create takes over the present one, and a destroy sets it back to false without a limit, as for a new project. Only an operator service account can manage it, and not for the built-in project.",
		Attributes: map[string]schema.Attribute{
			"project_number":      schema.StringAttribute{Validators: numberValidator, Required: true, PlanModifiers: replaceOnChange, Description: "The 16-digit number of the project."},
			"platform_mail":       schema.BoolAttribute{Required: true, Description: "Whether mail of the project may go through Platform."},
			"platform_mail_limit": schema.Int64Attribute{Validators: []validator.Int64{mailLimit{}}, Optional: true, Description: "Most mails through Platform in a calendar month in UTC. Leave it out for no limit."},
		},
	}
}

func (r *projectPlatformMailResource) save(ctx context.Context, model projectPlatformMailModel) error {
	input := struct {
		PlatformMail bool   `json:"platform_mail"`
		Limit        *int64 `json:"platform_mail_limit"`
	}{model.PlatformMail.ValueBool(), model.Limit.ValueInt64Pointer()}
	return r.api.Do(ctx, http.MethodPut, resourcePath("/projects", model.ProjectNumber)+"/platform-mail", input, &mailSettingsRecord{})
}

func (r *projectPlatformMailResource) apply(ctx context.Context, wanted tfsdk.Plan, state *tfsdk.State, diags *diag.Diagnostics) {
	var plan projectPlatformMailModel
	diags.Append(wanted.Get(ctx, &plan)...)
	if diags.HasError() || !clientReady(r.api, diags) {
		return
	}
	if err := r.save(ctx, plan); err != nil {
		addAPIError(diags, "Set CentarisOne mail through Platform", err)
		return
	}
	diags.Append(state.Set(ctx, plan)...)
}

func (r *projectPlatformMailResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	r.apply(ctx, req.Plan, &resp.State, &resp.Diagnostics)
}

func (r *projectPlatformMailResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state projectPlatformMailModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || !clientReady(r.api, &resp.Diagnostics) {
		return
	}
	settings, err := mailSettings(ctx, r.api, state.ProjectNumber)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, "Read CentarisOne mail through Platform", err)
		return
	}
	state.PlatformMail, state.Limit = types.BoolPointerValue(settings.PlatformMail), types.Int64PointerValue(settings.PlatformMailLimit)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *projectPlatformMailResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	r.apply(ctx, req.Plan, &resp.State, &resp.Diagnostics)
}

func (r *projectPlatformMailResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state projectPlatformMailModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || !clientReady(r.api, &resp.Diagnostics) {
		return
	}
	off := projectPlatformMailModel{ProjectNumber: state.ProjectNumber, PlatformMail: types.BoolValue(false), Limit: types.Int64Null()}
	if err := r.save(ctx, off); err != nil && !client.IsNotFound(err) {
		addAPIError(&resp.Diagnostics, "Turn off CentarisOne mail through Platform", err)
	}
}

func (r *projectPlatformMailResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importProjectNumber(ctx, req, resp)
}
