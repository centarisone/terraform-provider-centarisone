package provider

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

const providerClientPath = "/api/v1/projects/1000000000000001/identity-providers/google"

type providerClientCore struct {
	clientID, secret string
	refuse           bool
	writes           []string
}

func (core *providerClientCore) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if req.URL.Path == "/oauth/v2/token" {
		fmt.Fprint(w, `{"access_token":"test-only","expires_in":3600}`)
		return
	}
	body, _ := io.ReadAll(req.Body)
	if req.Method != http.MethodGet {
		core.writes = append(core.writes, strings.TrimSpace(req.Method+" "+string(body)))
	}
	var input struct {
		ClientID     string  `json:"client_id"`
		ClientSecret *string `json:"client_secret"`
	}
	_ = json.Unmarshal(body, &input)
	switch {
	case req.URL.Path != providerClientPath, core.clientID == "" && req.Method != http.MethodPut:
		w.WriteHeader(http.StatusNotFound)
		return
	case core.refuse && req.Method != http.MethodGet:
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprintf(w, `{"code":"forbidden","message":"A service account cannot do this with %s."}`, *input.ClientSecret)
		return
	case req.Method == http.MethodPut && input.ClientSecret == nil && input.ClientID != core.clientID:
		w.WriteHeader(http.StatusUnprocessableEntity)
		fmt.Fprint(w, `{"code":"client_secret_required","message":"A new client ID needs the client secret again."}`)
		return
	case req.Method == http.MethodPut:
		core.clientID = input.ClientID
		if input.ClientSecret != nil {
			core.secret = *input.ClientSecret
		}
	case req.Method == http.MethodDelete:
		core.clientID, core.secret = "", ""
		w.WriteHeader(http.StatusNoContent)
		return
	}
	fmt.Fprintf(w, `{"data":{"client_id":%q}}`, core.clientID)
}

func newProviderClientRun(t *testing.T, core http.Handler) *resourceRun {
	return newResourceRun(t, &projectIdentityProviderResource{resourceClient{api: adminClient(t, core)}})
}

func providerClientModel(clientID, secret string, version int64) projectIdentityProviderModel {
	return projectIdentityProviderModel{
		ProjectNumber:       types.StringValue("1000000000000001"),
		IdentityProvider:    types.StringValue("google"),
		ClientID:            types.StringValue(clientID),
		ClientSecret:        types.StringValue(secret),
		ClientSecretVersion: types.Int64Value(version),
	}
}

func stored(model projectIdentityProviderModel) projectIdentityProviderModel {
	model.ClientSecret = types.StringNull()
	return model
}

func (run *resourceRun) providerClient() projectIdentityProviderModel {
	run.t.Helper()
	var model projectIdentityProviderModel
	run.ok(run.state.Get(run.t.Context(), &model))
	return model
}

func TestProjectIdentityProviderLifecycle(t *testing.T) {
	core := &providerClientCore{}
	run := newProviderClientRun(t, core)

	first := providerClientModel("first", "secret-one", 1)
	run.ok(run.create(first))
	if run.providerClient() != stored(first) || core.secret != "secret-one" {
		t.Fatalf("create: %v", run.providerClient())
	}

	rotated := providerClientModel("first", "secret-two", 2)
	run.ok(run.update(rotated))
	if run.providerClient() != stored(rotated) || core.secret != "secret-two" {
		t.Fatalf("rotation: %v", run.providerClient())
	}

	second := providerClientModel("second", "secret-three", 3)
	run.ok(run.update(second))
	if run.providerClient() != stored(second) || core.secret != "secret-three" {
		t.Fatalf("other client: %v", run.providerClient())
	}

	core.clientID = "by-hand"
	run.ok(run.read())
	if run.attribute("client_id") != "by-hand" || run.providerClient().ClientSecretVersion.ValueInt64() != 3 {
		t.Fatalf("read: %v", run.providerClient())
	}

	for range 2 {
		run.ok(run.delete())
	}
	run.ok(run.read())
	if !run.state.Raw.IsNull() {
		t.Fatal("a removed client stays in the state")
	}

	want := []string{
		`PUT {"client_id":"first","client_secret":"secret-one"}`,
		`PUT {"client_id":"first","client_secret":"secret-two"}`,
		`PUT {"client_id":"second","client_secret":"secret-three"}`,
		"DELETE", "DELETE",
	}
	if !slices.Equal(core.writes, want) {
		t.Fatalf("writes = %q", core.writes)
	}
}

