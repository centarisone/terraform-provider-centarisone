package provider

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/centarisone/terraform-provider-centarisone/internal/client"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func isLogin(value string, most int) bool {
	return value != "" && len(value) <= most && !strings.ContainsFunc(value, func(r rune) bool { return r < ' ' || r > '~' })
}

var mailUsernameValidator = []validator.String{stringCheck{
	description: "Use 1 to 320 printable ASCII characters.",
	valid:       func(value string) bool { return isLogin(value, 320) },
}}

var mailPasswordValidator = []validator.String{stringCheck{
	description: "Use 1 to 1000 printable ASCII characters.",
	valid:       func(value string) bool { return isLogin(value, 1000) },
}}

var senderNameValidator = []validator.String{stringCheck{
	description: `Use 1 to 100 characters, with no leading or trailing whitespace, no line breaks and no <, > or ".`,
	valid: func(value string) bool {
		return value != "" && value == strings.TrimSpace(value) && utf8.RuneCountInString(value) <= 100 &&
			!strings.ContainsAny(value, `<>"`) && !strings.ContainsFunc(value, unicode.IsControl)
	},
}}

var senderLocalPart = regexp.MustCompile("^[A-Za-z0-9!#$%&'*+/=?^_`{|}~-]+(\\.[A-Za-z0-9!#$%&'*+/=?^_`{|}~-]+)*$")

var senderAddressValidator = []validator.String{stringCheck{
	description: "Use an email address such as hello@example.com, without a name.",
	valid: func(value string) bool {
		local, domain, _ := strings.Cut(value, "@")
		return len(value) <= 254 && len(local) <= 64 && senderLocalPart.MatchString(local) &&
			len(domain) <= 200 && signInHost.MatchString(strings.ToLower(domain))
	},
}}

type projectMailServerResource struct{ resourceClient }

type projectMailServerModel struct {
	ProjectNumber   types.String `tfsdk:"project_number"`
	Host            types.String `tfsdk:"host"`
	Port            types.Int64  `tfsdk:"port"`
	TLS             types.String `tfsdk:"tls"`
	Username        types.String `tfsdk:"username"`
	Password        types.String `tfsdk:"password_wo"`
	PasswordVersion types.Int64  `tfsdk:"password_version"`
	SenderName      types.String `tfsdk:"sender_name"`
	SenderAddress   types.String `tfsdk:"sender_address"`
	Status          types.String `tfsdk:"status"`
}

type projectMailServerInput struct {
	Host          string `json:"host"`
	Port          int64  `json:"port"`
	TLS           string `json:"tls"`
	Username      string `json:"username"`
	Password      string `json:"password,omitempty"`
	SenderName    string `json:"sender_name"`
	SenderAddress string `json:"sender_address"`
}

type mailServerRecord struct {
	Host          string `json:"host"`
	Port          int64  `json:"port"`
	TLS           string `json:"tls"`
	Username      string `json:"username"`
	SenderName    string `json:"sender_name"`
	SenderAddress string `json:"sender_address"`
}

type mailSettingsRecord struct {
	Pending           *mailServerRecord `json:"pending"`
	Current           *mailServerRecord `json:"current"`
	PlatformMail      *bool             `json:"platform_mail"`
	PlatformMailLimit *int64            `json:"platform_mail_limit"`
}

func (record mailSettingsRecord) server() (*mailServerRecord, string) {
	if record.Pending == nil && record.Current != nil {
		return record.Current, "current"
	}
	return record.Pending, "pending"
}

func mailSettings(ctx context.Context, api adminAPI, project types.String) (mailSettingsRecord, error) {
	var record mailSettingsRecord
	err := api.Do(ctx, http.MethodGet, mailSettingsPath(project), nil, &record)
	server, _ := record.server()
	if err == nil && (record.PlatformMail == nil || server != nil && server.Host == "") {
		err = errIncompleteAnswer
	}
	return record, err
}

func mailSettingsPath(project types.String) string {
	return resourcePath("/projects", project) + "/mail-settings"
}

