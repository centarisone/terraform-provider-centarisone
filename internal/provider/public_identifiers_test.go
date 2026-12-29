package provider

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/centarisone/terraform-provider-centarisone/internal/client"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

const (
	shopNumber = "1000000000000001"
	brandShop  = "2000000000000001"
	brandOther = "2000000000000002"
)

// adminCore answers like the admin API: numbers and slugs only, and exactly the fields a call must send.
type adminCore struct {
	fields map[string][]string
	bodies map[string]string
	calls  []string
}

func (core *adminCore) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if req.URL.Path == "/oauth/v2/token" {
		fmt.Fprint(w, `{"access_token":"test-only","expires_in":3600}`)
		return
	}
	call := req.Method + " " + strings.TrimPrefix(req.URL.RequestURI(), "/api/v1")
	core.calls = append(core.calls, call)
	body, _ := io.ReadAll(req.Body)
	var sent map[string]any
	_ = json.Unmarshal(body, &sent)
	if !slices.Equal(slices.Sorted(maps.Keys(sent)), slices.Sorted(slices.Values(core.fields[call]))) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		return
	}
	answer, known := core.bodies[call]
	switch {
	case !known:
		w.WriteHeader(http.StatusNotFound)
	case answer == "":
		w.WriteHeader(http.StatusNoContent)
	default:
		fmt.Fprintf(w, `{"data":%s}`, answer)
	}
}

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

func (run *resourceRun) create(model any) {
	run.t.Helper()
	plan, config := run.planned(model)
	resp := resource.CreateResponse{State: run.state}
	run.resource.Create(run.t.Context(), resource.CreateRequest{Plan: plan, Config: config}, &resp)
	run.ok(resp.Diagnostics)
	run.state = resp.State
}

func (run *resourceRun) read() {
	run.t.Helper()
	resp := resource.ReadResponse{State: run.state}
	run.resource.Read(run.t.Context(), resource.ReadRequest{State: run.state}, &resp)
	run.ok(resp.Diagnostics)
	run.state = resp.State
}

func (run *resourceRun) update(model any) {
	run.t.Helper()
	plan, config := run.planned(model)
	resp := resource.UpdateResponse{State: run.state}
	run.resource.Update(run.t.Context(), resource.UpdateRequest{Plan: plan, Config: config, State: run.state}, &resp)
	run.ok(resp.Diagnostics)
	run.state = resp.State
}

func (run *resourceRun) delete() {
	run.t.Helper()
	resp := resource.DeleteResponse{State: run.state}
	run.resource.Delete(run.t.Context(), resource.DeleteRequest{State: run.state}, &resp)
	run.ok(resp.Diagnostics)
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

func sameCalls(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("calls = %q", got)
	}
}

func TestProjectIsKnownByItsNumber(t *testing.T) {
	project := `{"project_number":"` + shopNumber + `","slug":"shop","name":"Shop","status":"active"}`
	one := "/projects/" + shopNumber
	core := &adminCore{
		fields: map[string][]string{"POST /projects": {"slug", "name", "status"}, "PATCH " + one: {"name", "status"}},
		bodies: map[string]string{"POST /projects": project, "GET " + one: project, "PATCH " + one: project, "DELETE " + one: ""},
	}
	run := newResourceRun(t, &projectResource{resourceClient{api: adminClient(t, core)}})
	run.create(projectModel{types.StringUnknown(), types.StringValue("shop"), types.StringValue("Shop"), types.StringValue("active")})
	if run.attribute("project_number") != shopNumber {
		t.Fatalf("project_number = %q", run.attribute("project_number"))
	}
	run.read()
	run.update(projectModel{types.StringValue(shopNumber), types.StringValue("shop"), types.StringValue("Shop"), types.StringValue("active")})
	run.delete()
	run.ok(run.importID(shopNumber))
	run.read()
	if run.attribute("slug") != "shop" {
		t.Fatalf("slug = %q", run.attribute("slug"))
	}
	sameCalls(t, core.calls, "POST /projects", "GET "+one, "PATCH "+one, "DELETE "+one, "GET "+one)
}

func applicationPlan(name string, version int64) oidcApplicationModel {
	list := func(uri string) types.List {
		return types.ListValueMust(types.StringType, []attr.Value{types.StringValue(uri)})
	}
	return oidcApplicationModel{
		ClientID: types.StringUnknown(), ProjectNumber: types.StringValue(shopNumber), Slug: types.StringValue("shop-api"),
		Name: types.StringValue(name), ClientType: types.StringValue("confidential"), Status: types.StringValue("active"),
		RedirectURIs: list("https://shop.test/callback"), PostLogoutRedirectURIs: list("https://shop.test/"),
		IdentityProviders: types.SetValueMust(types.StringType, []attr.Value{types.StringValue("google")}),
		ClientSecret:      types.StringValue("test-only"), ClientSecretVersion: types.Int64Value(version),
	}
}

