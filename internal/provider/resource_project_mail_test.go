package provider

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

const shopPath = "/api/v1/projects/" + shopNumber

type savedServer struct {
	projectMailServerInput
	password string
}

// mailCore answers as the mail settings of one project: a saved server waits until confirm.
type mailCore struct {
	pending, current *savedServer
	platformMail     bool
	limit            *int64
	refuse           bool
	writes           []string
}

func (core *mailCore) confirm() { core.current, core.pending = core.pending, nil }

func (core *mailCore) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if req.URL.Path == "/oauth/v2/token" {
		fmt.Fprint(w, `{"access_token":"test-only","expires_in":3600}`)
		return
	}
	body, _ := io.ReadAll(req.Body)
	call := req.Method + " " + strings.TrimPrefix(req.URL.Path, shopPath)
	if req.Method != http.MethodGet {
		core.writes = append(core.writes, strings.TrimSpace(call+" "+string(body)))
	}
	switch {
	case core.refuse && req.Method != http.MethodGet:
		w.WriteHeader(http.StatusForbidden)
		_ = json.NewEncoder(w).Encode(map[string]string{"code": "forbidden", "message": "refused: " + string(body)})
		return
	case call == "PUT /mail-settings":
		var input projectMailServerInput
		_ = json.Unmarshal(body, &input)
		saved := core.pending
		if saved == nil {
			saved = core.current
		}
		next := &savedServer{input, input.Password}
		next.Password = ""
		if next.password == "" {
			if saved == nil || saved.Host != input.Host || saved.Port != input.Port || saved.TLS != input.TLS {
				w.WriteHeader(http.StatusUnprocessableEntity)
				fmt.Fprint(w, `{"code":"mail_password_required","message":"Enter the password of the mail server."}`)
				return
			}
			next.password = saved.password
		}
		if saved == nil || *next != *saved {
			core.pending = next
		}
	case call == "PUT /platform-mail":
		var input struct {
			PlatformMail bool   `json:"platform_mail"`
			Limit        *int64 `json:"platform_mail_limit"`
		}
		_ = json.Unmarshal(body, &input)
		core.platformMail, core.limit = input.PlatformMail, input.Limit
	case call == "DELETE /mail-settings":
		core.pending, core.current = nil, nil
		w.WriteHeader(http.StatusNoContent)
		return
	case call != "GET /mail-settings":
		w.WriteHeader(http.StatusNotFound)
		return
	}
	data := map[string]any{"pending": nil, "current": nil, "platform_mail": core.platformMail, "platform_mail_limit": core.limit, "platform_mail_used": 7}
	for name, server := range map[string]*savedServer{"pending": core.pending, "current": core.current} {
		if server != nil {
			data[name] = server.projectMailServerInput
		}
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
}

func mailServer(host, username, password string, version int64) projectMailServerModel {
	return projectMailServerModel{
		ProjectNumber: types.StringValue(shopNumber), Host: types.StringValue(host), Port: types.Int64Value(587), TLS: types.StringValue("starttls"),
		Username: types.StringValue(username), Password: types.StringValue(password), PasswordVersion: types.Int64Value(version),
		SenderName: types.StringValue("Shop"), SenderAddress: types.StringValue("hello@shop.test"), Status: types.StringUnknown(),
	}
}

func savedAs(model projectMailServerModel, status string) projectMailServerModel {
	model.Password, model.Status = types.StringNull(), types.StringValue(status)
	return model
}

type mailRun struct{ *resourceRun }

func newMailRun(t *testing.T, core http.Handler) mailRun {
	return mailRun{newResourceRun(t, &projectMailServerResource{resourceClient{api: adminClient(t, core)}})}
}

func (run mailRun) is(want projectMailServerModel) {
	run.t.Helper()
	var got projectMailServerModel
	run.ok(run.state.Get(run.t.Context(), &got))
	if got != want {
		run.t.Fatalf("state = %v", got)
	}
}

