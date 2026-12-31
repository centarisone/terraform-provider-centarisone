package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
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
	run.ok(run.create(projectModel{types.StringUnknown(), types.StringValue("shop"), types.StringValue("Shop"), types.StringValue("active")}))
	if run.attribute("project_number") != shopNumber {
		t.Fatalf("project_number = %q", run.attribute("project_number"))
	}
	run.ok(run.read())
	run.ok(run.update(projectModel{types.StringValue(shopNumber), types.StringValue("shop"), types.StringValue("Shop"), types.StringValue("active")}))
	run.ok(run.delete())
	run.ok(run.importID(shopNumber))
	run.ok(run.read())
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
		LogoutURI:         types.StringValue("https://shop.test/logout"), LogoutNeedsSession: types.BoolValue(true),
		EmailSenderName: types.StringValue("Shop"), EmailSenderAddress: types.StringValue("hello@shop.test"),
		ClientSecret: types.StringValue("test-only"), ClientSecretVersion: types.Int64Value(version),
	}
}

func TestOIDCApplicationIsKnownByProjectAndSlug(t *testing.T) {
	application := `{"project_number":"` + shopNumber + `","slug":"shop-api","name":"Shop API","protocol":"oidc","client_id":"external",` +
		`"client_type":"confidential","redirect_uris":["https://shop.test/callback"],"post_logout_redirect_uris":["https://shop.test/"],"identity_providers":["google"],"status":"inactive","backchannel_logout_uri":"https://shop.test/logout","backchannel_logout_session_required":true,"email_sender_name":"Shop","email_sender_address":"hello@shop.test"}`
	all := "/projects/" + shopNumber + "/applications"
	one := all + "/shop-api"
	settings := []string{"name", "status", "redirect_uris", "post_logout_redirect_uris", "identity_providers", "backchannel_logout_uri", "backchannel_logout_session_required", "email_sender_name", "email_sender_address"}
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
	run.ok(run.create(applicationPlan("Shop API", 1)))
	run.ok(run.read())
	run.ok(run.update(applicationPlan("Renamed", 2)))
	run.ok(run.delete())
	run.ok(run.importID(shopNumber + ":shop-api"))
	run.ok(run.read())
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

func TestOIDCApplicationClearsWhatIsLeftOut(t *testing.T) {
	var sent map[string]any
	run := newResourceRun(t, &oidcApplicationResource{resourceClient{api: adminClient(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/oauth/v2/token" {
			fmt.Fprint(w, `{"access_token":"test-only","expires_in":3600}`)
			return
		}
		_ = json.NewDecoder(req.Body).Decode(&sent)
		fmt.Fprint(w, `{"data":{"protocol":"oidc","backchannel_logout_uri":null,"backchannel_logout_session_required":false}}`)
	}))}})
	run.ok(run.state.Set(t.Context(), applicationPlan("Shop API", 1)))
	cleared := applicationPlan("Shop API", 1)
	cleared.LogoutURI, cleared.LogoutNeedsSession = types.StringNull(), types.BoolValue(false)
	cleared.EmailSenderName, cleared.EmailSenderAddress = types.StringNull(), types.StringNull()
	run.ok(run.update(cleared))
	if value, found := sent["backchannel_logout_uri"]; !found || value != nil || sent["backchannel_logout_session_required"] != false {
		t.Fatalf("sent %v", sent)
	}
	for _, name := range []string{"email_sender_name", "email_sender_address"} {
		if value, found := sent[name]; !found || value != nil {
			t.Errorf("%s: sent %v", name, value)
		}
	}
	for _, name := range []string{"backchannel_logout_uri", "email_sender_name", "email_sender_address"} {
		var value types.String
		run.ok(run.state.GetAttribute(t.Context(), path.Root(name), &value))
		if !value.IsNull() {
			t.Errorf("the state keeps %s = %v", name, value)
		}
	}
}

