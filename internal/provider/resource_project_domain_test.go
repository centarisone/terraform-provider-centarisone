package provider

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/centarisone/terraform-provider-centarisone/internal/client"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

const domainPath = "/api/v1/projects/1000000000000001/domain"

// domainCore answers as the domain endpoints of a project with applications.
type domainCore struct {
	host, status string
	refuseStatus bool
	writes       []string
}

func (core *domainCore) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if req.URL.Path == "/oauth/v2/token" {
		fmt.Fprint(w, `{"access_token":"test-only","expires_in":3600}`)
		return
	}
	body, _ := io.ReadAll(req.Body)
	if req.Method != http.MethodGet {
		core.writes = append(core.writes, strings.TrimSpace(req.Method+" "+req.URL.RequestURI()+" "+string(body)))
	}
	var input struct {
		Host    string `json:"host"`
		Status  string `json:"status"`
		Confirm bool   `json:"confirm_issuer_change"`
	}
	_ = json.Unmarshal(body, &input)
	switch {
	case req.URL.Path != domainPath, core.host == "" && req.Method != http.MethodPut:
		w.WriteHeader(http.StatusNotFound)
		return
	case req.Method == http.MethodPut && !input.Confirm,
		req.Method == http.MethodPatch && core.refuseStatus,
		req.Method == http.MethodDelete && req.URL.Query().Get("confirm_issuer_change") != "true":
		w.WriteHeader(http.StatusConflict)
		return
	case req.Method == http.MethodPut:
		core.host, core.status = input.Host, "active"
	case req.Method == http.MethodPatch:
		core.status = input.Status
	case req.Method == http.MethodDelete:
		core.host = ""
		w.WriteHeader(http.StatusNoContent)
		return
	}
	fmt.Fprintf(w, `{"data":{"host":%q,"issuer":"https://%s","status":%q}}`, core.host, core.host, core.status)
}

type domainRun struct {
	t        *testing.T
	resource *projectDomainResource
	state    tfsdk.State
}

func newDomainRun(t *testing.T, core *domainCore) *domainRun {
	server := httptest.NewServer(core)
	t.Cleanup(server.Close)
	api, err := client.New(server.URL, "id", "test-only")
	if err != nil {
		t.Fatal(err)
	}
	r := &projectDomainResource{resourceClient{api: api}}
	var described resource.SchemaResponse
	r.Schema(t.Context(), resource.SchemaRequest{}, &described)
	return &domainRun{t, r, tfsdk.State{Schema: described.Schema}}
}

func domainModel(status string, confirm bool) projectDomainModel {
	return projectDomainModel{
		ProjectNumber: types.StringValue("1000000000000001"),
		Host:          types.StringValue("accounts.shop.test"),
		Status:        types.StringValue(status),
		Confirm:       types.BoolValue(confirm),
		Issuer:        types.StringUnknown(),
	}
}

func (run *domainRun) plan(model projectDomainModel) tfsdk.Plan {
	plan := tfsdk.State{Schema: run.state.Schema}
	if diags := plan.Set(run.t.Context(), model); diags.HasError() {
		run.t.Fatal(diags)
	}
	return tfsdk.Plan{Schema: plan.Schema, Raw: plan.Raw}
}

func (run *domainRun) create(model projectDomainModel) diag.Diagnostics {
	resp := resource.CreateResponse{State: run.state}
	run.resource.Create(run.t.Context(), resource.CreateRequest{Plan: run.plan(model)}, &resp)
	run.state = resp.State
	return resp.Diagnostics
}

func (run *domainRun) update(model projectDomainModel) diag.Diagnostics {
	resp := resource.UpdateResponse{State: run.state}
	run.resource.Update(run.t.Context(), resource.UpdateRequest{Plan: run.plan(model), State: run.state}, &resp)
	run.state = resp.State
	return resp.Diagnostics
}

func (run *domainRun) read() diag.Diagnostics {
	resp := resource.ReadResponse{State: run.state}
	run.resource.Read(run.t.Context(), resource.ReadRequest{State: run.state}, &resp)
	run.state = resp.State
	return resp.Diagnostics
}

func (run *domainRun) delete() diag.Diagnostics {
	resp := resource.DeleteResponse{State: run.state}
	run.resource.Delete(run.t.Context(), resource.DeleteRequest{State: run.state}, &resp)
	return resp.Diagnostics
}

func (run *domainRun) model() projectDomainModel {
	var model projectDomainModel
	if diags := run.state.Get(run.t.Context(), &model); diags.HasError() {
		run.t.Fatal(diags)
	}
	return model
}

