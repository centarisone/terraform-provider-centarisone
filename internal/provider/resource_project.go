package provider

import (
	"context"
	"net/http"

	"github.com/centarisone/terraform-provider-centarisone/internal/client"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type projectResource struct{ resourceClient }

type projectModel struct {
	ProjectNumber types.String `tfsdk:"project_number"`
	Slug          types.String `tfsdk:"slug"`
	Name          types.String `tfsdk:"name"`
	Status        types.String `tfsdk:"status"`
}

type projectRecord struct {
	ProjectNumber string `json:"project_number"`
	Slug          string `json:"slug"`
	Name          string `json:"name"`
	Status        string `json:"status"`
}

func NewProjectResource() resource.Resource { return &projectResource{} }

func (r *projectResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_project"
}

func (r *projectResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "A CentarisOne project managed by a platform operator.",
		Attributes: map[string]schema.Attribute{
			"project_number": schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}, Description: "The 16-digit number that CentarisOne gives the project."},
			"slug":           schema.StringAttribute{Validators: slugValidator, Required: true, Description: "Unique and never reused, also after the project is deleted.", PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}},
			"name":           schema.StringAttribute{Validators: nameValidator, Required: true},
			"status":         schema.StringAttribute{Validators: oneOf("active", "inactive"), Optional: true, Computed: true, Default: stringdefault.StaticString("active")},
		},
	}
}

func (p projectRecord) model() projectModel {
	return projectModel{types.StringValue(p.ProjectNumber), types.StringValue(p.Slug), types.StringValue(p.Name), types.StringValue(p.Status)}
}

func (r *projectResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan projectModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || !clientReady(r.api, &resp.Diagnostics) {
		return
	}
	input := map[string]string{"slug": plan.Slug.ValueString(), "name": plan.Name.ValueString(), "status": plan.Status.ValueString()}
	var record projectRecord
	if err := r.api.Do(ctx, http.MethodPost, "/projects", input, &record); err != nil {
		addAPIError(&resp.Diagnostics, "Create CentarisOne project", err)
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
	resp.Diagnostics.Append(resp.State.Set(ctx, record.model())...)
}

func (r *projectResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan projectModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || !clientReady(r.api, &resp.Diagnostics) {
		return
	}
	input := map[string]string{"name": plan.Name.ValueString(), "status": plan.Status.ValueString()}
	var record projectRecord
	if err := r.api.Do(ctx, http.MethodPatch, resourcePath("/projects", plan.ProjectNumber), input, &record); err != nil {
		addAPIError(&resp.Diagnostics, "Update CentarisOne project", err)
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
