package provider

import (
	"errors"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

const officeHours = "now.getHours('Asia/Jakarta') < 17 && resource.type == 'till'"

func policyOf(name, effect, condition, status string, permissions ...string) policyModel {
	return policyModel{
		ProjectNumber: types.StringValue(shopNumber), Key: types.StringValue("office-hours"), Name: types.StringValue(name),
		Description: types.StringValue(""), Effect: types.StringValue(effect), Permissions: keys(permissions...),
		Condition: types.StringValue(condition), Status: types.StringValue(status),
	}
}

func (run *resourceRun) isPolicy(want policyModel) {
	run.t.Helper()
	wanted, _ := run.planned(want)
	if !run.state.Raw.Equal(wanted.Raw) {
		run.t.Fatalf("state = %s", run.state.Raw)
	}
}

func TestPolicyLifecycle(t *testing.T) {
	policy := func(name, effect, condition, status, permissions string) string {
		return `{"project_number":"` + shopNumber + `","organization_number":null,"key":"office-hours","name":"` + name + `","description":"","effect":"` + effect +
			`","permissions":` + permissions + `,"condition":"` + condition + `","groups":[],"status":"` + status + `","builtin":false}`
	}
	all := "/projects/" + shopNumber + "/policies"
	one := all + "/office-hours"
	settings := []string{"name", "description", "effect", "permissions", "condition", "status"}
	core := &adminCore{
		fields: map[string][]string{"POST " + all: append([]string{"key"}, settings...), "PATCH " + one: settings},
		bodies: map[string]string{
			"POST " + all:   policy("Office hours", "deny", officeHours, "active", `["product.write","product.read"]`),
			"GET " + one:    policy("By hand", "allow", "true", "inactive", `["*"]`),
			"PATCH " + one:  policy("Hours", "deny", "false", "active", `["product.write"]`),
			"DELETE " + one: "",
		},
	}
	run := newResourceRun(t, &policyResource{resourceClient{api: adminClient(t, core)}})
	created := policyOf("Office hours", "deny", officeHours, "active", "product.read", "product.write")
	run.ok(run.create(created))
	if got := run.attribute("condition"); got != officeHours {
		t.Fatalf("condition = %q", got)
	}
	run.ok(run.read())
	run.isPolicy(policyOf("By hand", "allow", "true", "inactive", "*"))
	run.ok(run.update(policyOf("Hours", "deny", "false", "active", "product.write")))
	run.isPolicy(policyOf("Hours", "deny", "false", "active", "product.write"))
	run.ok(run.delete())
	run.ok(run.importID(shopNumber + ":office-hours"))
	run.ok(run.read())
	run.isPolicy(policyOf("By hand", "allow", "true", "inactive", "*"))
	delete(core.bodies, "GET "+one)
	delete(core.bodies, "DELETE "+one)
	run.ok(run.delete())
	run.ok(run.read())
	if !run.state.Raw.IsNull() {
		t.Fatal("a removed policy stays in the state")
	}
	sameCalls(t, core.calls, "POST "+all, "GET "+one, "PATCH "+one, "DELETE "+one, "GET "+one, "DELETE "+one, "GET "+one)
}

func TestPolicySendsItsValues(t *testing.T) {
	var sent map[string]any
	run := newResourceRun(t, &policyResource{resourceClient{api: recording{func(input any) { sent = input.(map[string]any) }}}})
	policy := policyOf("Office hours", "deny", officeHours, "inactive", "product.write")
	policy.Description = types.StringValue("Only by day")
	run.create(policy)
	for field, want := range map[string]string{"description": "Only by day", "key": "office-hours", "name": "Office hours", "effect": "deny", "condition": officeHours, "status": "inactive"} {
		if sent[field] != want {
			t.Errorf("%s = %v", field, sent[field])
		}
	}
	if permissions := sent["permissions"].([]string); len(permissions) != 1 || permissions[0] != "product.write" {
		t.Errorf("permissions = %v", permissions)
	}
}

func TestPolicyKeepsTheStateWhenARequestFails(t *testing.T) {
	run := newResourceRun(t, &policyResource{resourceClient{api: failing{errors.New("refused")}}})
	before := policyOf("Hours", "deny", "true", "active", "*")
	if !run.create(before).HasError() || !run.state.Raw.IsNull() {
		t.Error("a failed create is not shown")
	}
	run.ok(run.state.Set(t.Context(), before))
	if !run.read().HasError() || !run.update(policyOf("Hours", "allow", "true", "active", "*")).HasError() || !run.delete().HasError() {
		t.Error("a failure is not shown")
	}
	run.isPolicy(before)
}

func TestPolicySchema(t *testing.T) {
	attributes := newResourceRun(t, &policyResource{}).state.Schema.(schema.Schema).Attributes
	for name, test := range map[string]struct {
		replaces     bool
		good, refuse string
	}{
		"project_number": {true, shopNumber, "1"},
		"key":            {true, "office-hours", "Office"},
		"name":           {false, "Office hours", " x"},
		"description":    {false, "", " x"},
		"effect":         {false, "deny", "block"},
		"condition":      {false, strings.Repeat("é", 2000), strings.Repeat("a", 2001)},
		"status":         {false, "inactive", "off"},
	} {
		attribute := attributes[name].(schema.StringAttribute)
		if (len(attribute.PlanModifiers) == 1) != test.replaces {
			t.Errorf("%s replaces: %t", name, !test.replaces)
		}
		if check := attribute.Validators[0]; !accepts(t, check, test.good) || accepts(t, check, test.refuse) {
			t.Errorf("%s is not checked", name)
		}
	}
	if accepts(t, attributes["condition"].(schema.StringAttribute).Validators[0], " \n") {
		t.Error("an empty condition is accepted")
	}
	permissions := attributes["permissions"].(schema.SetAttribute)
	for name, test := range map[string]struct {
		value types.Set
		valid bool
	}{
		"one": {keys("product.read"), true}, "all": {keys("*"), true}, "none": {keys(), false}, "wrong": {keys("Product"), false},
		"null":          {types.SetValueMust(types.StringType, []attr.Value{types.StringNull()}), false},
		"not known yet": {types.SetUnknown(types.StringType), true},
	} {
		var resp validator.SetResponse
		permissions.Validators[0].ValidateSet(t.Context(), validator.SetRequest{ConfigValue: test.value}, &resp)
		if resp.Diagnostics.HasError() == test.valid {
			t.Errorf("permissions, %s: %v", name, resp.Diagnostics)
		}
	}
}