func TestProjectMailServerLifecycle(t *testing.T) {
	core := &mailCore{}
	run := newMailRun(t, core)
	first := mailServer("smtp.shop.test", "shop", "password-one", 1)
	run.ok(run.create(first))
	run.is(savedAs(first, "pending"))
	run.ok(run.read())
	run.is(savedAs(first, "pending"))
	core.confirm()
	run.ok(run.read())
	run.is(savedAs(first, "current"))

	renamed := mailServer("smtp.shop.test", "shop-2", "password-one", 1)
	run.ok(run.update(renamed))
	run.is(savedAs(renamed, "pending"))
	if core.current.Username != "shop" || core.pending.password != "password-one" {
		t.Fatalf("current = %v, pending = %v", core.current, core.pending)
	}
	run.ok(run.read())
	run.is(savedAs(renamed, "pending"))

	moved := mailServer("smtp.other.test", "shop-2", "password-two", 2)
	run.ok(run.update(moved))
	run.is(savedAs(moved, "pending"))
	core.confirm()
	same := moved
	same.PasswordVersion = types.Int64Value(3)
	run.ok(run.update(same))
	run.is(savedAs(same, "current"))

	core.pending = &savedServer{projectMailServerInput{Host: "smtp.hand.test", Port: 465, TLS: "implicit", Username: "hand", SenderName: "Hand", SenderAddress: "hand@shop.test"}, "x"}
	run.ok(run.read())
	byHand := projectMailServerModel{
		ProjectNumber: types.StringValue(shopNumber), Host: types.StringValue("smtp.hand.test"), Port: types.Int64Value(465), TLS: types.StringValue("implicit"),
		Username: types.StringValue("hand"), PasswordVersion: types.Int64Value(3), SenderName: types.StringValue("Hand"), SenderAddress: types.StringValue("hand@shop.test"),
	}
	run.is(savedAs(byHand, "pending"))

	for range 2 {
		run.ok(run.delete())
	}
	if core.pending != nil || core.current != nil {
		t.Fatal("a server is left")
	}
	run.ok(run.read())
	if !run.state.Raw.IsNull() {
		t.Fatal("a removed server stays in the state")
	}
	const sender = `"sender_name":"Shop","sender_address":"hello@shop.test"`
	want := []string{
		`PUT /mail-settings {"host":"smtp.shop.test","port":587,"tls":"starttls","username":"shop","password":"password-one",` + sender + `}`,
		`PUT /mail-settings {"host":"smtp.shop.test","port":587,"tls":"starttls","username":"shop-2",` + sender + `}`,
		`PUT /mail-settings {"host":"smtp.other.test","port":587,"tls":"starttls","username":"shop-2","password":"password-two",` + sender + `}`,
		`PUT /mail-settings {"host":"smtp.other.test","port":587,"tls":"starttls","username":"shop-2","password":"password-two",` + sender + `}`,
		"DELETE /mail-settings", "DELETE /mail-settings",
	}
	if !slices.Equal(core.writes, want) {
		t.Fatalf("writes = %q", core.writes)
	}
}

func TestProjectMailServerDoesNotTakeOverAServer(t *testing.T) {
	byHand := &savedServer{projectMailServerInput{Host: "smtp.hand.test", Port: 587, TLS: "starttls", Username: "hand", SenderName: "Hand", SenderAddress: "hand@shop.test"}, "x"}
	for name, core := range map[string]*mailCore{"in use": {current: byHand}, "waiting": {pending: byHand}} {
		run := newMailRun(t, core)
		diags := run.create(mailServer("smtp.shop.test", "shop", "password-one", 1))
		if !diags.HasError() || !strings.Contains(diags[0].Detail(), "import it with "+shopNumber) || len(core.writes) != 0 || !run.state.Raw.IsNull() {
			t.Errorf("%s: %v, writes %q", name, diags, core.writes)
		}
		run.ok(run.importID(shopNumber))
		run.ok(run.read())
		if run.attribute("host") != "smtp.hand.test" {
			t.Errorf("%s: imported %q", name, run.attribute("host"))
		}
		wanted := mailServer("smtp.shop.test", "shop", "password-one", 1)
		run.ok(run.modifyPlan(wanted))
		run.ok(run.update(wanted))
		run.is(savedAs(wanted, "pending"))
	}
}

