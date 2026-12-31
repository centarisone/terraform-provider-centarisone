package provider

import (
	"slices"
	"testing"

	"github.com/centarisone/terraform-provider-centarisone/internal/client"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

func clearAuthEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		"CENTARISONE_ISSUER",
		"CENTARISONE_CLIENT_ID",
		"CENTARISONE_CLIENT_SECRET",
	} {
		t.Setenv(key, "")
	}
}

func configureProvider(t *testing.T, values map[string]string) provider.ConfigureResponse {
	t.Helper()
	p := &centarisOneProvider{version: "test"}
	schemaResp := &provider.SchemaResponse{}
	p.Schema(t.Context(), provider.SchemaRequest{}, schemaResp)
	attrs := map[string]tftypes.Value{}
	for name := range schemaResp.Schema.Attributes {
		if value, ok := values[name]; ok {
			attrs[name] = tftypes.NewValue(tftypes.String, value)
		} else {
			attrs[name] = tftypes.NewValue(tftypes.String, nil)
		}
	}
	raw := tftypes.NewValue(schemaResp.Schema.Type().TerraformType(t.Context()), attrs)
	resp := &provider.ConfigureResponse{}
	p.Configure(t.Context(), provider.ConfigureRequest{
		Config: tfsdk.Config{Schema: schemaResp.Schema, Raw: raw},
	}, resp)
	return *resp
}

func TestConfigureNeedsAServiceAccount(t *testing.T) {
	account := map[string]string{
		"issuer":        "https://id.example.test",
		"client_id":     "client",
		"client_secret": "secret",
	}
	tests := []struct {
		name    string
		values  map[string]string
		env     map[string]string
		wantErr bool
	}{
		{name: "all three", values: account},
		{name: "one is missing", values: map[string]string{"issuer": "https://id.example.test", "client_id": "client"}, wantErr: true},
		{name: "none", wantErr: true},
		{
			name: "from the environment",
			env: map[string]string{
				"CENTARISONE_ISSUER":        "https://id.example.test",
				"CENTARISONE_CLIENT_ID":     "client",
				"CENTARISONE_CLIENT_SECRET": "secret",
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			clearAuthEnv(t)
			for key, value := range test.env {
				t.Setenv(key, value)
			}
			resp := configureProvider(t, test.values)
			if test.wantErr {
				if !resp.Diagnostics.HasError() || resp.ResourceData != nil || resp.DataSourceData != nil {
					t.Fatalf("expected a diagnostic and no client, data=%T", resp.ResourceData)
				}
				return
			}
			if resp.Diagnostics.HasError() {
				t.Fatalf("diagnostics: %v", resp.Diagnostics)
			}
			if _, ok := resp.ResourceData.(*client.Client); !ok {
				t.Fatalf("ResourceData type %T", resp.ResourceData)
			}
			if _, ok := resp.DataSourceData.(*client.Client); !ok {
				t.Fatalf("DataSourceData type %T", resp.DataSourceData)
			}
		})
	}
}

func TestProviderHasNoAPIKey(t *testing.T) {
	var described provider.SchemaResponse
	(&centarisOneProvider{}).Schema(t.Context(), provider.SchemaRequest{}, &described)
	for _, name := range []string{"api_key", "endpoint"} {
		if _, found := described.Schema.Attributes[name]; found {
			t.Errorf("the provider still has %s", name)
		}
	}
}

func TestConfigureRejectsInvalidIssuer(t *testing.T) {
	clearAuthEnv(t)
	resp := configureProvider(t, map[string]string{
		"issuer":        "http://id.example.test",
		"client_id":     "client",
		"client_secret": "secret",
	})
	if !resp.Diagnostics.HasError() || resp.ResourceData != nil {
		t.Fatal("expected a diagnostic for an invalid issuer")
	}
}

func TestResourceRefusesAnotherClient(t *testing.T) {
	project := &projectResource{}
	var configured resource.ConfigureResponse
	project.Configure(t.Context(), resource.ConfigureRequest{ProviderData: "wrong"}, &configured)
	if !configured.Diagnostics.HasError() || project.api != nil {
		t.Fatal("expected AddError and no client")
	}

	source := &organizationDataSource{}
	var sourceConfigured datasource.ConfigureResponse
	source.Configure(t.Context(), datasource.ConfigureRequest{ProviderData: "wrong"}, &sourceConfigured)
	if !sourceConfigured.Diagnostics.HasError() || source.api != nil {
		t.Fatal("expected the data source to AddError")
	}

	schemaResp := &resource.SchemaResponse{}
	project.Schema(t.Context(), resource.SchemaRequest{}, schemaResp)
	attrs := map[string]tftypes.Value{}
	for name, value := range map[string]string{"project_number": "project", "slug": "project", "name": "Project", "status": "active"} {
		attrs[name] = tftypes.NewValue(tftypes.String, value)
	}
	attrs["email_password_enabled"] = tftypes.NewValue(tftypes.Bool, true)
	var create resource.CreateResponse
	project.Create(t.Context(), resource.CreateRequest{
		Plan: tfsdk.Plan{
			Schema: schemaResp.Schema,
			Raw:    tftypes.NewValue(schemaResp.Schema.Type().TerraformType(t.Context()), attrs),
		},
	}, &create)
	if !create.Diagnostics.HasError() {
		t.Fatal("expected Create to AddError")
	}
}

func TestResourceTakesTheConfiguredClient(t *testing.T) {
	clearAuthEnv(t)
	resp := configureProvider(t, map[string]string{
		"issuer":        "https://id.example.test",
		"client_id":     "client",
		"client_secret": "secret",
	})
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	project := &projectResource{}
	var configured resource.ConfigureResponse
	project.Configure(t.Context(), resource.ConfigureRequest{ProviderData: resp.ResourceData}, &configured)
	if configured.Diagnostics.HasError() || project.api == nil {
		t.Fatal("expected the configured client")
	}
}

func TestProviderOffersEveryResource(t *testing.T) {
	var names []string
	for _, create := range (&centarisOneProvider{}).Resources(t.Context()) {
		var resp resource.MetadataResponse
		create().Metadata(t.Context(), resource.MetadataRequest{ProviderTypeName: "centarisone"}, &resp)
		names = append(names, resp.TypeName)
	}
	want := []string{
		"centarisone_project",
		"centarisone_project_domain",
		"centarisone_project_identity_provider",
		"centarisone_project_mail_server",
		"centarisone_project_platform_mail",
		"centarisone_permission",
		"centarisone_role",
		"centarisone_policy",
		"centarisone_group",
		"centarisone_organization_subscription",
		"centarisone_oidc_application",
		"centarisone_application_service_account",
	}
	if !slices.Equal(names, want) {
		t.Fatalf("resources = %q", names)
	}
}