func TestOIDCApplicationSendsAChangeOfOneSetting(t *testing.T) {
	for name, change := range map[string]func(*oidcApplicationModel){
		"address":        func(m *oidcApplicationModel) { m.LogoutURI = types.StringValue("https://shop.test/other") },
		"session":        func(m *oidcApplicationModel) { m.LogoutNeedsSession = types.BoolValue(false) },
		"sender name":    func(m *oidcApplicationModel) { m.EmailSenderName = types.StringNull() },
		"sender address": func(m *oidcApplicationModel) { m.EmailSenderAddress = types.StringValue("other@shop.test") },
	} {
		patches := 0
		run := newResourceRun(t, &oidcApplicationResource{resourceClient{api: adminClient(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if req.URL.Path == "/oauth/v2/token" {
				fmt.Fprint(w, `{"access_token":"test-only","expires_in":3600}`)
				return
			}
			patches++
			fmt.Fprint(w, `{"data":{"protocol":"oidc"}}`)
		}))}})
		run.ok(run.state.Set(t.Context(), applicationPlan("Shop API", 1)))
		plan := applicationPlan("Shop API", 1)
		change(&plan)
		run.ok(run.update(plan))
		if patches != 1 {
			t.Errorf("%s: %d writes", name, patches)
		}
	}
}

type failing struct{ err error }

func (f failing) Do(context.Context, string, string, any, any) error { return f.err }

type recording struct{ see func(any) }

func (r recording) Do(_ context.Context, _, _ string, input, _ any) error {
	r.see(input)
	return nil
}

func TestCreateWithoutAnAnswerTellsHowToImport(t *testing.T) {
	unconfirmed := adminClient(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/oauth/v2/token" {
			fmt.Fprint(w, `{"access_token":"test-only","expires_in":3600}`)
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
	}))
	for hint, api := range map[string]adminAPI{"import it with " + shopNumber + ":shop-api": unconfirmed, "": failing{errors.New("refused")}} {
		run := newResourceRun(t, &oidcApplicationResource{resourceClient{api: api}})
		diags := run.create(applicationPlan("Shop API", 1))
		if !diags.HasError() || !strings.Contains(diags[0].Detail(), hint) || (hint == "" && strings.Contains(diags[0].Detail(), "import")) || !run.state.Raw.IsNull() {
			t.Errorf("diagnostics: %v", diags)
		}
	}
	rotated := newResourceRun(t, &oidcApplicationResource{resourceClient{api: unconfirmed}})
	rotated.ok(rotated.state.Set(t.Context(), applicationPlan("Shop API", 1)))
	diags := rotated.update(applicationPlan("Shop API", 2))
	var version types.Int64
	rotated.ok(rotated.state.GetAttribute(t.Context(), path.Root("client_secret_version"), &version))
	if !diags.HasError() || !strings.Contains(diags[0].Detail(), "may already use the new secret") || version.ValueInt64() != 1 {
		t.Errorf("rotation: %v, version %v", diags, version)
	}
	project := newResourceRun(t, &projectResource{resourceClient{api: unconfirmed}})
	diags = project.create(projectModel{types.StringUnknown(), types.StringValue("shop"), types.StringValue("Shop"), types.StringValue("active")})
	if !diags.HasError() || !strings.Contains(diags[0].Detail(), "import it with its project number") {
		t.Errorf("project: %v", diags)
	}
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
		if diags := run.modifyPlan(test.plan); diags.HasError() != test.refused {
			t.Errorf("%s: %v", name, diags)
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
	run.ok(run.create(model))
	run.ok(run.update(model))
	run.ok(run.delete())
	run.ok(run.importID(shopNumber + ":shop-api"))
	run.ok(run.read())
	if run.attribute("kind") != "backend" {
		t.Fatalf("kind = %q", run.attribute("kind"))
	}
	sameCalls(t, core.calls, "PUT "+one, "PUT "+one, "DELETE "+one, "GET "+one)
}