func TestProjectMailServerHidesThePassword(t *testing.T) {
	run := newMailRun(t, &mailCore{refuse: true})
	diags := run.create(mailServer("smtp.shop.test", "shop", "password-one", 1))
	if !diags.HasError() || !strings.Contains(diags[0].Detail(), "refused") || strings.Contains(diags[0].Detail(), "password-one") {
		t.Fatalf("diagnostics: %v", diags)
	}
	password := run.state.Schema.(schema.Schema).Attributes["password_wo"]
	if !password.IsWriteOnly() || !password.IsSensitive() || !password.IsRequired() {
		t.Fatal("password_wo must be required, write-only and sensitive")
	}
}

func TestProjectMailServerNeedsThePasswordItSends(t *testing.T) {
	core := &mailCore{}
	run := newMailRun(t, core)
	if !run.create(mailServer("smtp.shop.test", "shop", "", 1)).HasError() {
		t.Error("a create without a password is accepted")
	}
	run.ok(run.state.Set(t.Context(), savedAs(mailServer("smtp.shop.test", "shop", "", 1), "current")))
	if !run.update(mailServer("smtp.shop.test", "shop", "", 2)).HasError() || len(core.writes) != 0 {
		t.Errorf("a new version without a password is accepted: %q", core.writes)
	}
}

func TestProjectMailServerFailures(t *testing.T) {
	server := mailServer("smtp.shop.test", "shop", "password-one", 1)
	broken := mailRun{newResourceRun(t, &projectMailServerResource{resourceClient{api: failing{errors.New("refused")}}})}
	if !broken.create(server).HasError() || !broken.state.Raw.IsNull() {
		t.Error("a failed create is not shown")
	}
	state := savedAs(server, "current")
	broken.ok(broken.state.Set(t.Context(), state))
	if !broken.read().HasError() || !broken.update(mailServer("smtp.shop.test", "new", "password-one", 1)).HasError() || !broken.delete().HasError() {
		t.Error("a failure is not shown")
	}
	broken.is(state)

	core := &mailCore{}
	lost := newMailRun(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method == http.MethodPut {
			fmt.Fprint(w, "not an answer of CentarisOne")
			return
		}
		core.ServeHTTP(w, req)
	}))
	if diags := lost.create(server); !diags.HasError() || !strings.Contains(diags[0].Detail(), "import it with "+shopNumber) {
		t.Errorf("lost create: %v", diags)
	}
	lost.ok(lost.state.Set(t.Context(), state))
	if diags := lost.update(mailServer("smtp.shop.test", "shop", "password-two", 2)); !diags.HasError() || !strings.Contains(diags[0].Detail(), "Apply again") {
		t.Errorf("lost update: %v", diags)
	}
	lost.is(state)

	refused := mailRun{newResourceRun(t, &projectMailServerResource{resourceClient{api: refusing{http.MethodGet, adminClient(t, core)}}})}
	if !refused.create(server).HasError() || len(core.writes) != 0 {
		t.Errorf("a create goes on without a look: %q", core.writes)
	}
}

