package provider

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/centarisone/terraform-provider-centarisone/internal/client"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

const tooOldForProjects = "This CentarisOne does not know email_password_enabled, so it is too old for this version of the provider. Update CentarisOne first."

func projectError(err error) error {
	if strings.Contains(err.Error(), "unknown field `email_password_enabled`") {
		return fmt.Errorf("%w\n\n%s", err, tooOldForProjects)
	}
	return err
}

type projectResource struct{ resourceClient }

type projectModel struct {
	ProjectNumber types.String `tfsdk:"project_number"`
	Slug          types.String `tfsdk:"slug"`
	Name          types.String `tfsdk:"name"`
	Status        types.String `tfsdk:"status"`
	EmailPassword types.Bool   `tfsdk:"email_password_enabled"`
}

type projectRecord struct {
	ProjectNumber string `json:"project_number"`
	Slug          string `json:"slug"`
	Name          string `json:"name"`
	Status        string `json:"status"`
	EmailPassword *bool  `json:"email_password_enabled"`
}

func NewProjectResource() resource.Resource { return &projectResource{} }

func (r *projectResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_project"
}

func (r *projectResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "A CentarisOne project managed by a platform operator.",
		Attributes: map[string]schema.Attribute{
			"project_number":         schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}, Description: "The 16-digit number that CentarisOne gives the project."},
			"slug":                   schema.StringAttribute{Validators: slugValidator, Required: true, Description: "Unique and never reused, also after the project is deleted.", PlanModifiers: replaceOnChange},
			"name":                   schema.StringAttribute{Validators: nameValidator, Required: true},
			"status":                 schema.StringAttribute{Validators: oneOf("active", "inactive"), Optional: true, Computed: true, Default: stringdefault.StaticString("active")},
			"email_password_enabled": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(true), Description: "Whether email sign-in offers a password in this project. It offers one only when the email provider and the project both allow it. With false, a code or link still signs in, and a password that exists stays and works in other projects. With false, a project without a mail server that can send a code offers no email sign-in at all. The built-in project always has true."},
		},
	}
}

func (p projectRecord) model() projectModel {
	return projectModel{types.StringValue(p.ProjectNumber), types.StringValue(p.Slug), types.StringValue(p.Name), types.StringValue(p.Status), types.BoolPointerValue(p.EmailPassword)}
}

func (r *projectResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan projectModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || !clientReady(r.api, &resp.Diagnostics) {
		return
	}
	input := map[string]any{"slug": plan.Slug.ValueString(), "name": plan.Name.ValueString(), "status": plan.Status.ValueString(), "email_password_enabled": plan.EmailPassword.ValueBool()}
	var record projectRecord
	if err := r.api.Do(ctx, http.MethodPost, "/projects", input, &record); err != nil {
		addCreateError(&resp.Diagnostics, "Create CentarisOne project", "its project number", projectError(err))
		return
	}
	if record.ProjectNumber == "" {
		resp.Diagnostics.AddError("Create CentarisOne project", errIncompleteAnswer.Error()+"\n\nCentarisOne may have created it. If it exists, import it with its project number.")
		return
	}
	if record.EmailPassword == nil {
		// An error here would taint the project, and its slug is never free again.
		resp.Diagnostics.AddWarning("Create CentarisOne project", "The project was made, but CentarisOne did not confirm email_password_enabled. "+tooOldForProjects)
		plan.ProjectNumber = types.StringValue(record.ProjectNumber)
		resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, record.model())...)
}

func (r *projectResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state projectModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || !clientReady(r.api, &resp.Diagnostics) {
		return
	}
	var record projectRecord
	err := r.api.Do(ctx, http.MethodGet, resourcePath("/projects", state.ProjectNumber), nil, &record)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, "Read CentarisOne project", err)
		return
	}
	if record.EmailPassword == nil {
		resp.Diagnostics.AddError("Read CentarisOne project", tooOldForProjects)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, record.model())...)
}

func (r *projectResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan projectModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || !clientReady(r.api, &resp.Diagnostics) {
		return
	}
	input := map[string]any{"name": plan.Name.ValueString(), "status": plan.Status.ValueString(), "email_password_enabled": plan.EmailPassword.ValueBool()}
	var record projectRecord
	if err := r.api.Do(ctx, http.MethodPatch, resourcePath("/projects", plan.ProjectNumber), input, &record); err != nil {
		addAPIError(&resp.Diagnostics, "Update CentarisOne project", projectError(err))
		return
	}
	if record.EmailPassword == nil {
		resp.Diagnostics.AddError("Update CentarisOne project", tooOldForProjects)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, record.model())...)
}

func (r *projectResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state projectModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || !clientReady(r.api, &resp.Diagnostics) {
		return
	}
	if err := r.api.Do(ctx, http.MethodDelete, resourcePath("/projects", state.ProjectNumber), nil, nil); err != nil && !client.IsNotFound(err) {
		addAPIError(&resp.Diagnostics, "Delete CentarisOne project", err)
	}
}

func (r *projectResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importProjectNumber(ctx, req, resp)
}