func TestSlugIsNotAUUID(t *testing.T) {
	for slug, valid := range map[string]bool{
		"shop-api": true,
		"0190f5a8": true,
		"0190f5a8-3c2e-7d4b-9a6f-1e2d3c4b5a69-api": true,
		"0190f5a8-3c2e-7d4b-9a6f-1e2d3c4b5a69":     false,
		"0190f5a83c2e7d4b9a6f1e2d3c4b5a69":         false,
		"Shop":                                     false,
		"shop--api":                                false,
		strings.Repeat("a", 100):                   true,
		strings.Repeat("a", 101):                   false,
	} {
		var resp validator.StringResponse
		slugValidator[0].ValidateString(t.Context(), validator.StringRequest{ConfigValue: types.StringValue(slug)}, &resp)
		if resp.Diagnostics.HasError() == valid {
			t.Errorf("%q: %v", slug, resp.Diagnostics)
		}
	}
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
	run.ok(run.read())
	if run.state.Raw.IsNull() {
		t.Fatal("an existing subscription left the state")
	}
	run.ok(run.delete())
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
		"permission":      {&permissionResource{}, []string{"", "product.read", shopNumber, shopNumber + ":", shopNumber + ":Product", shopNumber + ":a/b", uuid + ":product.read"}},
		"role":            {&roleResource{}, []string{"", "owner", shopNumber + ":", shopNumber + ":a.b", shopNumber + ":" + uuid, "shop:owner"}},
		"policy":          {&policyResource{}, []string{"", "office-hours", shopNumber + ":", shopNumber + ":Office", "shop:office-hours"}},
		"group":           {&groupResource{}, []string{"", "cashiers", brandShop + ":", brandShop + ":Cashiers", "brand:cashiers"}},
		"subscription":    {&organizationSubscriptionResource{}, []string{uuid + ":" + uuid, brandShop, brandShop + ":shop", "brand:" + shopNumber}},
	} {
		for _, id := range test.ids {
			if !newResourceRun(t, test.resource).importID(id).HasError() {
				t.Errorf("%s: %q was accepted", name, id)
			}
		}
	}
}

func TestOrganizationIsFoundByItsSlug(t *testing.T) {
	organization := func(number, slug string) string {
		return fmt.Sprintf(`{"organization_number":%q,"slug":%q,"project_numbers":[]}`, number, slug)
	}
	search := "GET /organizations?page_size=100&"
	core := &adminCore{bodies: map[string]string{
		search + "q=brand": `{"items":[` + organization(brandShop, "brand-2") + `],"next_page_token":"p2"}`,
		"GET /organizations?page_size=100&page_token=p2&q=brand": `{"items":[` + organization(brandOther, "brand") + `],"next_page_token":""}`,
		search + "q=single": `{"items":[` + organization(brandOther, "single-2") + "," + organization(brandShop, "single") + `],"next_page_token":""}`,
		search + "q=twice":  `{"items":[` + organization(brandShop, "twice") + `],"next_page_token":"p2"}`,
		"GET /organizations?page_size=100&page_token=p2&q=twice": `{"items":[` + organization(brandOther, "twice") + `],"next_page_token":""}`,
		search + "q=missing": `{"items":[],"next_page_token":""}`,
		search + "q=loop":    `{"items":[],"next_page_token":"again"}`,
		"GET /organizations?page_size=100&page_token=again&q=loop": `{"items":[],"next_page_token":"again"}`,
		"GET /organizations?page_size=100":                         `{"items":[` + organization(brandShop, "a") + `],"next_page_token":""}`,
	}}
	source := &organizationDataSource{api: adminClient(t, core)}
	var described datasource.SchemaResponse
	source.Schema(t.Context(), datasource.SchemaRequest{}, &described)
	for name, test := range map[string]struct{ slug, number, problem string }{
		"longer slug beside it": {"single", brandShop, ""},
		"on the second page":    {"brand", brandOther, ""},
		"one character":         {"a", brandShop, ""},
		"no match":              {"missing", "", "No visible organization"},
		"two with one slug":     {"twice", "", "More than one organization"},
		"repeated page":         {"loop", "", "repeated a page token"},
	} {
		config := tfsdk.State{Schema: described.Schema}
		if diags := config.Set(t.Context(), organizationDataModel{types.StringNull(), types.StringValue(test.slug)}); diags.HasError() {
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
		if resp.Diagnostics.HasError() || found.OrganizationNumber.ValueString() != test.number {
			t.Errorf("%s: %v, %v", name, found, resp.Diagnostics)
		}
	}
}
