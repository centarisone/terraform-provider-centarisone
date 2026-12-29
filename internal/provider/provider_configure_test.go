package provider

import (
	"testing"

	"github.com/centarisone/centarisone-go"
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
		"CENTARIS_API_KEY",
		"CENTARIS_ENDPOINT",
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

func TestConfigureAuthSets(t *testing.T) {
	oidc := map[string]string{
		"issuer":        "https://id.example.test",
		"client_id":     "client",
		"client_secret": "secret",
	}
	both := map[string]string{
		"issuer":        "https://id.example.test",
		"client_id":     "client",
		"client_secret": "secret",
		"api_key":       "sk_test_both",
		"endpoint":      "https://api.example.test",
	}
	tests := []struct {
		name     string
		values   map[string]string
		env      map[string]string
		wantOIDC bool
		wantSDK  bool
		wantErr  bool
	}{
		{name: "oidc only", values: oidc, wantOIDC: true},
		{name: "api key only", values: map[string]string{"api_key": "sk_test_only"}, wantSDK: true},
		{name: "both", values: both, wantOIDC: true, wantSDK: true},
		{name: "partial oidc", values: map[string]string{"issuer": "https://id.example.test", "client_id": "client", "api_key": "sk_test_partial"}, wantErr: true},
		{name: "neither", wantErr: true},
		{name: "endpoint only", values: map[string]string{"endpoint": "https://api.example.test"}, wantErr: true},
		{
			name: "oidc from env",
			env: map[string]string{
				"CENTARISONE_ISSUER":        "https://id.example.test",
				"CENTARISONE_CLIENT_ID":     "client",
				"CENTARISONE_CLIENT_SECRET": "secret",
			},
			wantOIDC: true,
		},
		{name: "api key from env", env: map[string]string{"CENTARIS_API_KEY": "sk_test_env"}, wantSDK: true},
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
					t.Fatalf("expected a diagnostic and no clients, data=%T", resp.ResourceData)
				}
				return
			}
			if resp.Diagnostics.HasError() {
				t.Fatalf("diagnostics: %v", resp.Diagnostics)
			}
			clients, ok := resp.ResourceData.(*providerClients)
			if !ok {
				t.Fatalf("ResourceData type %T", resp.ResourceData)
			}
			if _, ok := resp.DataSourceData.(*providerClients); !ok {
				t.Fatalf("DataSourceData type %T", resp.DataSourceData)
			}
			if (clients.OIDC != nil) != test.wantOIDC || (clients.SDK != nil) != test.wantSDK {
				t.Fatalf("oidc set=%t sdk set=%t", clients.OIDC != nil, clients.SDK != nil)
			}
		})
	}
}

func TestConfigureRejectsInvalidIssuer(t *testing.T) {
	clearAuthEnv(t)
	resp := configureProvider(t, map[string]string{
		"issuer":        "http://id.example.test",
		"client_id":     "client",
		"client_secret": "secret",
		"api_key":       "sk_test_invalid_issuer",
	})
	if !resp.Diagnostics.HasError() || resp.ResourceData != nil {
		t.Fatal("expected a diagnostic for an invalid issuer")
	}
}

func TestExistingResourceRequiresOIDCClient(t *testing.T) {
	clearAuthEnv(t)
	resp := configureProvider(t, map[string]string{"api_key": "sk_test_only"})
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}

	project := &projectResource{}
	var configured resource.ConfigureResponse
	project.Configure(t.Context(), resource.ConfigureRequest{ProviderData: resp.ResourceData}, &configured)
	if !configured.Diagnostics.HasError() || project.api != nil {
		t.Fatal("expected AddError and no OIDC client")
	}

	source := &organizationDataSource{}
	var sourceConfigured datasource.ConfigureResponse
	source.Configure(t.Context(), datasource.ConfigureRequest{ProviderData: resp.DataSourceData}, &sourceConfigured)
	if !sourceConfigured.Diagnostics.HasError() || source.api != nil {
		t.Fatal("expected the data source to AddError")
	}

	schemaResp := &resource.SchemaResponse{}
	project.Schema(t.Context(), resource.SchemaRequest{}, schemaResp)
	attrs := map[string]tftypes.Value{}
	for name, value := range map[string]string{"project_number": "project", "slug": "project", "name": "Project", "status": "active"} {
		attrs[name] = tftypes.NewValue(tftypes.String, value)
	}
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

func TestExistingResourceAcceptsOIDCClient(t *testing.T) {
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
		t.Fatal("expected the OIDC client")
	}
}

func TestConfiguredClientRejectsSDKClientAlone(t *testing.T) {
	project := &projectResource{}
	var configured resource.ConfigureResponse
	project.Configure(t.Context(), resource.ConfigureRequest{ProviderData: centarisone.NewClient("sk_test_wrong")}, &configured)
	if !configured.Diagnostics.HasError() || project.api != nil {
		t.Fatal("expected AddError when ResourceData is only the SDK client")
	}
}