func TestOIDCApplicationIsKnownByProjectAndSlug(t *testing.T) {
	application := `{"project_number":"` + shopNumber + `","slug":"shop-api","name":"Shop API","protocol":"oidc","client_id":"external",` +
		`"client_type":"confidential","redirect_uris":["https://shop.test/callback"],"post_logout_redirect_uris":["https://shop.test/"],"identity_providers":["google"],"status":"inactive"}`
	all := "/projects/" + shopNumber + "/applications"
	one := all + "/shop-api"
	settings := []string{"name", "status", "redirect_uris", "post_logout_redirect_uris", "identity_providers"}
	core := &adminCore{
		fields: map[string][]string{
			"POST " + all:                    append([]string{"slug", "protocol", "client_type", "client_secret"}, settings...),
			"PATCH " + one:                   settings,
			"POST " + one + "/rotate-secret": {"client_secret"},
		},
		bodies: map[string]string{
			"POST " + all: application, "GET " + one: application, "PATCH " + one: application,
			"POST " + one + "/rotate-secret": application, "DELETE " + one: "",
		},
	}
	run := newResourceRun(t, &oidcApplicationResource{resourceClient{api: adminClient(t, core)}})
	run.create(applicationPlan("Shop API", 1))
	run.read()
	run.update(applicationPlan("Renamed", 2))
	run.delete()
	run.ok(run.importID(shopNumber + ":shop-api"))
	run.read()
	var model oidcApplicationModel
	run.ok(run.state.Get(t.Context(), &model))
	want := applicationPlan("Shop API", 1)
	want.ClientID, want.Status = types.StringValue("external"), types.StringValue("inactive")
	want.ClientSecret, want.ClientSecretVersion = types.StringNull(), types.Int64Null()
	if !reflect.DeepEqual(model, want) {
		t.Fatalf("imported %v", model)
	}
	sameCalls(t, core.calls, "POST "+all, "GET "+one, "PATCH "+one, "POST "+one+"/rotate-secret", "DELETE "+one, "GET "+one)
}

func TestOIDCApplicationIsNotReplacedUnderItsOldSlug(t *testing.T) {
	change := func(edit func(*oidcApplicationModel)) oidcApplicationModel {
		model := applicationPlan("Shop API", 1)
		edit(&model)
		return model
	}
	for name, test := range map[string]struct {
		plan    oidcApplicationModel
		refused bool
	}{
		"rename":           {change(func(m *oidcApplicationModel) { m.Name = types.StringValue("New") }), false},
		"client type":      {change(func(m *oidcApplicationModel) { m.ClientType = types.StringValue("public") }), true},
		"other project":    {change(func(m *oidcApplicationModel) { m.ProjectNumber = types.StringValue("1000000000000002") }), true},
		"project replaced": {change(func(m *oidcApplicationModel) { m.ProjectNumber = types.StringUnknown() }), true},
		"with a new slug": {change(func(m *oidcApplicationModel) {
			m.ProjectNumber, m.Slug = types.StringUnknown(), types.StringValue("shop-api-2")
		}), false},
	} {
		run := newResourceRun(t, &oidcApplicationResource{})
		run.ok(run.state.Set(t.Context(), applicationPlan("Shop API", 1)))
		plan, _ := run.planned(test.plan)
		resp := resource.ModifyPlanResponse{}
		run.resource.(resource.ResourceWithModifyPlan).ModifyPlan(t.Context(), resource.ModifyPlanRequest{Plan: plan, State: run.state}, &resp)
		if resp.Diagnostics.HasError() != test.refused {
			t.Errorf("%s: %v", name, resp.Diagnostics)
		}
	}
}

func TestServiceAccountIsKnownByProjectAndSlug(t *testing.T) {
	account := `{"project_number":"` + shopNumber + `","slug":"shop-api","enabled":true,"kind":"backend","email":"shop-api@shop.iam.example"}`
	one := "/projects/" + shopNumber + "/service-accounts/shop-api"
	core := &adminCore{
		fields: map[string][]string{"PUT " + one: {"kind"}},
		bodies: map[string]string{"PUT " + one: account, "GET " + one: account, "DELETE " + one: ""},
	}
	run := newResourceRun(t, &applicationServiceAccountResource{resourceClient{api: adminClient(t, core)}})
	model := applicationServiceAccountModel{types.StringValue(shopNumber), types.StringValue("shop-api"), types.StringValue("backend")}
	run.create(model)
	run.update(model)
	run.delete()
	run.ok(run.importID(shopNumber + ":shop-api"))
	run.read()
	if run.attribute("kind") != "backend" {
		t.Fatalf("kind = %q", run.attribute("kind"))
	}
	sameCalls(t, core.calls, "PUT "+one, "PUT "+one, "DELETE "+one, "GET "+one)
}

