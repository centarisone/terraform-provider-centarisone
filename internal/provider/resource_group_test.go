package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

const groupPath = "/api/v1/organizations/" + brandShop + "/groups"

// groupCore answers as the groups of one organization, with more than the provider needs.
type groupCore struct {
	name, roles string
	refuseRoles bool
	writes      []string
}

func (core *groupCore) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if req.URL.Path == "/oauth/v2/token" {
		fmt.Fprint(w, `{"access_token":"test-only","expires_in":3600}`)
		return
	}
	body, _ := io.ReadAll(req.Body)
	if req.Method != http.MethodGet {
		core.writes = append(core.writes, strings.TrimSpace(req.Method+" "+strings.TrimPrefix(req.URL.Path, groupPath)+" "+string(body)))
	}
	var input struct {
		Name  string
		Roles json.RawMessage
	}
	_ = json.Unmarshal(body, &input)
	switch call := req.Method + " " + strings.TrimPrefix(req.URL.Path, groupPath); {
	case call == "POST ":
		core.name, core.roles = input.Name, string(input.Roles)
	case core.name == "":
		w.WriteHeader(http.StatusNotFound)
		return
	case call == "PATCH /cashiers":
		core.name = input.Name
	case call == "PUT /cashiers/roles" && core.refuseRoles:
		w.WriteHeader(http.StatusUnprocessableEntity)
		fmt.Fprint(w, `{"code":"role_not_available","message":"The organization cannot use the role."}`)
		return
	case call == "PUT /cashiers/roles":
		core.roles = string(input.Roles)
	case call == "DELETE /cashiers":
		core.name = ""
		w.WriteHeader(http.StatusNoContent)
		return
	case call != "GET /cashiers":
		w.WriteHeader(http.StatusNotFound)
		return
	}
	fmt.Fprintf(w, `{"data":{"organization_number":%q,"key":"cashiers","name":%q,"roles":%s,"policies":[],"member_count":3,"members":[{"email":"person@shop.test"}]}}`, brandShop, core.name, core.roles)
}

func groupRoles(roles ...string) types.Set {
	elements := make([]attr.Value, 0, len(roles))
	for _, role := range roles {
		elements = append(elements, types.ObjectValueMust(groupRoleType.AttrTypes, map[string]attr.Value{
			"project_number": types.StringValue(shopNumber), "role_key": types.StringValue(role),
		}))
	}
	return types.SetValueMust(groupRoleType, elements)
}

func groupOf(name string, roles ...string) groupModel {
	return groupModel{types.StringValue(brandShop), types.StringValue("cashiers"), types.StringValue(name), groupRoles(roles...)}
}

type groupRun struct{ *resourceRun }

func newGroupRun(t *testing.T, core *groupCore) groupRun {
	return groupRun{newResourceRun(t, &groupResource{resourceClient{api: adminClient(t, core)}})}
}

func (run groupRun) is(want groupModel) {
	run.t.Helper()
	var got groupModel
	run.ok(run.state.Get(run.t.Context(), &got))
	same := got.OrganizationNumber.Equal(want.OrganizationNumber) && got.Key.Equal(want.Key) && got.Name.Equal(want.Name)
	if !same || !got.Roles.Equal(want.Roles) {
		run.t.Fatalf("state = %v", got)
	}
}

func TestGroupLifecycle(t *testing.T) {
	core := &groupCore{}
	run := newGroupRun(t, core)
	run.ok(run.create(groupOf("Cashiers", "cashier")))
	run.is(groupOf("Cashiers", "cashier"))
	if strings.Contains(run.state.Raw.String(), "person@shop.test") {
		t.Fatal("the state holds a person")
	}

	core.roles = `[{"project_number":"` + shopNumber + `","role_key":"cashier","role_name":"Cashier"},{"project_number":"` + shopNumber + `","role_key":"by-hand","role_name":"By hand"}]`
	run.ok(run.read())
	run.is(groupOf("Cashiers", "by-hand", "cashier"))

	run.ok(run.update(groupOf("Cashiers", "cashier")))
	run.ok(run.update(groupOf("Tills", "cashier")))
	run.ok(run.update(groupOf("Tills")))
	run.is(groupOf("Tills"))

	run.ok(run.importID(brandShop + ":cashiers"))
	run.ok(run.read())
	run.is(groupOf("Tills"))
	for range 2 {
		run.ok(run.delete())
	}
	run.ok(run.read())
	if !run.state.Raw.IsNull() {
		t.Fatal("a removed group stays in the state")
	}

	cashier := `[{"project_number":"` + shopNumber + `","role_key":"cashier"}]`
	want := []string{
		`POST  {"key":"cashiers","name":"Cashiers","roles":` + cashier + `}`,
		`PUT /cashiers/roles {"roles":` + cashier + `}`,
		`PATCH /cashiers {"name":"Tills"}`,
		`PUT /cashiers/roles {"roles":[]}`,
		"DELETE /cashiers", "DELETE /cashiers",
	}
	if !slices.Equal(core.writes, want) {
		t.Fatalf("writes = %q", core.writes)
	}
}