func NewProjectMailServerResource() resource.Resource { return &projectMailServerResource{} }

func (r *projectMailServerResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_project_mail_server"
}

func (r *projectMailServerResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "The own mail server of a project. An apply saves it as pending. It sends mail only after an operator sends a test mail and confirms its code in Business; until then nothing changes in how the project sends. Only an operator service account can manage it, and the built-in project has none.",
		Attributes: map[string]schema.Attribute{
			"project_number":   schema.StringAttribute{Validators: numberValidator, Required: true, PlanModifiers: replaceOnChange, Description: "The 16-digit number of the project."},
			"host":             schema.StringAttribute{Validators: hostValidator, Required: true, Description: "Public DNS name of the server in lowercase. Another host, port, tls or username needs the password and a higher password_version."},
			"port":             schema.Int64Attribute{Required: true, Description: "465, 587 or 2525."},
			"tls":              schema.StringAttribute{Validators: oneOf("implicit", "starttls"), Required: true, Description: "implicit for port 465, starttls for ports 587 and 2525."},
			"username":         schema.StringAttribute{Validators: mailUsernameValidator, Required: true},
			"password_wo":      schema.StringAttribute{Validators: mailPasswordValidator, Required: true, Sensitive: true, WriteOnly: true, Description: "Password of the server. It is not kept in the plan or the state."},
			"password_version": schema.Int64Attribute{Required: true, Description: "Positive revision of the write-only password. Increment it to send the password again."},
			"sender_name":      schema.StringAttribute{Validators: senderNameValidator, Required: true, Description: "Name that the reader sees."},
			"sender_address":   schema.StringAttribute{Validators: senderAddressValidator, Required: true, Description: "Address that the mail comes from."},
			"status":           schema.StringAttribute{Computed: true, Description: "pending until an operator confirms the server in Business, then current."},
		},
	}
}

func (m projectMailServerModel) portProblem() string {
	port := m.Port.ValueInt64()
	switch {
	case m.Port.IsUnknown():
		return ""
	case port != 465 && port != 587 && port != 2525:
		return "Use port 465, 587 or 2525."
	case m.TLS.IsUnknown():
		return ""
	case (port == 465) != (m.TLS.ValueString() == "implicit"):
		return `Port 465 needs tls = "implicit". Ports 587 and 2525 need tls = "starttls".`
	}
	return ""
}

func (m projectMailServerModel) otherServer(state projectMailServerModel) bool {
	return !m.Host.IsUnknown() && !m.Host.Equal(state.Host) ||
		!m.Port.IsUnknown() && !m.Port.Equal(state.Port) ||
		!m.TLS.IsUnknown() && !m.TLS.Equal(state.TLS) ||
		!m.Username.IsUnknown() && !m.Username.Equal(state.Username)
}

// ModifyPlan refuses another server without its password, which CentarisOne would refuse during the apply.
func (r *projectMailServerResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	var plan projectMailServerModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if problem := plan.portProblem(); problem != "" {
		resp.Diagnostics.AddAttributeError(path.Root("port"), "Invalid CentarisOne mail server", problem)
	}
	if plan.PasswordVersion.IsUnknown() {
		return
	}
	refuse := func(detail string) {
		resp.Diagnostics.AddAttributeError(path.Root("password_version"), "Invalid CentarisOne password version", detail)
	}
	version := plan.PasswordVersion.ValueInt64()
	if version < 1 {
		refuse("Use a positive password_version.")
		return
	}
	if req.State.Raw.IsNull() {
		return
	}
	var state projectMailServerModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || !plan.ProjectNumber.Equal(state.ProjectNumber) {
		return
	}
	switch {
	case version < state.PasswordVersion.ValueInt64():
		refuse("Increment password_version to send the password again.")
	case plan.otherServer(state) && plan.PasswordVersion.Equal(state.PasswordVersion):
		refuse("Another host, port, tls or username needs the password. Set password_wo to the password of that server and increment password_version. If you did not change them, somebody saved another server outside Terraform.")
	}
}