func TestOrganizationSubscriptionIsKnownByNumbers(t *testing.T) {
	one := "/organizations/" + brandShop
	core := &adminCore{
		fields: map[string][]string{"PATCH " + one: {"project_numbers"}},
		bodies: map[string]string{
			"GET " + one:   `{"organization_number":"` + brandShop + `","slug":"brand","project_numbers":["` + shopNumber + `"]}`,
			"PATCH " + one: `{}`,
		},
	}
	run := newResourceRun(t, &organizationSubscriptionResource{resourceClient{api: adminClient(t, core)}})
	run.ok(run.importID(brandShop + ":" + shopNumber))
	run.read()
	if run.state.Raw.IsNull() {
		t.Fatal("an existing subscription left the state")
	}
	run.delete()
	sameCalls(t, core.calls, "GET "+one, "GET "+one, "PATCH "+one)
}

func TestImportRefusesOtherIdentifiers(t *testing.T) {
	const uuid = "0190f5a8-3c2e-7d4b-9a6f-1e2d3c4b5a69"
	for name, test := range map[string]struct {
		resource resource.Resource
		ids      []string
	}{
		"project":         {&projectResource{}, []string{uuid, "shop", ""}},
		"application":     {&oidcApplicationResource{}, []string{uuid, "shop-api", shopNumber, shopNumber + ":", uuid + ":shop-api", shopNumber + ":a/b"}},
		"service account": {&applicationServiceAccountResource{}, []string{uuid, shopNumber, "shop:shop-api"}},
		"subscription":    {&organizationSubscriptionResource{}, []string{uuid + ":" + uuid, brandShop, brandShop + ":shop"}},
	} {
		for _, id := range test.ids {
			if !newResourceRun(t, test.resource).importID(id).HasError() {
				t.Errorf("%s: %q was accepted", name, id)
			}
		}
	}
}

func TestOrganizationIsFoundBySlugInItsHomeProject(t *testing.T) {
	organization := func(number, home, slug string) string {
		return fmt.Sprintf(`{"organization_number":%q,"home_project_number":%q,"slug":%q,"project_numbers":[]}`, number, home, slug)
	}
	const other = "1000000000000002"
	search := "GET /organizations?page_size=100&"
	core := &adminCore{bodies: map[string]string{
		search + "q=brand": `{"items":[` + organization(brandShop, shopNumber, "brand") + `],"next_page_token":"p2"}`,
		"GET /organizations?page_size=100&page_token=p2&q=brand": `{"items":[` + organization(brandOther, other, "brand") + `],"next_page_token":""}`,
		search + "q=single":  `{"items":[` + organization(brandOther, other, "single-2") + "," + organization(brandShop, shopNumber, "single") + `],"next_page_token":""}`,
		search + "q=missing": `{"items":[],"next_page_token":""}`,
		search + "q=loop":    `{"items":[],"next_page_token":"again"}`,
		"GET /organizations?page_size=100&page_token=again&q=loop": `{"items":[],"next_page_token":"again"}`,
		"GET /organizations?page_size=100":                         `{"items":[` + organization(brandShop, shopNumber, "a") + `],"next_page_token":""}`,
	}}
	source := &organizationDataSource{api: adminClient(t, core)}
	var described datasource.SchemaResponse
	source.Schema(t.Context(), datasource.SchemaRequest{}, &described)
	for name, test := range map[string]struct{ slug, home, number, problem string }{
		"one match":            {"single", "", brandShop, ""},
		"two projects":         {"brand", "", "", "Set home_project_number"},
		"two projects, chosen": {"brand", other, brandOther, ""},
		"one character":        {"a", "", brandShop, ""},
		"other home":           {"single", other, "", "No visible organization"},
		"no match":             {"missing", "", "", "No visible organization"},
		"repeated page":        {"loop", "", "", "repeated a page token"},
	} {
		config := tfsdk.State{Schema: described.Schema}
		home := types.StringNull()
		if test.home != "" {
			home = types.StringValue(test.home)
		}
		if diags := config.Set(t.Context(), organizationDataModel{types.StringNull(), home, types.StringValue(test.slug)}); diags.HasError() {
			t.Fatal(diags)
		}
		resp := datasource.ReadResponse{State: tfsdk.State{Schema: described.Schema}}
		source.Read(t.Context(), datasource.ReadRequest{Config: tfsdk.Config{Schema: config.Schema, Raw: config.Raw}}, &resp)
		if test.problem != "" {
			if !resp.Diagnostics.HasError() || !strings.Contains(resp.Diagnostics[0].Detail(), test.problem) {
				t.Errorf("%s: %v", name, resp.Diagnostics)
			}
			continue
		}
		var found organizationDataModel
		resp.Diagnostics.Append(resp.State.Get(t.Context(), &found)...)
		if resp.Diagnostics.HasError() || found.OrganizationNumber.ValueString() != test.number || found.HomeProjectNumber.IsNull() {
			t.Errorf("%s: %v, %v", name, found, resp.Diagnostics)
		}
	}
}
