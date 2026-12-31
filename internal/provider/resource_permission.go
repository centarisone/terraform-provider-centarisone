package provider

import (
	"context"
	"net/http"

	"github.com/centarisone/terraform-provider-centarisone/internal/client"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

const inUseHint = "Terraform deletes a permission before it changes the role that has it. Restore the permission, set lifecycle { create_before_destroy = true } on it, apply, and then remove it."

type permissionResource struct{ resourceClient }

type permissionModel struct {
	ProjectNumber types.String `tfsdk:"project_number"`
	Key           types.String `tfsdk:"key"`
	Description   types.String `tfsdk:"description"`
}

type permissionRecord struct {
	Description string `json:"description"`
}

func NewPermissionResource() resource.Resource { return &permissionResource{} }

func (r *permissionResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_permission"
}

func (r *permissionResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "A permission of a project, which its roles and policies name. CentarisOne refuses to delete one that a role or policy still has.",
		Attributes: map[string]schema.Attribute{
			"project_number": schema.StringAttribute{Validators: numberValidator, Required: true, PlanModifiers: replaceOnChange, Description: "The 16-digit number of the project."},
			"key":            schema.StringAttribute{Validators: permissionKeyValidator, Required: true, PlanModifiers: replaceOnChange, Description: "Names the permission in its project, such as product.read."},
			"description":    schema.StringAttribute{Validators: descriptionValidator, Optional: true, Computed: true, Default: stringdefault.StaticString("")},
		},
	}
}

func (m permissionModel) endpoint() string {
	return resourcePath(resourcePath("/projects", m.ProjectNumber)+"/permissions", m.Key)
}

func (r *permissionResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan permissionModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || !clientReady(r.api, &resp.Diagnostics) {
		return
	}
	input := map[string]string{"key": plan.Key.ValueString(), "description": plan.Description.ValueString()}
	var record permissionRecord
	if err := r.api.Do(ctx, http.MethodPost, resourcePath("/projects", plan.ProjectNumber)+"/permissions", input, &record); err != nil {
		addCreateError(&resp.Diagnostics, "Create CentarisOne permission", plan.ProjectNumber.ValueString()+":"+plan.Key.ValueString(), err)
		return
	}
	plan.Description = types.StringValue(record.Description)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *permissionResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state permissionModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || !clientReady(r.api, &resp.Diagnostics) {
		return
	}
	var record permissionRecord
	err := r.api.Do(ctx, http.MethodGet, state.endpoint(), nil, &record)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, "Read CentarisOne permission", err)
		return
	}
	state.Description = types.StringValue(record.Description)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *permissionResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan permissionModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || !clientReady(r.api, &resp.Diagnostics) {
		return
	}
	input := map[string]string{"description": plan.Description.ValueString()}
	var record permissionRecord
	if err := r.api.Do(ctx, http.MethodPatch, plan.endpoint(), input, &record); err != nil {
		addAPIError(&resp.Diagnostics, "Update CentarisOne permission", err)
		return
	}
	plan.Description = types.StringValue(record.Description)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *permissionResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state permissionModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || !clientReady(r.api, &resp.Diagnostics) {
		return
	}
	err := r.api.Do(ctx, http.MethodDelete, state.endpoint(), nil, nil)
	if err == nil || client.IsNotFound(err) {
		return
	}
	detail := err.Error()
	if client.HasCode(err, "permission_in_use") {
		detail += "\n\n" + inUseHint
	}
	resp.Diagnostics.AddError("Delete CentarisOne permission", detail)
}

func (r *permissionResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importUnder(ctx, req, resp, "project_number", "key", isPermissionKey)
}