func (r *projectMailServerResource) save(ctx context.Context, model *projectMailServerModel, password types.String) error {
	model.Password = types.StringNull()
	input := projectMailServerInput{
		model.Host.ValueString(), model.Port.ValueInt64(), model.TLS.ValueString(), model.Username.ValueString(),
		password.ValueString(), model.SenderName.ValueString(), model.SenderAddress.ValueString(),
	}
	var record mailSettingsRecord
	err := r.api.Do(ctx, http.MethodPut, mailSettingsPath(model.ProjectNumber), input, &record)
	_, status := record.server()
	model.Status = types.StringValue(status)
	return err
}

func configuredPassword(ctx context.Context, config tfsdk.Config, diags *diag.Diagnostics) types.String {
	var password types.String
	diags.Append(config.GetAttribute(ctx, path.Root("password_wo"), &password)...)
	if !diags.HasError() && password.ValueString() == "" {
		diags.AddAttributeError(path.Root("password_wo"), "Missing CentarisOne mail password", "Set password_wo to the password of the mail server.")
	}
	return password
}

func (r *projectMailServerResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	const action = "Set CentarisOne mail server of a project"
	var plan projectMailServerModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || !clientReady(r.api, &resp.Diagnostics) {
		return
	}
	password := configuredPassword(ctx, req.Config, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	importHint := "import it with " + plan.ProjectNumber.ValueString() + "."
	// The PUT below would take over a server that somebody else set.
	settings, err := mailSettings(ctx, r.api, plan.ProjectNumber)
	if err != nil {
		addAPIError(&resp.Diagnostics, action, err)
		return
	}
	if server, _ := settings.server(); server != nil {
		resp.Diagnostics.AddError(action, "The project already has a mail server. To manage it here, "+importHint)
		return
	}
	if err := r.save(ctx, &plan, password); err != nil {
		detail := err.Error()
		if client.IsUnconfirmed(err) {
			detail += "\n\nCentarisOne may have saved it. If it exists, " + importHint
		}
		resp.Diagnostics.AddError(action, detail)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *projectMailServerResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state projectMailServerModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || !clientReady(r.api, &resp.Diagnostics) {
		return
	}
	settings, err := mailSettings(ctx, r.api, state.ProjectNumber)
	server, status := settings.server()
	if client.IsNotFound(err) || err == nil && server == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, "Read CentarisOne mail server of a project", err)
		return
	}
	state.Host, state.Port, state.TLS = types.StringValue(server.Host), types.Int64Value(server.Port), types.StringValue(server.TLS)
	state.Username = types.StringValue(server.Username)
	state.SenderName, state.SenderAddress = types.StringValue(server.SenderName), types.StringValue(server.SenderAddress)
	state.Status = types.StringValue(status)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *projectMailServerResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state projectMailServerModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || !clientReady(r.api, &resp.Diagnostics) {
		return
	}
	password := types.StringNull()
	if !plan.PasswordVersion.Equal(state.PasswordVersion) {
		password = configuredPassword(ctx, req.Config, &resp.Diagnostics)
		if resp.Diagnostics.HasError() {
			return
		}
	}
	if err := r.save(ctx, &plan, password); err != nil {
		detail := err.Error()
		if client.IsUnconfirmed(err) {
			detail += "\n\nCentarisOne may have saved the new server. Apply again to set it for certain."
		}
		resp.Diagnostics.AddError("Update CentarisOne mail server of a project", detail)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *projectMailServerResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state projectMailServerModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || !clientReady(r.api, &resp.Diagnostics) {
		return
	}
	if err := r.api.Do(ctx, http.MethodDelete, mailSettingsPath(state.ProjectNumber), nil, nil); err != nil && !client.IsNotFound(err) {
		addAPIError(&resp.Diagnostics, "Remove CentarisOne mail server of a project", err)
	}
}

func (r *projectMailServerResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importProjectNumber(ctx, req, resp)
}