func TestProjectMailServerChecksThePlan(t *testing.T) {
	state := savedAs(mailServer("smtp.shop.test", "shop", "", 2), "current")
	imported := state
	imported.PasswordVersion = types.Int64Null()
	change := func(version int64, edit func(*projectMailServerModel)) projectMailServerModel {
		model := mailServer("smtp.shop.test", "shop", "", version)
		edit(&model)
		return model
	}
	host := func(m *projectMailServerModel) { m.Host = types.StringValue("smtp.other.test") }
	port := func(m *projectMailServerModel) { m.Port = types.Int64Value(2525) }
	implicit := func(m *projectMailServerModel) { m.Port, m.TLS = types.Int64Value(465), types.StringValue("implicit") }
	for name, test := range map[string]struct {
		state   projectMailServerModel
		plan    projectMailServerModel
		refused bool
	}{
		"nothing new":              {state, change(2, func(*projectMailServerModel) {}), false},
		"other user":               {state, change(2, func(m *projectMailServerModel) { m.Username = types.StringValue("x") }), true},
		"other sender":             {state, change(2, func(m *projectMailServerModel) { m.SenderName = types.StringValue("x") }), false},
		"other host":               {state, change(2, host), true},
		"other port":               {state, change(2, port), true},
		"other TLS mode":           {state, change(2, implicit), true},
		"other host with password": {state, change(3, host), false},
		"other TLS with password":  {state, change(3, implicit), false},
		"host not known yet":       {state, change(2, func(m *projectMailServerModel) { m.Host = types.StringUnknown() }), false},
		"lower version":            {state, change(1, func(*projectMailServerModel) {}), true},
		"version zero":             {imported, change(0, func(*projectMailServerModel) {}), true},
		"after an import":          {imported, change(1, host), false},
		"another project":          {state, change(2, func(m *projectMailServerModel) { host(m); m.ProjectNumber = types.StringValue("1000000000000002") }), false},
		"port 465 with starttls":   {state, change(3, func(m *projectMailServerModel) { m.Port = types.Int64Value(465) }), true},
		"port 587 with implicit":   {state, change(3, func(m *projectMailServerModel) { m.TLS = types.StringValue("implicit") }), true},
		"port 25":                  {state, change(3, func(m *projectMailServerModel) { m.Port = types.Int64Value(25) }), true},
		"port 2525":                {state, change(3, port), false},
		"port 465, TLS not known":  {state, change(3, func(m *projectMailServerModel) { m.Port, m.TLS = types.Int64Value(465), types.StringUnknown() }), false},
		"only the port not known":  {state, change(2, func(m *projectMailServerModel) { m.Port = types.Int64Unknown() }), false},
		"only TLS not known":       {state, change(2, func(m *projectMailServerModel) { m.TLS = types.StringUnknown() }), false},
		"only the user not known":  {state, change(2, func(m *projectMailServerModel) { m.Username = types.StringUnknown() }), false},
		"port not known yet":       {state, change(3, func(m *projectMailServerModel) { m.Port = types.Int64Unknown() }), false},
		"TLS mode not known yet":   {state, change(3, func(m *projectMailServerModel) { m.TLS = types.StringUnknown() }), false},
		"version not known yet":    {state, change(2, func(m *projectMailServerModel) { host(m); m.PasswordVersion = types.Int64Unknown() }), false},
	} {
		run := newMailRun(t, &mailCore{})
		run.ok(run.state.Set(t.Context(), test.state))
		if diags := run.modifyPlan(test.plan); diags.HasError() != test.refused {
			t.Errorf("%s: %v", name, diags)
		}
	}
	run := newMailRun(t, &mailCore{})
	run.ok(run.modifyPlan(mailServer("smtp.shop.test", "shop", "", 1)))
	if !run.modifyPlan(change(1, func(m *projectMailServerModel) { m.Port = types.Int64Value(25) })).HasError() {
		t.Error("a first plan with port 25 is accepted")
	}
	run.ok(run.state.Set(t.Context(), state))
	var last resource.ModifyPlanResponse
	gone := tfsdk.Plan{Schema: run.state.Schema, Raw: newMailRun(t, &mailCore{}).state.Raw}
	(&projectMailServerResource{}).ModifyPlan(t.Context(), resource.ModifyPlanRequest{Plan: gone, State: run.state}, &last)
	run.ok(last.Diagnostics)
}

