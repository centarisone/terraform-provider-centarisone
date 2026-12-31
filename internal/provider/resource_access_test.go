package provider

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/defaults"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func keys(values ...string) types.Set {
	elements := make([]attr.Value, 0, len(values))
	for _, value := range values {
		elements = append(elements, types.StringValue(value))
	}
	return types.SetValueMust(types.StringType, elements)
}

func accepts(t *testing.T, check validator.String, value string) bool {
	var resp validator.StringResponse
	check.ValidateString(t.Context(), validator.StringRequest{ConfigValue: types.StringValue(value)}, &resp)
	return !resp.Diagnostics.HasError()
}

func TestPermissionLifecycle(t *testing.T) {
	permission := func(description string) string {
		return `{"project_number":"` + shopNumber + `","key":"product.read","description":"` + description + `","builtin":false}`
	}
	all := "/projects/" + shopNumber + "/permissions"
	one := all + "/product.read"
	core := &adminCore{
		fields: map[string][]string{"POST " + all: {"key", "description"}, "PATCH " + one: {"description"}},
		bodies: map[string]string{"POST " + all: permission("Read"), "GET " + one: permission("By hand"), "PATCH " + one: permission("Read products"), "DELETE " + one: ""},
	}
	run := newResourceRun(t, &permissionResource{resourceClient{api: adminClient(t, core)}})
	model := func(description string) permissionModel {
		return permissionModel{types.StringValue(shopNumber), types.StringValue("product.read"), types.StringValue(description)}
	}
	is := func(want permissionModel) {
		t.Helper()
		var got permissionModel
		run.ok(run.state.Get(t.Context(), &got))
		if got != want {
			t.Fatalf("state = %v", got)
		}
	}
	run.ok(run.create(model("Read")))
	is(model("Read"))
	run.ok(run.read())
	is(model("By hand"))
	run.ok(run.update(model("Read products")))
	is(model("Read products"))
	run.ok(run.delete())
	run.ok(run.importID(shopNumber + ":product.read"))
	run.ok(run.read())
	is(model("By hand"))
	delete(core.bodies, "GET "+one)
	delete(core.bodies, "DELETE "+one)
	run.ok(run.delete())
	run.ok(run.read())
	if !run.state.Raw.IsNull() {
		t.Fatal("a removed permission stays in the state")
	}
	sameCalls(t, core.calls, "POST "+all, "GET "+one, "PATCH "+one, "DELETE "+one, "GET "+one, "DELETE "+one, "GET "+one)
}

func roleModelOf(name, description string, permissions types.Set) roleModel {
	return roleModel{types.StringValue(shopNumber), types.StringValue("store_manager"), types.StringValue(name), types.StringValue(description), permissions}
}

func TestRoleLifecycle(t *testing.T) {
	role := func(name, permissions string) string {
		return `{"project_number":"` + shopNumber + `","organization_number":null,"key":"store_manager","name":"` + name + `","description":"","permissions":` + permissions + `,"builtin":false}`
	}
	all := "/projects/" + shopNumber + "/roles"
	one := all + "/store_manager"
	core := &adminCore{
		fields: map[string][]string{"POST " + all: {"key", "name", "description", "permissions"}, "PATCH " + one: {"name", "description", "permissions"}},
		bodies: map[string]string{"POST " + all: role("Manager", `["product.read","stock.write"]`), "GET " + one: role("Manager", `["*"]`), "PATCH " + one: role("Boss", `[]`), "DELETE " + one: ""},
	}
	run := newResourceRun(t, &roleResource{resourceClient{api: adminClient(t, core)}})
	is := func(want roleModel) {
		t.Helper()
		var got roleModel
		run.ok(run.state.Get(t.Context(), &got))
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("state = %v", got)
		}
	}
	run.ok(run.create(roleModelOf("Manager", "", keys("product.read", "stock.write"))))
	is(roleModelOf("Manager", "", keys("product.read", "stock.write")))
	run.ok(run.read())
	is(roleModelOf("Manager", "", keys("*")))
	run.ok(run.update(roleModelOf("Boss", "", keys())))
	is(roleModelOf("Boss", "", keys()))
	run.ok(run.delete())
	run.ok(run.importID(shopNumber + ":store_manager"))
	run.ok(run.read())
	is(roleModelOf("Manager", "", keys("*")))
	delete(core.bodies, "GET "+one)
	delete(core.bodies, "DELETE "+one)
	run.ok(run.delete())
	run.ok(run.read())
	if !run.state.Raw.IsNull() {
		t.Fatal("a removed role stays in the state")
	}
	sameCalls(t, core.calls, "POST "+all, "GET "+one, "PATCH "+one, "DELETE "+one, "GET "+one, "DELETE "+one, "GET "+one)
}