func TestGroupKeepsTheConditionOfARole(t *testing.T) {
	const limited = `[{"project_number":"` + shopNumber + `","role_key":"cashier","role_name":"Cashier","condition":"resource.store == 1"}]`
	core := &groupCore{name: "Cashiers", roles: limited}
	run := newGroupRun(t, core)
	run.ok(run.importID(brandShop + ":cashiers"))
	diags := run.read()
	if diags.HasError() || diags.WarningsCount() != 1 || !strings.Contains(diags[0].Detail(), shopNumber+":cashier") {
		t.Fatalf("read: %v", diags)
	}
	run.is(groupOf("Cashiers", "cashier"))

	diags = run.update(groupOf("Tills", "cashier", "owner"))
	if !diags.HasError() || !strings.Contains(diags[0].Detail(), shopNumber+":cashier") || core.roles != limited || len(core.writes) != 0 {
		t.Fatalf("change of the roles: %v, writes %q", diags, core.writes)
	}
	run.ok(run.update(groupOf("Tills", "cashier")))
	if core.name != "Tills" || core.roles != limited {
		t.Fatalf("rename: %q, %s", core.name, core.roles)
	}
	run.ok(run.delete())
}

func TestGroupPlanKeepsTheConditionOfARole(t *testing.T) {
	const limited = `[{"project_number":"` + shopNumber + `","role_key":"cashier","condition":"true"}]`
	other := groupOf("Cashiers", "cashier")
	other.Key = types.StringValue("tills")
	elsewhere := groupOf("Cashiers", "cashier")
	elsewhere.OrganizationNumber = types.StringValue(brandOther)
	for name, test := range map[string]struct {
		plan    groupModel
		roles   string
		refused bool
	}{
		"new role key":       {groupOf("Cashiers", "cashier-2"), limited, true},
		"new group key":      {other, limited, true},
		"other organization": {elsewhere, limited, true},
		"rename":             {groupOf("Tills", "cashier"), limited, false},
		"no condition":       {groupOf("Cashiers", "cashier-2"), "[]", false},
	} {
		run := newGroupRun(t, &groupCore{name: "Cashiers", roles: test.roles})
		run.ok(run.state.Set(t.Context(), groupOf("Cashiers", "cashier")))
		if diags := run.modifyPlan(test.plan); diags.HasError() != test.refused {
			t.Errorf("%s: %v", name, diags)
		}
	}
	gone := newGroupRun(t, &groupCore{})
	gone.ok(gone.state.Set(t.Context(), groupOf("Cashiers", "cashier")))
	gone.ok(gone.modifyPlan(groupOf("Cashiers")))
	broken := newResourceRun(t, &groupResource{resourceClient{api: failing{errors.New("refused")}}})
	broken.ok(broken.state.Set(t.Context(), groupOf("Cashiers", "cashier")))
	if !broken.modifyPlan(groupOf("Cashiers")).HasError() {
		t.Error("a plan goes on without a look at the group")
	}
	none := newGroupRun(t, &groupCore{}).state
	plan, _ := broken.planned(groupOf("Cashiers"))
	for name, req := range map[string]resource.ModifyPlanRequest{
		"create":  {Plan: plan, State: none},
		"destroy": {Plan: tfsdk.Plan{Schema: none.Schema, Raw: none.Raw}, State: broken.state},
	} {
		var resp resource.ModifyPlanResponse
		broken.resource.(resource.ResourceWithModifyPlan).ModifyPlan(t.Context(), req, &resp)
		if resp.Diagnostics.HasError() {
			t.Errorf("%s: %v", name, resp.Diagnostics)
		}
	}
}

func TestGroupNamesOnlyAValidRole(t *testing.T) {
	var record groupRecord
	answer := `{"roles":[{"project_number":"` + shopNumber + `","role_key":"cashier","condition":"true"},` +
		`{"project_number":"` + shopNumber + `","role_key":"\u001b[31m\nApply complete!","condition":"true"},` +
		`{"project_number":"1\n","role_key":"cashier","condition":"true"}]}`
	if err := json.Unmarshal([]byte(answer), &record); err != nil {
		t.Fatal(err)
	}
	if got := record.limitedRoles(); got != shopNumber+":cashier, a role, a role" {
		t.Fatalf("roles = %q", got)
	}
}

type refusing struct {
	method string
	api    adminAPI
}

func (r refusing) Do(ctx context.Context, method, path string, input, output any) error {
	if method == r.method {
		return errors.New("refused")
	}
	return r.api.Do(ctx, method, path, input, output)
}

func TestGroupStopsAtTheFirstRefusal(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodPatch} {
		core := &groupCore{name: "Cashiers", roles: "[]"}
		run := groupRun{newResourceRun(t, &groupResource{resourceClient{api: refusing{method, adminClient(t, core)}}})}
		run.ok(run.state.Set(t.Context(), groupOf("Cashiers")))
		if !run.update(groupOf("Tills", "cashier")).HasError() || len(core.writes) != 0 {
			t.Errorf("%s: writes = %q", method, core.writes)
		}
		run.is(groupOf("Cashiers"))
	}
}

func TestGroupKeepsItsNewNameWhenTheRolesFail(t *testing.T) {
	core := &groupCore{}
	run := newGroupRun(t, core)
	run.ok(run.create(groupOf("Cashiers", "cashier")))
	core.refuseRoles = true
	diags := run.update(groupOf("Tills", "owner"))
	if !diags.HasError() || !strings.Contains(diags[0].Detail(), "role_not_available") {
		t.Fatalf("diagnostics: %v", diags)
	}
	run.is(groupOf("Tills", "cashier"))
}

func TestGroupSaysHowToImportAfterALostAnswer(t *testing.T) {
	run := newResourceRun(t, &groupResource{resourceClient{api: adminClient(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/oauth/v2/token" {
			fmt.Fprint(w, `{"access_token":"test-only","expires_in":3600}`)
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
	}))}})
	diags := run.create(groupOf("Cashiers"))
	if !diags.HasError() || !strings.Contains(diags[0].Detail(), "import it with "+brandShop+":cashiers") {
		t.Fatalf("diagnostics: %v", diags)
	}
}