func TestProjectIdentityProviderSendsTheSecretOnlyWithANewVersion(t *testing.T) {
	core := &providerClientCore{}
	run := newProviderClientRun(t, core)
	run.ok(run.create(providerClientModel("first", "secret-one", 1)))
	diags := run.update(providerClientModel("second", "secret-two", 1))
	if !diags.HasError() || !strings.Contains(diags[0].Detail(), "client_secret_required") {
		t.Fatalf("diagnostics: %v", diags)
	}
	if core.writes[1] != `PUT {"client_id":"second"}` || run.attribute("client_id") != "first" {
		t.Fatalf("writes = %q, state = %v", core.writes, run.providerClient())
	}
}

func TestProjectIdentityProviderDoesNotTakeOverAClient(t *testing.T) {
	core := &providerClientCore{clientID: "by-hand", secret: "kept"}
	run := newProviderClientRun(t, core)
	diags := run.create(providerClientModel("first", "secret-one", 1))
	if !diags.HasError() || !strings.Contains(diags[0].Detail(), "1000000000000001:google") {
		t.Fatalf("diagnostics: %v", diags)
	}
	if len(core.writes) != 0 || core.secret != "kept" || !run.state.Raw.IsNull() {
		t.Fatalf("writes = %q", core.writes)
	}
}

func TestProjectIdentityProviderShowsARefusalWithoutTheSecret(t *testing.T) {
	run := newProviderClientRun(t, &providerClientCore{refuse: true})
	diags := run.create(providerClientModel("first", "secret-one", 1))
	if !diags.HasError() || !strings.Contains(diags[0].Detail(), "A service account cannot do this") || strings.Contains(diags[0].Detail(), "secret-one") {
		t.Fatalf("diagnostics: %v", diags)
	}
	if !run.state.Raw.IsNull() {
		t.Fatal("a refused client is in the state")
	}
}

func TestProjectIdentityProviderSaysHowToImportAfterALostAnswer(t *testing.T) {
	run := newProviderClientRun(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch {
		case req.URL.Path == "/oauth/v2/token":
			fmt.Fprint(w, `{"access_token":"test-only","expires_in":3600}`)
		case req.Method == http.MethodGet:
			w.WriteHeader(http.StatusNotFound)
		default:
			fmt.Fprint(w, `not an answer of CentarisOne`)
		}
	}))
	diags := run.create(providerClientModel("first", "secret-one", 1))
	if !diags.HasError() || !strings.Contains(diags[0].Detail(), "import it with 1000000000000001:google") {
		t.Fatalf("diagnostics: %v", diags)
	}
}

func TestProjectIdentityProviderImport(t *testing.T) {
	core := &providerClientCore{clientID: "first", secret: "old"}
	run := newProviderClientRun(t, core)
	run.ok(run.importID("1000000000000001:google"))
	run.ok(run.read())
	imported := run.providerClient()
	if imported.ClientID.ValueString() != "first" || !imported.ClientSecret.IsNull() || !imported.ClientSecretVersion.IsNull() {
		t.Fatalf("import: %v", imported)
	}
	configured := providerClientModel("first", "secret-one", 1)
	run.ok(run.modifyPlan(configured))
	run.ok(run.update(configured))
	if core.secret != "secret-one" || run.providerClient() != stored(configured) {
		t.Fatalf("first apply after the import: %v", run.providerClient())
	}
	for _, id := range []string{"", "google", "1000000000000001", "1000000000000001:", "1:google", "1000000000000001:Google"} {
		if !run.importID(id).HasError() {
			t.Errorf("import ID %q is accepted", id)
		}
	}
}