func TestRoleSendsAnEmptyListAndNotNull(t *testing.T) {
	var sent any
	run := newResourceRun(t, &roleResource{resourceClient{api: recording{func(input any) { sent = input }}}})
	run.create(roleModelOf("Manager", "", keys()))
	if permissions := sent.(map[string]any)["permissions"].([]string); permissions == nil || len(permissions) != 0 {
		t.Fatalf("sent = %v", sent)
	}
}

func TestAccessShowsRefusalsAndLostAnswers(t *testing.T) {
	answer := func(status int, body string) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if req.URL.Path == "/oauth/v2/token" {
				_, _ = w.Write([]byte(`{"access_token":"test-only","expires_in":3600}`))
				return
			}
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		})
	}
	permission := permissionModel{types.StringValue(shopNumber), types.StringValue("product.read"), types.StringValue("")}
	lost := answer(http.StatusInternalServerError, "")

	permissions := newResourceRun(t, &permissionResource{resourceClient{api: adminClient(t, lost)}})
	if diags := permissions.create(permission); !diags.HasError() || !strings.Contains(diags[0].Detail(), "import it with "+shopNumber+":product.read") {
		t.Errorf("permission: %v", diags)
	}
	roles := newResourceRun(t, &roleResource{resourceClient{api: adminClient(t, lost)}})
	if diags := roles.create(roleModelOf("Manager", "", keys())); !diags.HasError() || !strings.Contains(diags[0].Detail(), "import it with "+shopNumber+":store_manager") {
		t.Errorf("role: %v", diags)
	}
	policies := newResourceRun(t, &policyResource{resourceClient{api: adminClient(t, lost)}})
	if diags := policies.create(policyOf("Office hours", "deny", officeHours, "active", "*")); !diags.HasError() || !strings.Contains(diags[0].Detail(), "import it with "+shopNumber+":office-hours") {
		t.Errorf("policy: %v", diags)
	}

	kept := answer(http.StatusForbidden, `{"code":"forbidden"}`)
	refused := newResourceRun(t, &permissionResource{resourceClient{api: adminClient(t, kept)}})
	refused.ok(refused.state.Set(t.Context(), permission))
	if diags := refused.delete(); !diags.HasError() || strings.Contains(diags[0].Detail(), inUseHint) {
		t.Errorf("permission refused: %v", diags)
	}

	inUse := answer(http.StatusUnprocessableEntity, `{"code":"permission_in_use","message":"The permission is still used by a role or policy."}`)
	used := newResourceRun(t, &permissionResource{resourceClient{api: adminClient(t, inUse)}})
	used.ok(used.state.Set(t.Context(), permission))
	if diags := used.delete(); !diags.HasError() || !strings.Contains(diags[0].Detail(), "permission_in_use") || !strings.Contains(diags[0].Detail(), "\n\n"+inUseHint) {
		t.Errorf("permission in use: %v", diags)
	}
}