func TestProjectMailServerSchema(t *testing.T) {
	attributes := newMailRun(t, &mailCore{}).state.Schema.(schema.Schema).Attributes
	for name, test := range map[string]struct {
		replaces     bool
		good, refuse string
	}{
		"project_number": {true, shopNumber, "1"},
		"host":           {false, "smtp.shop.test", "10.0.0.7"},
		"tls":            {false, "implicit", "none"},
		"username":       {false, " with spaces ", strings.Repeat("a", 321)},
		"password_wo":    {false, " with spaces ", "pass\u200bword"},
		"sender_name":    {false, "Shop", " Shop"},
		"sender_address": {false, "hello@shop.test", " hello@shop.test"},
	} {
		attribute := attributes[name].(schema.StringAttribute)
		if (len(attribute.PlanModifiers) == 1) != test.replaces {
			t.Errorf("%s replaces: %t", name, !test.replaces)
		}
		if check := attribute.Validators[0]; !accepts(t, check, test.good) || accepts(t, check, test.refuse) {
			t.Errorf("%s is not checked", name)
		}
	}
	if password := attributes["password_wo"].(schema.StringAttribute).Validators; accepts(t, password[0], strings.Repeat("a", 1001)) || accepts(t, password[0], "") {
		t.Error("the length of the password is not checked")
	}
}

func platformMail(on bool, limit types.Int64) projectPlatformMailModel {
	return projectPlatformMailModel{types.StringValue(shopNumber), types.BoolValue(on), limit}
}

func TestProjectPlatformMailLifecycle(t *testing.T) {
	core := &mailCore{}
	run := newResourceRun(t, &projectPlatformMailResource{resourceClient{api: adminClient(t, core)}})
	is := func(want projectPlatformMailModel) {
		t.Helper()
		var got projectPlatformMailModel
		run.ok(run.state.Get(t.Context(), &got))
		if got != want {
			t.Fatalf("state = %v", got)
		}
	}
	run.ok(run.create(platformMail(true, types.Int64Value(500))))
	is(platformMail(true, types.Int64Value(500)))
	core.limit = nil
	run.ok(run.read())
	is(platformMail(true, types.Int64Null()))
	run.ok(run.update(platformMail(false, types.Int64Null())))
	is(platformMail(false, types.Int64Null()))
	core.platformMail = true
	run.ok(run.importID(shopNumber))
	run.ok(run.read())
	is(platformMail(true, types.Int64Null()))
	run.ok(run.state.Set(t.Context(), platformMail(true, types.Int64Value(9))))
	run.ok(run.delete())
	want := []string{
		`PUT /platform-mail {"platform_mail":true,"platform_mail_limit":500}`,
		`PUT /platform-mail {"platform_mail":false,"platform_mail_limit":null}`,
		`PUT /platform-mail {"platform_mail":false,"platform_mail_limit":null}`,
	}
	if !slices.Equal(core.writes, want) {
		t.Fatalf("writes = %q", core.writes)
	}
}

func TestMailTextFollowsTheRulesOfCore(t *testing.T) {
	long := strings.Repeat("a", 64)
	domainOf189 := strings.Repeat("a.", 92) + "a.tes"
	for name, test := range map[string]struct {
		check        validator.String
		good, refuse []string
	}{
		"address": {senderAddressValidator[0],
			[]string{"hello@Shop.test", "a.b+c_d'e@shop.test", long + "@shop.test", long + "@" + domainOf189},
			[]string{"@shop.test", "Shop <hello@shop.test>", "hello@shop", "a@b@shop.test", "a..b@shop.test", ".a@shop.test", "a.@shop.test", "a,b@shop.test",
				"a\n@shop.test", "\u00e9@shop.test", long + "a@shop.test", long + "@" + domainOf189 + "t", "a@" + strings.Repeat("a.", 100) + "test", ""}},
		"name": {senderNameValidator[0],
			[]string{strings.Repeat("\u00e9", 100), "\u0645\u06cc\u200c\u062e\u0648\u0627\u0647\u0645"},
			[]string{strings.Repeat("a", 101), "a<b", "a>b", `a"b`, "a\nb", ""}},
		"user name": {mailUsernameValidator[0], []string{"a", strings.Repeat("a", 320)}, []string{"", "a\nb", "\u00e9", "a\x7f"}},
		"password":  {mailPasswordValidator[0], []string{"a", strings.Repeat("a", 1000)}, []string{"", "a\nb", "\u00e9"}},
	} {
		for _, value := range test.good {
			if !accepts(t, test.check, value) {
				t.Errorf("%s: %q is refused", name, value)
			}
		}
		for _, value := range test.refuse {
			if accepts(t, test.check, value) {
				t.Errorf("%s: %q is accepted", name, value)
			}
		}
	}
	application := newResourceRun(t, &oidcApplicationResource{}).state.Schema.(schema.Schema).Attributes
	for _, name := range []string{"email_sender_name", "email_sender_address"} {
		if checks := application[name].(schema.StringAttribute).Validators; len(checks) != 1 || accepts(t, checks[0], "<") {
			t.Errorf("%s of an application is not checked", name)
		}
	}
}

