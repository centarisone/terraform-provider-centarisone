package provider

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/centarisone/terraform-provider-centarisone/internal/client"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func adminClient(t *testing.T, core http.Handler) *client.Client {
	server := httptest.NewServer(core)
	t.Cleanup(server.Close)
	api, err := client.New(server.URL, "id", "test-only")
	if err != nil {
		t.Fatal(err)
	}
	return api
}

type resourceRun struct {
	t        *testing.T
	resource resource.Resource
	state    tfsdk.State
}

func newResourceRun(t *testing.T, r resource.Resource) *resourceRun {
	var described resource.SchemaResponse
	r.Schema(t.Context(), resource.SchemaRequest{}, &described)
	run := &resourceRun{t, r, tfsdk.State{Schema: described.Schema}}
	run.state.RemoveResource(t.Context())
	return run
}

func (run *resourceRun) ok(diags diag.Diagnostics) {
	run.t.Helper()
	if diags.HasError() {
		run.t.Fatal(diags)
	}
}

func (run *resourceRun) planned(model any) (tfsdk.Plan, tfsdk.Config) {
	wanted := tfsdk.State{Schema: run.state.Schema}
	run.ok(wanted.Set(run.t.Context(), model))
	return tfsdk.Plan{Schema: wanted.Schema, Raw: wanted.Raw}, tfsdk.Config{Schema: wanted.Schema, Raw: wanted.Raw}
}

func (run *resourceRun) create(model any) diag.Diagnostics {
	plan, config := run.planned(model)
	resp := resource.CreateResponse{State: run.state}
	run.resource.Create(run.t.Context(), resource.CreateRequest{Plan: plan, Config: config}, &resp)
	run.state = resp.State
	return resp.Diagnostics
}

func (run *resourceRun) read() diag.Diagnostics {
	resp := resource.ReadResponse{State: run.state}
	run.resource.Read(run.t.Context(), resource.ReadRequest{State: run.state}, &resp)
	run.state = resp.State
	return resp.Diagnostics
}

func (run *resourceRun) update(model any) diag.Diagnostics {
	plan, config := run.planned(model)
	resp := resource.UpdateResponse{State: run.state}
	run.resource.Update(run.t.Context(), resource.UpdateRequest{Plan: plan, Config: config, State: run.state}, &resp)
	run.state = resp.State
	return resp.Diagnostics
}

func (run *resourceRun) delete() diag.Diagnostics {
	resp := resource.DeleteResponse{State: run.state}
	run.resource.Delete(run.t.Context(), resource.DeleteRequest{State: run.state}, &resp)
	return resp.Diagnostics
}

func (run *resourceRun) modifyPlan(model any) diag.Diagnostics {
	plan, _ := run.planned(model)
	resp := resource.ModifyPlanResponse{}
	run.resource.(resource.ResourceWithModifyPlan).ModifyPlan(run.t.Context(), resource.ModifyPlanRequest{Plan: plan, State: run.state}, &resp)
	return resp.Diagnostics
}

func (run *resourceRun) importID(id string) diag.Diagnostics {
	run.state.RemoveResource(run.t.Context())
	resp := resource.ImportStateResponse{State: run.state}
	run.resource.(resource.ResourceWithImportState).ImportState(run.t.Context(), resource.ImportStateRequest{ID: id}, &resp)
	run.state = resp.State
	return resp.Diagnostics
}

func (run *resourceRun) attribute(name string) string {
	run.t.Helper()
	var value types.String
	run.ok(run.state.GetAttribute(run.t.Context(), path.Root(name), &value))
	return value.ValueString()
}