func TestAccessKeysAreCheckedInThePlan(t *testing.T) {
	const uuid = "a190f5a83c2e7d4b9a6f1e2d3c4b5a69"
	for key, valid := range map[string]bool{
		"product.read": true, "stock.transfer_out": true, "a1": true, strings.Repeat("a", 100): true,
		"": false, "Product.read": false, "product.": false, "1a": false, "product.1a": false, "a-b": false, "*": false,
		uuid: false, "product.read\n": false, strings.Repeat("a", 101): false,
	} {
		if accepts(t, permissionKeyValidator[0], key) != valid {
			t.Errorf("permission key %q", key)
		}
		if key != "*" && accepts(t, grantValidator, key) != valid {
			t.Errorf("permission %q of a role", key)
		}
	}
	if !accepts(t, grantValidator, "*") {
		t.Error("a role can hold every permission")
	}
	for key, valid := range map[string]bool{
		"owner": true, "store_manager": true, "kitchen-staff": true, "2nd": true, strings.Repeat("a", 100): true,
		"": false, "Owner": false, "a--b": false, "a_": false, "a.b": false, uuid: false, strings.Repeat("a", 101): false,
	} {
		if accepts(t, roleKeyValidator[0], key) != valid {
			t.Errorf("role key %q", key)
		}
	}
	for text, valid := range map[string]bool{
		"": true, "Read products": true, strings.Repeat("é", 500): true,
		" x": false, "x ": false, strings.Repeat("a", 501): false,
	} {
		if accepts(t, descriptionValidator[0], text) != valid {
			t.Errorf("description %q", text)
		}
	}
}

func TestAccessSchema(t *testing.T) {
	for name, test := range map[string]struct {
		resource resource.Resource
		replaces []string
		inPlace  []string
	}{
		"permission": {&permissionResource{}, []string{"project_number", "key"}, []string{"description"}},
		"role":       {&roleResource{}, []string{"project_number", "key"}, []string{"name", "description"}},
		"group":      {&groupResource{}, []string{"organization_number", "key"}, []string{"name"}},
	} {
		attributes := newResourceRun(t, test.resource).state.Schema.(schema.Schema).Attributes
		check := func(attribute string, replaces bool) {
			found := attributes[attribute].(schema.StringAttribute)
			if (len(found.PlanModifiers) == 1) != replaces {
				t.Errorf("%s: %s replaces: %t", name, attribute, !replaces)
			}
			if len(found.Validators) != 1 || accepts(t, found.Validators[0], " x") {
				t.Errorf("%s: %s is not checked", name, attribute)
			}
		}
		for _, attribute := range test.replaces {
			check(attribute, true)
		}
		for _, attribute := range test.inPlace {
			check(attribute, false)
		}
	}

	roles := newResourceRun(t, &groupResource{}).state.Schema.(schema.Schema).Attributes["roles"].(schema.SetNestedAttribute)
	for name, attribute := range roles.NestedObject.Attributes {
		if checks := attribute.(schema.StringAttribute).Validators; len(checks) != 1 || accepts(t, checks[0], "x y") {
			t.Errorf("group: %s of a role is not checked", name)
		}
	}

	permissions := newResourceRun(t, &roleResource{}).state.Schema.(schema.Schema).Attributes["permissions"].(schema.SetAttribute)
	for key, valid := range map[string]bool{"product.read": true, "*": true, "Product": false} {
		var resp validator.SetResponse
		permissions.Validators[0].ValidateSet(t.Context(), validator.SetRequest{ConfigValue: keys(key)}, &resp)
		if resp.Diagnostics.HasError() == valid {
			t.Errorf("role: permission %q: %v", key, resp.Diagnostics)
		}
	}
}