func TestProjectIdentityProviderChecksThePlan(t *testing.T) {
	state := stored(providerClientModel("first", "", 2))
	imported := state
	imported.ClientSecretVersion = types.Int64Null()
	unknownID := providerClientModel("first", "secret", 2)
	unknownID.ClientID = types.StringUnknown()
	unknownVersion := providerClientModel("second", "secret", 2)
	unknownVersion.ClientSecretVersion = types.Int64Unknown()
	otherProject := providerClientModel("second", "secret", 2)
	otherProject.ProjectNumber = types.StringValue("1000000000000002")
	otherProvider := providerClientModel("second", "secret", 2)
	otherProvider.IdentityProvider = types.StringValue("google-2")
	for name, test := range map[string]struct {
		state   projectIdentityProviderModel
		plan    projectIdentityProviderModel
		refused bool
	}{
		"nothing new":                    {state, providerClientModel("first", "secret", 2), false},
		"new secret":                     {state, providerClientModel("first", "secret", 3), false},
		"new client and secret":          {state, providerClientModel("second", "secret", 3), false},
		"new client, old secret":         {state, providerClientModel("second", "secret", 2), true},
		"lower version":                  {state, providerClientModel("first", "secret", 1), true},
		"version zero":                   {imported, providerClientModel("first", "secret", 0), true},
		"after an import":                {imported, providerClientModel("second", "secret", 1), false},
		"client not known yet":           {state, unknownID, false},
		"version not known yet":          {state, unknownVersion, false},
		"another project, same version":  {state, otherProject, false},
		"another provider, same version": {state, otherProvider, false},
	} {
		run := newProviderClientRun(t, &providerClientCore{})
		run.ok(run.state.Set(t.Context(), test.state))
		diags := run.modifyPlan(test.plan)
		if diags.HasError() != (test.refused) {
			t.Errorf("%s: %v", name, diags)
		}
	}
}

func TestProjectIdentityProviderPlansItsFirstAndLastRun(t *testing.T) {
	run := newProviderClientRun(t, &providerClientCore{})
	empty := tfsdk.State{Schema: run.state.Schema}
	empty.RemoveResource(t.Context())
	plan := func(version int64) tfsdk.Plan {
		planned, _ := run.planned(stored(providerClientModel("first", "", version)))
		return planned
	}
	for name, test := range map[string]struct {
		req     resource.ModifyPlanRequest
		refused bool
	}{
		"create":               {resource.ModifyPlanRequest{Plan: plan(1), State: empty}, false},
		"create, version zero": {resource.ModifyPlanRequest{Plan: plan(0), State: empty}, true},
		"delete": {resource.ModifyPlanRequest{
			Plan:  tfsdk.Plan{Schema: empty.Schema, Raw: empty.Raw},
			State: tfsdk.State{Schema: empty.Schema, Raw: plan(1).Raw},
		}, false},
	} {
		resp := resource.ModifyPlanResponse{}
		run.resource.(resource.ResourceWithModifyPlan).ModifyPlan(t.Context(), test.req, &resp)
		if resp.Diagnostics.HasError() != test.refused {
			t.Errorf("%s: %v", name, resp.Diagnostics)
		}
	}
}

func TestProjectIdentityProviderChecksItsText(t *testing.T) {
	for value, valid := range map[string]bool{
		"1234-abc.apps.googleusercontent.com": true, strings.Repeat("é", 500): true,
		"": false, "GOCSPX-abc\u200b": false, "GOC\nSPX": false, " ": false, " id": false, "id\n": false, strings.Repeat("a", 501): false,
	} {
		resp := validator.StringResponse{}
		req := validator.StringRequest{Path: path.Root("client_id"), ConfigValue: types.StringValue(value)}
		credentialValidator[0].ValidateString(t.Context(), req, &resp)
		if resp.Diagnostics.HasError() == valid {
			t.Errorf("%q: %v", value, resp.Diagnostics)
		}
	}
}

func TestProjectIdentityProviderSecretIsWriteOnly(t *testing.T) {
	run := newProviderClientRun(t, &providerClientCore{})
	secret := run.state.Schema.(schema.Schema).Attributes["client_secret_wo"]
	if !secret.IsWriteOnly() || !secret.IsSensitive() || !secret.IsRequired() {
		t.Fatal("client_secret_wo must be required, write-only and sensitive")
	}
}

