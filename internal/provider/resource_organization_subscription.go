package provider

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"sync"

	"github.com/centarisone/terraform-provider-centarisone/internal/client"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type organizationRecord struct {
	OrganizationNumber string   `json:"organization_number"`
	HomeProjectNumber  string   `json:"home_project_number"`
	Slug               string   `json:"slug"`
	ProjectNumbers     []string `json:"project_numbers"`
}

type organizationSubscriptionResource struct{ resourceClient }

type organizationSubscriptionModel struct {
	OrganizationNumber types.String `tfsdk:"organization_number"`
	ProjectNumber      types.String `tfsdk:"project_number"`
}

// CentarisOne replaces the list in one PATCH. This protects concurrent writes handled by the
// same provider process; different Terraform runs must be serialized by the operator.
var organizationSubscriptions sync.Mutex

func NewOrganizationSubscriptionResource() resource.Resource {
	return &organizationSubscriptionResource{}
}

func (r *organizationSubscriptionResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_organization_subscription"
}

func (r *organizationSubscriptionResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Adds a project to an existing organization. Removing a subscription from the operator organization requires an authorized human.",
		Attributes: map[string]schema.Attribute{
			"organization_number": schema.StringAttribute{Validators: numberValidator, Required: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}},
			"project_number":      schema.StringAttribute{Validators: numberValidator, Required: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}},
		},
	}
}

func (r *organizationSubscriptionResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan organizationSubscriptionModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || !clientReady(r.api, &resp.Diagnostics) {
		return
	}
	if err := r.setSubscription(ctx, plan, true); err != nil {
		addAPIError(&resp.Diagnostics, "Add CentarisOne organization subscription", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *organizationSubscriptionResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state organizationSubscriptionModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || !clientReady(r.api, &resp.Diagnostics) {
		return
	}
	var record organizationRecord
	err := r.api.Do(ctx, http.MethodGet, resourcePath("/organizations", state.OrganizationNumber), nil, &record)
	if client.IsNotFound(err) || (err == nil && !slices.Contains(record.ProjectNumbers, state.ProjectNumber.ValueString())) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, "Read CentarisOne organization subscription", err)
	}
}

func (r *organizationSubscriptionResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.AddError("CentarisOne organization subscription cannot be updated", "Changing either identifier requires replacement.")
}

func (r *organizationSubscriptionResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state organizationSubscriptionModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || !clientReady(r.api, &resp.Diagnostics) {
		return
	}
	if err := r.setSubscription(ctx, state, false); err != nil && !client.IsNotFound(err) {
		addAPIError(&resp.Diagnostics, "Remove CentarisOne organization subscription", err)
	}
}

func (r *organizationSubscriptionResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	org, project, ok := strings.Cut(req.ID, ":")
	if !ok || !resourceNumber.MatchString(org) || !resourceNumber.MatchString(project) {
		resp.Diagnostics.AddError("Invalid CentarisOne subscription import ID", "Expected organization_number:project_number.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("organization_number"), types.StringValue(org))...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("project_number"), types.StringValue(project))...)
}

func (r *organizationSubscriptionResource) setSubscription(ctx context.Context, model organizationSubscriptionModel, add bool) error {
	organizationSubscriptions.Lock()
	defer organizationSubscriptions.Unlock()

	endpoint := resourcePath("/organizations", model.OrganizationNumber)
	var record organizationRecord
	if err := r.api.Do(ctx, http.MethodGet, endpoint, nil, &record); err != nil {
		return err
	}

	project := model.ProjectNumber.ValueString()
	index := slices.Index(record.ProjectNumbers, project)
	if add {
		if index >= 0 {
			return nil
		}
		record.ProjectNumbers = append(record.ProjectNumbers, project)
	} else {
		if index < 0 {
			return nil
		}
		record.ProjectNumbers = slices.Delete(record.ProjectNumbers, index, index+1)
	}
	patch := map[string][]string{"project_numbers": record.ProjectNumbers}
	return r.api.Do(ctx, http.MethodPatch, endpoint, patch, nil)
}