func TestAccessDefaultsGiveNothing(t *testing.T) {
	attribute := func(r resource.Resource, name string) schema.Attribute {
		return newResourceRun(t, r).state.Schema.(schema.Schema).Attributes[name]
	}
	text := func(r resource.Resource, name string) string {
		var resp defaults.StringResponse
		attribute(r, name).(schema.StringAttribute).Default.DefaultString(t.Context(), defaults.StringRequest{}, &resp)
		return resp.PlanValue.String()
	}
	for name, r := range map[string]resource.Resource{"permission": &permissionResource{}, "role": &roleResource{}, "policy": &policyResource{}} {
		if got := text(r, "description"); got != `""` {
			t.Errorf("%s: description = %s", name, got)
		}
	}
	if got := text(&policyResource{}, "status"); got != `"active"` {
		t.Errorf("status of a policy = %s", got)
	}
	var none defaults.SetResponse
	attribute(&roleResource{}, "permissions").(schema.SetAttribute).Default.DefaultSet(t.Context(), defaults.SetRequest{}, &none)
	if !none.PlanValue.Equal(keys()) {
		t.Errorf("permissions of a role = %v", none.PlanValue)
	}
	attribute(&groupResource{}, "roles").(schema.SetNestedAttribute).Default.DefaultSet(t.Context(), defaults.SetRequest{}, &none)
	if !none.PlanValue.Equal(groupRoles()) {
		t.Errorf("roles of a group = %v", none.PlanValue)
	}
}

type incomplete struct{}

func (incomplete) Do(context.Context, string, string, any, any) error { return nil }

func TestAccessRefusesAnIncompleteAnswer(t *testing.T) {
	api := resourceClient{api: incomplete{}}
	for name, test := range map[string]struct {
		resource resource.Resource
		model    any
	}{
		"permission": {&permissionResource{api}, permissionModel{types.StringValue(shopNumber), types.StringValue("a"), types.StringValue("A")}},
		"role":       {&roleResource{api}, roleModelOf("Manager", "", keys("*"))},
		"policy":     {&policyResource{api}, policyOf("Hours", "deny", "true", "active", "*")},
		"group":      {&groupResource{api}, groupOf("Cashiers", "cashier")},
	} {
		run := newResourceRun(t, test.resource)
		run.ok(run.create(test.model))
		wanted, _ := run.planned(test.model)
		if !run.read().HasError() || !run.state.Raw.Equal(wanted.Raw) {
			t.Errorf("%s: state = %s", name, run.state.Raw)
		}
	}
	group := newResourceRun(t, &groupResource{api})
	group.ok(group.state.Set(t.Context(), groupOf("Cashiers", "cashier")))
	if !group.update(groupOf("Cashiers")).HasError() {
		t.Error("the roles of a group change without a look at their conditions")
	}
}

func TestAccessImportTakesEveryKey(t *testing.T) {
	for id, r := range map[string]resource.Resource{
		shopNumber + ":stock.transfer_out": &permissionResource{}, shopNumber + ":store_manager": &roleResource{},
		shopNumber + ":office_hours": &policyResource{}, brandShop + ":night_shift": &groupResource{},
	} {
		run := newResourceRun(t, r)
		run.ok(run.importID(id))
		if _, key, _ := strings.Cut(id, ":"); run.attribute("key") != key {
			t.Errorf("%s: key = %q", id, run.attribute("key"))
		}
	}
}

func TestAccessKeepsTheStateWhenARequestFails(t *testing.T) {
	broken := resourceClient{api: failing{errors.New("refused")}}
	for name, test := range map[string]struct {
		resource     resource.Resource
		state, other any
	}{
		"permission": {&permissionResource{broken}, permissionModel{types.StringValue(shopNumber), types.StringValue("a"), types.StringValue("")}, permissionModel{types.StringValue(shopNumber), types.StringValue("a"), types.StringValue("new")}},
		"role":       {&roleResource{broken}, roleModelOf("Manager", "", keys()), roleModelOf("Boss", "", keys())},
		"group":      {&groupResource{broken}, groupOf("Cashiers", "cashier"), groupOf("Cashiers")},
	} {
		run := newResourceRun(t, test.resource)
		run.ok(run.state.Set(t.Context(), test.state))
		before := run.state.Raw.String()
		if !run.read().HasError() || !run.update(test.other).HasError() || !run.delete().HasError() {
			t.Errorf("%s: a failure is not shown", name)
		}
		if run.state.Raw.String() != before {
			t.Errorf("%s: state = %s", name, run.state.Raw)
		}
	}
}
