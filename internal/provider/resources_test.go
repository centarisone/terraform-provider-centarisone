package provider

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type subscriptionAPI struct {
	projects []string
	writes   int
}

func (api *subscriptionAPI) Do(_ context.Context, method, endpoint string, input, output any) error {
	if endpoint != "/organizations/operator" {
		return fmt.Errorf("unexpected endpoint %s", endpoint)
	}
	switch method {
	case http.MethodGet:
		output.(*organizationRecord).ProjectNumbers = slices.Clone(api.projects)
		return nil
	case http.MethodPatch:
		api.projects = slices.Clone(input.(map[string][]string)["project_numbers"])
		api.writes++
		return nil
	default:
		return fmt.Errorf("unexpected method %s", method)
	}
}

func TestOrganizationSubscriptionPreservesExistingProjects(t *testing.T) {
	api := &subscriptionAPI{projects: []string{"existing"}}
	resource := &organizationSubscriptionResource{resourceClient{api: api}}
	model := organizationSubscriptionModel{types.StringValue("operator"), types.StringValue("new")}
	for _, add := range []bool{true, true, false, false} {
		if err := resource.setSubscription(t.Context(), model, add); err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Equal(api.projects, []string{"existing"}) || api.writes != 2 {
		t.Fatalf("projects = %v, writes = %d", api.projects, api.writes)
	}
}

func TestOrganizationSubscriptionsSerializeUpdates(t *testing.T) {
	api := &subscriptionAPI{projects: []string{"existing"}}
	var workers sync.WaitGroup
	for _, project := range []string{"first", "second"} {
		workers.Go(func() {
			resource := &organizationSubscriptionResource{resourceClient{api: api}}
			model := organizationSubscriptionModel{types.StringValue("operator"), types.StringValue(project)}
			if err := resource.setSubscription(t.Context(), model, true); err != nil {
				t.Error(err)
			}
		})
	}
	workers.Wait()
	if !slices.Equal(api.projects[:1], []string{"existing"}) ||
		!slices.Contains(api.projects, "first") || !slices.Contains(api.projects, "second") {
		t.Fatalf("projects = %v", api.projects)
	}
}

func TestOIDCReadPreservesVersionWithoutStoringSecret(t *testing.T) {
	state := oidcApplicationModel{
		ClientSecret:        types.StringValue("test-only"),
		ClientSecretVersion: types.Int64Value(2),
	}
	record := oidcApplicationRecord{Protocol: "oidc", ClientID: "external-client-id"}
	var diags diag.Diagnostics
	record.populate(t.Context(), &state, &diags)
	if diags.HasError() || !state.ClientSecret.IsNull() || state.ClientSecretVersion.ValueInt64() != 2 {
		t.Fatalf("expected an empty write-only field and the original version")
	}
	if state.RedirectURIs.IsNull() || state.IdentityProviders.IsNull() || state.ClientID.ValueString() != record.ClientID {
		t.Fatalf("expected an ID and empty collections")
	}
}