func TestProjectDomainLifecycle(t *testing.T) {
	core := &domainCore{}
	run := newDomainRun(t, core)
	issued := domainModel("inactive", true)
	issued.Issuer = types.StringValue("https://accounts.shop.test")
	if diags := run.create(domainModel("inactive", true)); diags.HasError() || run.model() != issued {
		t.Fatalf("create: %v, %v", diags, run.model())
	}

	core.status = "active"
	if diags := run.read(); diags.HasError() || run.model().Status.ValueString() != "active" || !run.model().Confirm.ValueBool() {
		t.Fatalf("read: %v, %v", diags, run.model())
	}
	if diags := run.update(issued); diags.HasError() || run.model() != issued {
		t.Fatalf("update: %v, %v", diags, run.model())
	}
	unconfirmed := issued
	unconfirmed.Confirm = types.BoolValue(false)
	if diags := run.update(unconfirmed); diags.HasError() || run.model() != unconfirmed {
		t.Fatalf("update of the confirmation: %v, %v", diags, run.model())
	}
	if diags := run.delete(); !diags.HasError() || !strings.Contains(diags[0].Detail(), "confirm_issuer_change = true") || core.host == "" {
		t.Fatalf("unconfirmed delete: %v", diags)
	}
	run.update(issued)
	for range 2 {
		if diags := run.delete(); diags.HasError() {
			t.Fatalf("delete: %v", diags)
		}
	}
	if diags := run.read(); diags.HasError() || !run.state.Raw.IsNull() {
		t.Fatalf("read of a removed domain: %v", diags)
	}

	want := []string{
		"PUT " + domainPath + ` {"host":"accounts.shop.test","confirm_issuer_change":true}`,
		"PATCH " + domainPath + ` {"status":"inactive"}`,
		"PATCH " + domainPath + ` {"status":"inactive"}`,
		"DELETE " + domainPath,
		"DELETE " + domainPath + "?confirm_issuer_change=true",
		"DELETE " + domainPath + "?confirm_issuer_change=true",
	}
	if !slices.Equal(core.writes, want) {
		t.Fatalf("writes = %q", core.writes)
	}
}

func TestProjectDomainAsksForTheConfirmation(t *testing.T) {
	run := newDomainRun(t, &domainCore{})
	diags := run.create(domainModel("active", false))
	if !diags.HasError() || !strings.Contains(diags[0].Detail(), "confirm_issuer_change = true") || !run.state.Raw.IsNull() {
		t.Fatalf("diagnostics: %v", diags)
	}
}

func TestProjectDomainKeepsWhatItMadeWhenTheStatusFails(t *testing.T) {
	run := newDomainRun(t, &domainCore{refuseStatus: true})
	diags := run.create(domainModel("inactive", true))
	if !diags.HasError() || run.model().Status.ValueString() != "active" {
		t.Fatalf("diagnostics: %v, state: %v", diags, run.model())
	}
}

func TestProjectDomainChecksTheHostInThePlan(t *testing.T) {
	for host, valid := range map[string]bool{
		"accounts.example.com": true, "xn--bcher-kva.example": true, "a-1.b2.example": true,
		"": false, "localhost": false, "Accounts.example.com": false, "https://accounts.example.com": false,
		"accounts.example.com:8443": false, "accounts.example.com/x": false, "accounts.example.com.": false,
		"*.example.com": false, "10.0.0.7": false, "a.0x7f": false, "-a.example.com": false,
		strings.Repeat("a.", 100) + "example": false,
	} {
		resp := validator.StringResponse{}
		req := validator.StringRequest{Path: path.Root("host"), ConfigValue: types.StringValue(host)}
		hostValidator[0].ValidateString(t.Context(), req, &resp)
		if resp.Diagnostics.HasError() == valid {
			t.Errorf("%q: %v", host, resp.Diagnostics)
		}
	}
}

func TestProjectDomainIsNotReplacedWhenTheConfirmationIsTakenBack(t *testing.T) {
	other := func(confirm bool) projectDomainModel {
		model := domainModel("active", confirm)
		model.Host = types.StringValue("accounts.new.test")
		return model
	}
	unknown := other(false)
	unknown.Confirm = types.BoolUnknown()
	for name, test := range map[string]struct {
		state   bool
		plan    projectDomainModel
		refused bool
	}{
		"taken back":            {true, other(false), true},
		"kept":                  {true, other(true), false},
		"not known yet":         {true, unknown, false},
		"never given":           {false, other(false), false},
		"taken back, same host": {true, domainModel("active", false), false},
	} {
		run := newDomainRun(t, &domainCore{})
		state := domainModel("active", test.state)
		state.Issuer = types.StringValue("https://accounts.shop.test")
		run.state.Set(t.Context(), state)
		resp := resource.ModifyPlanResponse{}
		run.resource.ModifyPlan(t.Context(), resource.ModifyPlanRequest{Plan: run.plan(test.plan), State: run.state}, &resp)
		if resp.Diagnostics.HasError() != test.refused {
			t.Errorf("%s: %v", name, resp.Diagnostics)
		}
	}
}

func TestProjectDomainPlansItsFirstAndLastRun(t *testing.T) {
	run := newDomainRun(t, &domainCore{})
	empty := tfsdk.State{Schema: run.state.Schema}
	empty.RemoveResource(t.Context())
	set := run.plan(domainModel("active", false))
	for _, req := range []resource.ModifyPlanRequest{
		{Plan: set, State: empty},
		{Plan: tfsdk.Plan{Schema: empty.Schema, Raw: empty.Raw}, State: tfsdk.State{Schema: set.Schema, Raw: set.Raw}},
	} {
		resp := resource.ModifyPlanResponse{}
		run.resource.ModifyPlan(t.Context(), req, &resp)
		if resp.Diagnostics.HasError() {
			t.Errorf("%v", resp.Diagnostics)
		}
	}
}
