package provider

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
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
