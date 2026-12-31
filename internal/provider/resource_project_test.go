package provider

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/defaults"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type projectCore struct {
	project map[string]any
	sent    []string
	tooOld  bool
}

func (core *projectCore) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if req.URL.Path == "/oauth/v2/token" {
		fmt.Fprint(w, `{"access_token":"test-only","expires_in":3600}`)
		return
	}
	if req.Method != http.MethodGet {
		var input map[string]any
		_ = json.NewDecoder(req.Body).Decode(&input)
		body, _ := json.Marshal(input)
		core.sent = append(core.sent, req.Method+" "+string(body))
		if req.Method == http.MethodPost {
			core.project = map[string]any{"project_number": shopNumber}
		}
		maps.Copy(core.project, input)
	}
	answer := maps.Clone(core.project)
	if core.tooOld {
		delete(answer, "email_password_enabled")
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"data": answer})
}

func shopProject(number types.String, emailPassword bool) projectModel {
	return projectModel{number, types.StringValue("shop"), types.StringValue("Shop"), types.StringValue("active"), types.BoolValue(emailPassword)}
}

func savedShop(emailPassword bool) projectModel {
	return shopProject(types.StringValue(shopNumber), emailPassword)
}

func newProjectRun(t *testing.T, core *projectCore) *resourceRun {
	return newResourceRun(t, &projectResource{resourceClient{api: adminClient(t, core)}})
}

func projectIs(run *resourceRun, want projectModel) {
	run.t.Helper()
	var got projectModel
	run.ok(run.state.Get(run.t.Context(), &got))
	if got != want {
		run.t.Fatalf("state = %v, want %v", got, want)
	}
}

func TestProjectChoosesWhetherItOffersAPassword(t *testing.T) {
	core := &projectCore{}
	run := newProjectRun(t, core)
	run.ok(run.create(shopProject(types.StringUnknown(), true)))
	projectIs(run, savedShop(true))
	run.ok(run.update(savedShop(false)))
	projectIs(run, savedShop(false))
	want := []string{
		`POST {"email_password_enabled":true,"name":"Shop","slug":"shop","status":"active"}`,
		`PATCH {"email_password_enabled":false,"name":"Shop","status":"active"}`,
	}
	if !slices.Equal(core.sent, want) {
		t.Fatalf("sent = %q", core.sent)
	}
}

func TestProjectCanStartWithoutAPassword(t *testing.T) {
	core := &projectCore{}
	run := newProjectRun(t, core)
	run.ok(run.create(shopProject(types.StringUnknown(), false)))
	projectIs(run, savedShop(false))
	if core.project["email_password_enabled"] != false {
		t.Fatalf("sent = %q", core.sent)
	}
}

func TestProjectReadShowsAPasswordChangedByHand(t *testing.T) {
	core := &projectCore{}
	run := newProjectRun(t, core)
	run.ok(run.create(shopProject(types.StringUnknown(), true)))
	core.project["email_password_enabled"] = false
	run.ok(run.read())
	projectIs(run, savedShop(false))
}

func TestProjectImportReadsWhetherItOffersAPassword(t *testing.T) {
	core := &projectCore{project: map[string]any{
		"project_number": shopNumber, "slug": "shop", "name": "Shop", "status": "active", "email_password_enabled": false,
	}}
	run := newProjectRun(t, core)
	run.ok(run.importID(shopNumber))
	run.ok(run.read())
	projectIs(run, savedShop(false))
}

func TestProjectOffersAPasswordByDefault(t *testing.T) {
	attribute := newProjectRun(t, &projectCore{}).state.Schema.(schema.Schema).Attributes["email_password_enabled"].(schema.BoolAttribute)
	if !attribute.Optional || !attribute.Computed || attribute.Default == nil {
		t.Fatal("the attribute has no default")
	}
	var resp defaults.BoolResponse
	attribute.Default.DefaultBool(t.Context(), defaults.BoolRequest{}, &resp)
	if !resp.PlanValue.Equal(types.BoolValue(true)) {
		t.Fatalf("default = %v", resp.PlanValue)
	}
}

func TestProjectCreateOnlyWarnsWhenTheProjectExists(t *testing.T) {
	run := newProjectRun(t, &projectCore{tooOld: true})
	diags := run.create(shopProject(types.StringUnknown(), false))
	if diags.HasError() || diags.WarningsCount() != 1 || diags.Warnings()[0].Detail() != "The project was made, but CentarisOne did not confirm email_password_enabled. "+tooOldForProjects {
		t.Errorf("diagnostics: %v", diags)
	}
	projectIs(run, savedShop(false))
}

func TestProjectCreateNeedsItsNumber(t *testing.T) {
	run := newResourceRun(t, &projectResource{resourceClient{api: incomplete{}}})
	if diags := run.create(shopProject(types.StringUnknown(), true)); !diags.HasError() || !strings.Contains(diags[0].Detail(), "import it with its project number") {
		t.Errorf("diagnostics: %v", diags)
	}
	if !run.state.Raw.IsNull() {
		t.Error("a project without a number is in the state")
	}
}

func TestProjectSaysThatCentarisOneIsTooOld(t *testing.T) {
	refusing := func(message string) *resourceRun {
		return newResourceRun(t, &projectResource{resourceClient{api: adminClient(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if req.URL.Path == "/oauth/v2/token" {
				fmt.Fprint(w, `{"access_token":"test-only","expires_in":3600}`)
				return
			}
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"code": "invalid_request", "errors": []map[string]string{{"field": "body", "message": message}}})
		}))}})
	}
	for message, tooOld := range map[string]bool{
		"unknown field `email_password_enabled`, expected one of `slug`, `name`": true,
		"unknown field `other`, expected `email_password_enabled`":               false,
	} {
		run := refusing(message)
		created := run.create(shopProject(types.StringUnknown(), true))
		if !created.HasError() || strings.Contains(created[0].Detail(), tooOldForProjects) != tooOld || !run.state.Raw.IsNull() {
			t.Errorf("create, %s: %v", message, created)
		}
		run.ok(run.state.Set(t.Context(), savedShop(true)))
		updated := run.update(savedShop(false))
		if !updated.HasError() || strings.Contains(updated[0].Detail(), tooOldForProjects) != tooOld {
			t.Errorf("update, %s: %v", message, updated)
		}
		projectIs(run, savedShop(true))
	}
}

func TestProjectKeepsItsStateAfterAnIncompleteAnswer(t *testing.T) {
	core := &projectCore{}
	run := newProjectRun(t, core)
	run.ok(run.create(shopProject(types.StringUnknown(), true)))
	core.tooOld = true
	core.project["name"] = "Changed by hand"
	if diags := run.read(); diags.ErrorsCount() != 1 || diags.Errors()[0].Detail() != tooOldForProjects {
		t.Errorf("read: %v", diags)
	}
	projectIs(run, savedShop(true))
	if diags := run.update(savedShop(false)); diags.ErrorsCount() != 1 || diags.Errors()[0].Detail() != tooOldForProjects {
		t.Errorf("update: %v", diags)
	}
	projectIs(run, savedShop(true))
}
