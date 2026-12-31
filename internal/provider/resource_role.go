package provider

import (
	"context"
	"net/http"

	"github.com/centarisone/terraform-provider-centarisone/internal/client"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type roleResource struct{ resourceClient }

type roleModel struct {
	ProjectNumber types.String `tfsdk:"project_number"`
	Key           types.String `tfsdk:"key"`
	Name          types.String `tfsdk:"name"`
	Description   types.String `tfsdk:"description"`
	Permissions   types.Set    `tfsdk:"permissions"`
}

type roleRecord struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Permissions []string `json:"permissions"`
}

func NewRoleResource() resource.Resource { return &roleResource{} }

func (r *roleResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_role"
}

func (r *roleResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	noPermissions := setdefault.StaticValue(types.SetValueMust(types.StringType, nil))
	resp.Schema = schema.Schema{
		Description: "A role that a project offers to every organization that uses it. A role of one organization is not managed here.",
		Attributes: map[string]schema.Attribute{
			"project_number": schema.StringAttribute{Validators: numberValidator, Required: true, PlanModifiers: replaceOnChange, Description: "The 16-digit number of the project."},
			"key":            schema.StringAttribute{Validators: roleKeyValidator, Required: true, PlanModifiers: replaceOnChange, Description: "Names the role in its project and in tokens. Never reused, also after the role is deleted."},
			"name":           schema.StringAttribute{Validators: nameValidator, Required: true},
			"description":    schema.StringAttribute{Validators: descriptionValidator, Optional: true, Computed: true, Default: stringdefault.StaticString("")},
			"permissions":    schema.SetAttribute{Validators: []validator.Set{eachString{stringCheck: grantValidator}}, Optional: true, Computed: true, ElementType: types.StringType, Default: noPermissions, Description: "Keys of permissions of the same project, or * for all of them."},
		},
	}
}

func (m roleModel) endpoint() string {
	return resourcePath(resourcePath("/projects", m.ProjectNumber)+"/roles", m.Key)
}

func (m roleModel) settings(ctx context.Context, diags *diag.Diagnostics) map[string]any {
	permissions := []string{}
	diags.Append(m.Permissions.ElementsAs(ctx, &permissions, false)...)
	return map[string]any{"name": m.Name.ValueString(), "description": m.Description.ValueString(), "permissions": permissions}
}

func (record roleRecord) populate(ctx context.Context, model *roleModel, diags *diag.Diagnostics) {
	permissions, conversion := types.SetValueFrom(ctx, types.StringType, nonNilStrings(record.Permissions))
	diags.Append(conversion...)
	model.Name = types.StringValue(record.Name)
	model.Description = types.StringValue(record.Description)
	model.Permissions = permissions
}

func (r *roleResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan roleModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || !clientReady(r.api, &resp.Diagnostics) {
		return
	}
	input := plan.settings(ctx, &resp.Diagnostics)
	input["key"] = plan.Key.ValueString()
	if resp.Diagnostics.HasError() {
		return
	}
	var record roleRecord
	if err := r.api.Do(ctx, http.MethodPost, resourcePath("/projects", plan.ProjectNumber)+"/roles", input, &record); err != nil {
		addCreateError(&resp.Diagnostics, "Create CentarisOne role", plan.ProjectNumber.ValueString()+":"+plan.Key.ValueString(), err)
		return
	}
	record.populate(ctx, &plan, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *roleResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state roleModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || !clientReady(r.api, &resp.Diagnostics) {
		return
	}
	var record roleRecord
	err := r.api.Do(ctx, http.MethodGet, state.endpoint(), nil, &record)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, "Read CentarisOne role", err)
		return
	}
	record.populate(ctx, &state, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *roleResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan roleModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || !clientReady(r.api, &resp.Diagnostics) {
		return
	}
	input := plan.settings(ctx, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	var record roleRecord
	if err := r.api.Do(ctx, http.MethodPatch, plan.endpoint(), input, &record); err != nil {
		addAPIError(&resp.Diagnostics, "Update CentarisOne role", err)
		return
	}
	record.populate(ctx, &plan, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *roleResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state roleModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || !clientReady(r.api, &resp.Diagnostics) {
		return
	}
	if err := r.api.Do(ctx, http.MethodDelete, state.endpoint(), nil, nil); err != nil && !client.IsNotFound(err) {
		addAPIError(&resp.Diagnostics, "Delete CentarisOne role", err)
	}
}

func (r *roleResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importUnder(ctx, req, resp, "project_number", "key", isRoleKey)
}
