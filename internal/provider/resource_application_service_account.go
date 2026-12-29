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

type applicationServiceAccountResource struct{ resourceClient }

type applicationServiceAccountModel struct {
	ProjectNumber   types.String `tfsdk:"project_number"`
	ApplicationSlug types.String `tfsdk:"application_slug"`
	Kind            types.String `tfsdk:"kind"`
}

type serviceAccountRecord struct {
	Enabled bool   `json:"enabled"`
	Kind    string `json:"kind"`
}

func NewApplicationServiceAccountResource() resource.Resource {
	return &applicationServiceAccountResource{}
}

func (r *applicationServiceAccountResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_application_service_account"
}

func (r *applicationServiceAccountResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Enables a backend or infrastructure-as-code service account on a confidential OIDC application.",
		Attributes: map[string]schema.Attribute{
			"project_number":   schema.StringAttribute{Validators: numberValidator, Required: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}},
			"application_slug": schema.StringAttribute{Validators: slugValidator, Required: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}},
			"kind":             schema.StringAttribute{Validators: oneOf("backend", "infra_as_code"), Optional: true, Computed: true, Default: stringdefault.StaticString("backend")},
		},
	}
}

func (m applicationServiceAccountModel) endpoint() string {
	return resourcePath(resourcePath("/projects", m.ProjectNumber)+"/service-accounts", m.ApplicationSlug)
}

func (r *applicationServiceAccountResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan applicationServiceAccountModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || !clientReady(r.api, &resp.Diagnostics) {
		return
	}
	if err := r.api.Do(ctx, http.MethodPut, plan.endpoint(), map[string]string{"kind": plan.Kind.ValueString()}, nil); err != nil {
		addAPIError(&resp.Diagnostics, "Enable CentarisOne application service account", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *applicationServiceAccountResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state applicationServiceAccountModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || !clientReady(r.api, &resp.Diagnostics) {
		return
	}
	var record serviceAccountRecord
	err := r.api.Do(ctx, http.MethodGet, state.endpoint(), nil, &record)
	if client.IsNotFound(err) || (err == nil && !record.Enabled) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, "Read CentarisOne application service account", err)
		return
	}
	state.Kind = types.StringValue(record.Kind)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *applicationServiceAccountResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan applicationServiceAccountModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || !clientReady(r.api, &resp.Diagnostics) {
		return
	}
	if err := r.api.Do(ctx, http.MethodPut, plan.endpoint(), map[string]string{"kind": plan.Kind.ValueString()}, nil); err != nil {
		addAPIError(&resp.Diagnostics, "Update CentarisOne application service account", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *applicationServiceAccountResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state applicationServiceAccountModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || !clientReady(r.api, &resp.Diagnostics) {
		return
	}
	if err := r.api.Do(ctx, http.MethodDelete, state.endpoint(), nil, nil); err != nil && !client.IsNotFound(err) {
		addAPIError(&resp.Diagnostics, "Disable CentarisOne application service account", err)
	}
}

func (r *applicationServiceAccountResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importInProject(ctx, req, resp, "application_slug")
}