func TestProjectMailServerRefusesAnIncompleteAnswer(t *testing.T) {
	core := &mailCore{current: &savedServer{}}
	run := newMailRun(t, core)
	state := savedAs(mailServer("smtp.shop.test", "shop", "", 1), "current")
	run.ok(run.state.Set(t.Context(), state))
	if !run.read().HasError() {
		t.Error("a server without a host is accepted")
	}
	run.is(state)
}

func TestProjectMailWithoutItsProject(t *testing.T) {
	gone := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/oauth/v2/token" {
			fmt.Fprint(w, `{"access_token":"test-only","expires_in":3600}`)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	})
	api := resourceClient{api: adminClient(t, gone)}
	platform := newResourceRun(t, &projectPlatformMailResource{api})
	platform.ok(platform.state.Set(t.Context(), platformMail(true, types.Int64Null())))
	server := newResourceRun(t, &projectMailServerResource{api})
	server.ok(server.state.Set(t.Context(), savedAs(mailServer("smtp.shop.test", "shop", "", 1), "current")))
	for _, run := range []*resourceRun{platform, server} {
		run.ok(run.delete())
		run.ok(run.read())
		if !run.state.Raw.IsNull() {
			t.Error("the setting of a removed project stays in the state")
		}
	}
}

func TestProjectPlatformMailFailures(t *testing.T) {
	state := platformMail(true, types.Int64Null())
	for name, api := range map[string]adminAPI{"refused": failing{errors.New("refused")}, "incomplete": incomplete{}} {
		run := newResourceRun(t, &projectPlatformMailResource{resourceClient{api: api}})
		if refused := name == "refused"; run.create(state).HasError() != refused {
			t.Errorf("%s: create", name)
		}
		run.ok(run.state.Set(t.Context(), state))
		before := run.state.Raw
		if !run.read().HasError() || !run.state.Raw.Equal(before) {
			t.Errorf("%s: read", name)
		}
		if refused := name == "refused"; run.update(platformMail(false, types.Int64Null())).HasError() != refused || run.delete().HasError() != refused {
			t.Errorf("%s: update or delete", name)
		}
	}
	unready := newResourceRun(t, &projectPlatformMailResource{})
	unready.ok(unready.state.Set(t.Context(), state))
	if !unready.delete().HasError() {
		t.Error("a delete without a client is accepted")
	}
	attributes := unready.state.Schema.(schema.Schema).Attributes
	if number := attributes["project_number"].(schema.StringAttribute); len(number.PlanModifiers) != 1 || accepts(t, number.Validators[0], "1") {
		t.Error("project_number is not checked or does not replace")
	}
	limit := attributes["platform_mail_limit"].(schema.Int64Attribute)
	for value, valid := range map[int64]bool{0: false, 1: true, 2147483647: true, 2147483648: false} {
		var resp validator.Int64Response
		limit.Validators[0].ValidateInt64(t.Context(), validator.Int64Request{ConfigValue: types.Int64Value(value)}, &resp)
		if resp.Diagnostics.HasError() == valid {
			t.Errorf("limit %d: %v", value, resp.Diagnostics)
		}
	}
}
