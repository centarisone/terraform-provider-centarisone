package provider

import (
	"context"
	"net/http"

	"github.com/centarisone/terraform-provider-centarisone/internal/client"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type policyResource struct{ resourceClient }

type policyModel struct {
	ProjectNumber types.String `tfsdk:"project_number"`
	Key           types.String `tfsdk:"key"`
	Name          types.String `tfsdk:"name"`
	Description   types.String `tfsdk:"description"`
	Effect        types.String `tfsdk:"effect"`
	Permissions   types.Set    `tfsdk:"permissions"`
	Condition     types.String `tfsdk:"condition"`
	Status        types.String `tfsdk:"status"`
}

type policyRecord struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Effect      string   `json:"effect"`
	Permissions []string `json:"permissions"`
	Condition   string   `json:"condition"`
	Status      string   `json:"status"`
}

func NewPolicyResource() resource.Resource { return &policyResource{} }

func (r *policyResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_policy"
}

func (r *policyResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "A rule of a project that allows or denies permissions when its condition is true. It is never in an access token: only the check API uses it. A policy of one organization is not managed here.",
		Attributes: map[string]schema.Attribute{
			"project_number": schema.StringAttribute{Validators: numberValidator, Required: true, PlanModifiers: replaceOnChange, Description: "The 16-digit number of the project."},
			"key":            schema.StringAttribute{Validators: roleKeyValidator, Required: true, PlanModifiers: replaceOnChange, Description: "Names the policy in its project. Never reused, also after the policy is deleted."},
			"name":           schema.StringAttribute{Validators: nameValidator, Required: true},
			"description":    schema.StringAttribute{Validators: descriptionValidator, Optional: true, Computed: true, Default: stringdefault.StaticString("")},
			"effect":         schema.StringAttribute{Validators: oneOf("allow", "deny"), Required: true, Description: "allow or deny. A deny wins over every role and every allow."},
			"permissions":    schema.SetAttribute{Validators: []validator.Set{eachString{stringCheck: grantValidator, required: true}}, Required: true, ElementType: types.StringType, Description: "Keys of permissions of the same project, or * for all of them. At least one."},
			"condition":      schema.StringAttribute{Validators: conditionValidator, Required: true, Description: "CEL expression over subject, organization, resource, context and now. Use true for always."},
			"status":         schema.StringAttribute{Validators: oneOf("active", "inactive"), Optional: true, Computed: true, Default: stringdefault.StaticString("active"), Description: "active or inactive. An inactive policy does nothing."},
		},
	}
}

func (m policyModel) endpoint() string {
	return resourcePath(resourcePath("/projects", m.ProjectNumber)+"/policies", m.Key)
}

func (m policyModel) settings(ctx context.Context, diags *diag.Diagnostics) map[string]any {
	permissions := []string{}
	diags.Append(m.Permissions.ElementsAs(ctx, &permissions, false)...)
	return map[string]any{
		"name": m.Name.ValueString(), "description": m.Description.ValueString(), "effect": m.Effect.ValueString(),
		"permissions": permissions, "condition": m.Condition.ValueString(), "status": m.Status.ValueString(),
	}
}

func (record policyRecord) populate(ctx context.Context, model *policyModel, diags *diag.Diagnostics) {
	permissions, conversion := types.SetValueFrom(ctx, types.StringType, nonNilStrings(record.Permissions))
	diags.Append(conversion...)
	model.Name = types.StringValue(record.Name)
	model.Description = types.StringValue(record.Description)
	model.Effect = types.StringValue(record.Effect)
	model.Permissions = permissions
	model.Condition = types.StringValue(record.Condition)
	model.Status = types.StringValue(record.Status)
}

func (r *policyResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan policyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || !clientReady(r.api, &resp.Diagnostics) {
		return
	}
	input := plan.settings(ctx, &resp.Diagnostics)
	input["key"] = plan.Key.ValueString()
	if resp.Diagnostics.HasError() {
		return
	}
	var record policyRecord
	if err := r.api.Do(ctx, http.MethodPost, resourcePath("/projects", plan.ProjectNumber)+"/policies", input, &record); err != nil {
		addCreateError(&resp.Diagnostics, "Create CentarisOne policy", plan.ProjectNumber.ValueString()+":"+plan.Key.ValueString(), err)
		return
	}
	record.populate(ctx, &plan, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *policyResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state policyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || !clientReady(r.api, &resp.Diagnostics) {
		return
	}
	var record policyRecord
	err := r.api.Do(ctx, http.MethodGet, state.endpoint(), nil, &record)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, "Read CentarisOne policy", err)
		return
	}
	record.populate(ctx, &state, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *policyResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan policyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || !clientReady(r.api, &resp.Diagnostics) {
		return
	}
	input := plan.settings(ctx, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	var record policyRecord
	if err := r.api.Do(ctx, http.MethodPatch, plan.endpoint(), input, &record); err != nil {
		addAPIError(&resp.Diagnostics, "Update CentarisOne policy", err)
		return
	}
	record.populate(ctx, &plan, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *policyResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state policyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || !clientReady(r.api, &resp.Diagnostics) {
		return
	}
	if err := r.api.Do(ctx, http.MethodDelete, state.endpoint(), nil, nil); err != nil && !client.IsNotFound(err) {
		addAPIError(&resp.Diagnostics, "Delete CentarisOne policy", err)
	}
}

func (r *policyResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importUnder(ctx, req, resp, "project_number", "key", isRoleKey)
}
