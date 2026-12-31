package provider

import (
	"context"
	"net/http"
	"strings"

	"github.com/centarisone/terraform-provider-centarisone/internal/client"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setdefault"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var groupRoleType = types.ObjectType{AttrTypes: map[string]attr.Type{
	"project_number": types.StringType,
	"role_key":       types.StringType,
}}

type groupResource struct{ resourceClient }

type groupModel struct {
	OrganizationNumber types.String `tfsdk:"organization_number"`
	Key                types.String `tfsdk:"key"`
	Name               types.String `tfsdk:"name"`
	Roles              types.Set    `tfsdk:"roles"`
}

type groupRole struct {
	ProjectNumber string `json:"project_number" tfsdk:"project_number"`
	RoleKey       string `json:"role_key" tfsdk:"role_key"`
}

type groupRecord struct {
	Name  string `json:"name"`
	Roles []struct {
		groupRole
		Condition string `json:"condition"`
	} `json:"roles"`
}

func NewGroupResource() resource.Resource { return &groupResource{} }

func (r *groupResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_group"
}

func (r *groupResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "A group of an organization and the roles that everybody in it has. The people are managed in Business and are never in the state. Only an operator service account can manage it, and not for the organization Platform. It cannot change the roles of, or delete, a group with a person in it who holds the role owner.",
		Attributes: map[string]schema.Attribute{
			"organization_number": schema.StringAttribute{Validators: numberValidator, Required: true, PlanModifiers: replaceOnChange, Description: "The 16-digit number of the organization."},
			"key":                 schema.StringAttribute{Validators: roleKeyValidator, Required: true, PlanModifiers: replaceOnChange, Description: "Names the group in its organization. Never reused, also after the group is deleted. Another key makes a new group with nobody in it."},
			"name":                schema.StringAttribute{Validators: nameValidator, Required: true},
			"roles": schema.SetNestedAttribute{
				Optional: true, Computed: true, Default: setdefault.StaticValue(types.SetValueMust(groupRoleType, nil)),
				Description: "All roles of the group. A role that somebody added in Business shows up as a change.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"project_number": schema.StringAttribute{Validators: numberValidator, Required: true, Description: "The project of the role, which the organization must use."},
					"role_key":       schema.StringAttribute{Validators: roleKeyValidator, Required: true},
				}},
			},
		},
	}
}

func (m groupModel) endpoint() string {
	return resourcePath(resourcePath("/organizations", m.OrganizationNumber)+"/groups", m.Key)
}

func (m groupModel) wantedRoles(ctx context.Context, diags *diag.Diagnostics) []groupRole {
	roles := []groupRole{}
	diags.Append(m.Roles.ElementsAs(ctx, &roles, false)...)
	return roles
}

func (record groupRecord) populate(ctx context.Context, model *groupModel, diags *diag.Diagnostics) {
	roles := make([]groupRole, 0, len(record.Roles))
	for _, role := range record.Roles {
		roles = append(roles, role.groupRole)
	}
	value, conversion := types.SetValueFrom(ctx, groupRoleType, roles)
	diags.Append(conversion...)
	model.Name, model.Roles = types.StringValue(record.Name), value
}

func (record groupRecord) limitedRoles() string {
	var limited []string
	for _, role := range record.Roles {
		if role.Condition != "" {
			name := "a role"
			if resourceNumber.MatchString(role.ProjectNumber) && isRoleKey(role.RoleKey) {
				name = role.ProjectNumber + ":" + role.RoleKey
			}
			limited = append(limited, name)
		}
	}
	return strings.Join(limited, ", ")
}

func wouldLoseCondition(roles string) string {
	return "This change would remove the condition of " + roles + ". Remove that condition in Business first, or manage the roles of this group there."
}

func (r *groupResource) get(ctx context.Context, model groupModel) (groupRecord, error) {
	var record groupRecord
	err := r.api.Do(ctx, http.MethodGet, model.endpoint(), nil, &record)
	if err == nil && record.Name == "" {
		err = errIncompleteAnswer
	}
	return record, err
}

// ModifyPlan looks before the apply: a role that the same apply deletes takes its condition with it.
func (r *groupResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() || req.State.Raw.IsNull() || r.api == nil {
		return
	}
	var plan, state groupModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	keepsRoles := plan.OrganizationNumber.Equal(state.OrganizationNumber) && plan.Key.Equal(state.Key) && plan.Roles.Equal(state.Roles)
	if resp.Diagnostics.HasError() || keepsRoles {
		return
	}
	const action = "Plan CentarisOne group"
	record, err := r.get(ctx, state)
	if err != nil && !client.IsNotFound(err) {
		addAPIError(&resp.Diagnostics, action, err)
		return
	}
	if limited := record.limitedRoles(); limited != "" {
		resp.Diagnostics.AddError(action, wouldLoseCondition(limited))
	}
}

func (r *groupResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan groupModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || !clientReady(r.api, &resp.Diagnostics) {
		return
	}
	roles := plan.wantedRoles(ctx, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	input := struct {
		Key   string      `json:"key"`
		Name  string      `json:"name"`
		Roles []groupRole `json:"roles"`
	}{plan.Key.ValueString(), plan.Name.ValueString(), roles}
	if err := r.api.Do(ctx, http.MethodPost, resourcePath("/organizations", plan.OrganizationNumber)+"/groups", input, &groupRecord{}); err != nil {
		addCreateError(&resp.Diagnostics, "Create CentarisOne group", plan.OrganizationNumber.ValueString()+":"+plan.Key.ValueString(), err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *groupResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state groupModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || !clientReady(r.api, &resp.Diagnostics) {
		return
	}
	record, err := r.get(ctx, state)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, "Read CentarisOne group", err)
		return
	}
	if limited := record.limitedRoles(); limited != "" {
		resp.Diagnostics.AddWarning("CentarisOne group has a role with a condition", "Terraform cannot show the condition of "+limited+", so it refuses to change the roles of this group. Remove the condition in Business to manage them here.")
	}
	record.populate(ctx, &state, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *groupResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	const action = "Update CentarisOne group"
	var plan, state groupModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || !clientReady(r.api, &resp.Diagnostics) {
		return
	}
	roles := plan.wantedRoles(ctx, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	changesRoles := !plan.Roles.Equal(state.Roles)
	if changesRoles {
		record, err := r.get(ctx, state)
		if err != nil {
			addAPIError(&resp.Diagnostics, action, err)
			return
		}
		if limited := record.limitedRoles(); limited != "" {
			resp.Diagnostics.AddError(action, wouldLoseCondition(limited))
			return
		}
	}
	if !plan.Name.Equal(state.Name) {
		input := map[string]string{"name": plan.Name.ValueString()}
		if err := r.api.Do(ctx, http.MethodPatch, plan.endpoint(), input, &groupRecord{}); err != nil {
			addAPIError(&resp.Diagnostics, action, err)
			return
		}
		state.Name = plan.Name
		resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
	}
	if changesRoles {
		input := map[string][]groupRole{"roles": roles}
		if err := r.api.Do(ctx, http.MethodPut, plan.endpoint()+"/roles", input, &groupRecord{}); err != nil {
			addAPIError(&resp.Diagnostics, action, err)
			return
		}
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *groupResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state groupModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || !clientReady(r.api, &resp.Diagnostics) {
		return
	}
	if err := r.api.Do(ctx, http.MethodDelete, state.endpoint(), nil, nil); err != nil && !client.IsNotFound(err) {
		addAPIError(&resp.Diagnostics, "Delete CentarisOne group", err)
	}
}

func (r *groupResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importUnder(ctx, req, resp, "organization_number", "key", isRoleKey)
}
