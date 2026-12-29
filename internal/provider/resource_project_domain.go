package provider

import (
	"context"
	"net/http"
	"regexp"

	"github.com/centarisone/terraform-provider-centarisone/internal/client"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

const confirmHint = "If the project has applications, this changes their issuer and its people sign in again. " +
	"Set confirm_issuer_change = true to allow that. " +
	"To remove or replace the domain, apply that value first, in a run of its own."

var projectNumber = regexp.MustCompile(`^[0-9]{16}$`)

// The rules of CentarisOne for a host. Without them Terraform removes the old domain before it
// finds out that the new one is refused.
var signInHost = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]([a-z0-9-]{0,61}[a-z0-9])?$`)

var hostValidator = []validator.String{stringCheck{
	description: "Use a lowercase DNS name such as accounts.example.com, without scheme, port or path.",
	valid:       func(value string) bool { return len(value) <= 200 && signInHost.MatchString(value) },
}}

type projectDomainResource struct{ resourceClient }

type projectDomainModel struct {
	ProjectNumber types.String `tfsdk:"project_number"`
	Host          types.String `tfsdk:"host"`
	Status        types.String `tfsdk:"status"`
	Confirm       types.Bool   `tfsdk:"confirm_issuer_change"`
	Issuer        types.String `tfsdk:"issuer"`
}

type projectDomainRecord struct {
	Host   string `json:"host"`
	Issuer string `json:"issuer"`
	Status string `json:"status"`
}

type projectDomainInput struct {
	Host    string `json:"host"`
	Confirm bool   `json:"confirm_issuer_change"`
}

func NewProjectDomainResource() resource.Resource { return &projectDomainResource{} }

func (r *projectDomainResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_project_domain"
}

func (r *projectDomainResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		Description: "The sign-in domain of a project. Only an operator service account can manage it. The host must reach CentarisOne with a valid certificate before anyone signs in there.",
		Attributes: map[string]schema.Attribute{
			"project_number": schema.StringAttribute{
				Required: true, PlanModifiers: replace, Description: "The 16-digit number of the project.",
				Validators: []validator.String{stringCheck{description: "Use the 16-digit project number.", valid: projectNumber.MatchString}},
			},
			"host": schema.StringAttribute{
				Required: true, PlanModifiers: replace, Validators: hostValidator,
				Description: "The host in lowercase, without scheme or port. Another host replaces the domain.",
			},
			"status": schema.StringAttribute{
				Validators: oneOf("active", "inactive"), Optional: true, Computed: true, Default: stringdefault.StaticString("active"),
				Description: "Nobody can sign in to the project while its domain is inactive.",
			},
			"confirm_issuer_change": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(false),
				Description: "Allows setting, replacing and removing the domain of a project that has applications. Their issuer changes, and people who are signed in sign in again. Removing uses the value of the last apply.",
			},
			"issuer": schema.StringAttribute{
				Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
				Description: "The issuer that the applications of the project must use.",
			},
		},
	}
}

// ModifyPlan refuses a replacement that takes the confirmation back: the removal uses the old one,
// so it would go through and only the new domain would be refused.
func (r *projectDomainResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var plan, state projectDomainModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	replaced := !plan.Host.Equal(state.Host) || !plan.ProjectNumber.Equal(state.ProjectNumber)
	takenBack := state.Confirm.ValueBool() && !plan.Confirm.IsUnknown() && !plan.Confirm.ValueBool()
	if replaced && takenBack {
		resp.Diagnostics.AddAttributeError(path.Root("confirm_issuer_change"), "Replace CentarisOne sign-in domain",
			"This replaces the domain, but confirm_issuer_change is no longer true. "+
				"Keep it true to replace the domain, or apply false first, in a run of its own, to protect it.")
	}
}

func (m *projectDomainModel) populate(record projectDomainRecord) {
	m.Host = types.StringValue(record.Host)
	m.Issuer = types.StringValue(record.Issuer)
	m.Status = types.StringValue(record.Status)
}

func (m projectDomainModel) endpoint() string {
	return resourcePath("/projects", m.ProjectNumber) + "/domain"
}

func (r *projectDomainResource) setStatus(ctx context.Context, model projectDomainModel, record *projectDomainRecord) error {
	input := map[string]string{"status": model.Status.ValueString()}
	return r.api.Do(ctx, http.MethodPatch, model.endpoint(), input, record)
}

func (r *projectDomainResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan projectDomainModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || !clientReady(r.api, &resp.Diagnostics) {
		return
	}
	var record projectDomainRecord
	input := projectDomainInput{plan.Host.ValueString(), plan.Confirm.ValueBool()}
	if err := r.api.Do(ctx, http.MethodPut, plan.endpoint(), input, &record); err != nil {
		addDomainError(&resp.Diagnostics, "Set CentarisOne sign-in domain", plan, err)
		return
	}
	made := plan
	made.populate(record)
	resp.Diagnostics.Append(resp.State.Set(ctx, made)...)
	if record.Status == plan.Status.ValueString() {
		return
	}
	if err := r.setStatus(ctx, plan, &record); err != nil {
		addAPIError(&resp.Diagnostics, "Set status of CentarisOne sign-in domain", err)
		return
	}
	made.populate(record)
	resp.Diagnostics.Append(resp.State.Set(ctx, made)...)
}

func (r *projectDomainResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state projectDomainModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || !clientReady(r.api, &resp.Diagnostics) {
		return
	}
	var record projectDomainRecord
	err := r.api.Do(ctx, http.MethodGet, state.endpoint(), nil, &record)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, "Read CentarisOne sign-in domain", err)
		return
	}
	state.populate(record)
	if state.Confirm.IsNull() {
		state.Confirm = types.BoolValue(false)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *projectDomainResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state projectDomainModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || !clientReady(r.api, &resp.Diagnostics) {
		return
	}
	if !plan.Status.Equal(state.Status) {
		var record projectDomainRecord
		if err := r.setStatus(ctx, plan, &record); err != nil {
			addAPIError(&resp.Diagnostics, "Update CentarisOne sign-in domain", err)
			return
		}
		plan.populate(record)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *projectDomainResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state projectDomainModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || !clientReady(r.api, &resp.Diagnostics) {
		return
	}
	endpoint := state.endpoint()
	if state.Confirm.ValueBool() {
		endpoint += "?confirm_issuer_change=true"
	}
	if err := r.api.Do(ctx, http.MethodDelete, endpoint, nil, nil); err != nil && !client.IsNotFound(err) {
		addDomainError(&resp.Diagnostics, "Remove CentarisOne sign-in domain", state, err)
	}
}

func (r *projectDomainResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !projectNumber.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid CentarisOne sign-in domain import ID", "Expected the 16-digit project number.")
		return
	}
	resource.ImportStatePassthroughID(ctx, path.Root("project_number"), req, resp)
}

func addDomainError(diagnostics *diag.Diagnostics, action string, model projectDomainModel, err error) {
	if client.IsConflict(err) && !model.Confirm.ValueBool() {
		diagnostics.AddAttributeError(path.Root("confirm_issuer_change"), action, err.Error()+". "+confirmHint)
		return
	}
	addAPIError(diagnostics, action, err)
}