func answering(t *testing.T, answers map[string]string) (*resourceRun, *[]string) {
	var calls []string
	return newProviderClientRun(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/oauth/v2/token" {
			fmt.Fprint(w, `{"access_token":"test-only","expires_in":3600}`)
			return
		}
		calls = append(calls, req.Method)
		answer, known := answers[req.Method]
		if !known {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if answer == "" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		fmt.Fprint(w, answer)
	})), &calls
}

func TestProjectIdentityProviderKeepsAnAnswerOutOfTheState(t *testing.T) {
	for _, answer := range []string{`{"data":{"client_id":"secret-one"}}`, `{"data":{}}`} {
		run, _ := answering(t, map[string]string{http.MethodGet: "", http.MethodPut: answer})
		wanted := providerClientModel("first", "secret-one", 1)
		run.ok(run.create(wanted))
		if run.providerClient() != stored(wanted) {
			t.Errorf("%s: state = %v", answer, run.providerClient())
		}
	}
}

func TestProjectIdentityProviderStopsWhenItCannotLookFirst(t *testing.T) {
	run, calls := answering(t, map[string]string{http.MethodPut: `{"data":{"client_id":"first"}}`})
	if diags := run.create(providerClientModel("first", "secret-one", 1)); !diags.HasError() || !run.state.Raw.IsNull() {
		t.Fatalf("diagnostics: %v", diags)
	}
	if !slices.Equal(*calls, []string{http.MethodGet}) {
		t.Fatalf("calls = %v", *calls)
	}
}

func TestProjectIdentityProviderKeepsTheStateWhenAReadOrDeleteFails(t *testing.T) {
	refused, _ := answering(t, nil)
	empty, _ := answering(t, map[string]string{http.MethodGet: `{"data":{}}`})
	for _, run := range []*resourceRun{refused, empty} {
		state := stored(providerClientModel("first", "", 1))
		run.ok(run.state.Set(t.Context(), state))
		if !run.read().HasError() || run.providerClient() != state {
			t.Error("a failed read is not shown")
		}
		if !run.delete().HasError() {
			t.Error("a failed delete is not shown")
		}
	}
}

func TestProjectIdentityProviderNeedsTheSecretItSends(t *testing.T) {
	run, calls := answering(t, map[string]string{http.MethodGet: "", http.MethodPut: `{"data":{"client_id":"first"}}`})
	if !run.create(providerClientModel("first", "", 1)).HasError() {
		t.Error("a create without a secret is accepted")
	}
	run.ok(run.state.Set(t.Context(), stored(providerClientModel("first", "", 1))))
	if !run.update(providerClientModel("first", "", 2)).HasError() {
		t.Error("a new version without a secret is accepted")
	}
	if len(*calls) != 0 {
		t.Errorf("calls = %v", *calls)
	}
}

func TestProjectIdentityProviderSaysToApplyAgainAfterALostUpdate(t *testing.T) {
	run, _ := answering(t, map[string]string{http.MethodPut: "not an answer of CentarisOne"})
	run.ok(run.state.Set(t.Context(), stored(providerClientModel("first", "", 1))))
	diags := run.update(providerClientModel("first", "secret-two", 2))
	if !diags.HasError() || !strings.Contains(diags[0].Detail(), "Apply again") || run.providerClient().ClientSecretVersion.ValueInt64() != 1 {
		t.Fatalf("diagnostics: %v", diags)
	}
}

func TestProjectIdentityProviderSchema(t *testing.T) {
	run := newProviderClientRun(t, &providerClientCore{})
	attributes := run.state.Schema.(schema.Schema).Attributes
	for name, checks := range map[string]struct{ replaces, refusesSpace bool }{
		"project_number": {true, true}, "identity_provider": {true, true},
		"client_id": {false, true}, "client_secret_wo": {false, true},
	} {
		attribute := attributes[name].(schema.StringAttribute)
		if replaces := len(attribute.PlanModifiers) == 1; replaces != checks.replaces {
			t.Errorf("%s: replaces = %t", name, replaces)
		}
		resp := validator.StringResponse{}
		for _, check := range attribute.Validators {
			check.ValidateString(t.Context(), validator.StringRequest{ConfigValue: types.StringValue(" ")}, &resp)
		}
		if resp.Diagnostics.HasError() != checks.refusesSpace {
			t.Errorf("%s: a space is accepted", name)
		}
	}
}
