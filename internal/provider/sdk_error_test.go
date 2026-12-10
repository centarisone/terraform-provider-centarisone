package provider

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/centarisone/centarisone-go"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
)

func TestSDKErrorMapping(t *testing.T) {
	apiKey := "api_key"
	endpoint := "endpoint"
	email := "email"
	empty := ""
	tests := []struct {
		name      string
		param     *string
		wantPath  string
		wantPlain bool
	}{
		{name: "api key", param: &apiKey, wantPath: "api_key"},
		{name: "endpoint", param: &endpoint, wantPath: "endpoint"},
		{name: "other param", param: &email, wantPlain: true},
		{name: "empty param", param: &empty, wantPlain: true},
		{name: "nil param", wantPlain: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			apiErr := &centarisone.Error{
				Message:   "request failed",
				Param:     test.param,
				RequestID: "req_01example",
			}
			wrapped := fmt.Errorf("session: %w", apiErr)
			var got *centarisone.Error
			if !errors.As(wrapped, &got) || got.RequestID != apiErr.RequestID {
				t.Fatal("errors.As did not find the SDK error")
			}
			var diags diag.Diagnostics
			addSDKError(&diags, "Read session", wrapped)
			if !diags.HasError() || len(diags) != 1 {
				t.Fatalf("diagnostics: %v", diags)
			}
			if !strings.Contains(diags[0].Detail(), apiErr.RequestID) {
				t.Fatalf("detail %q does not include the request id", diags[0].Detail())
			}
			withPath, ok := diags[0].(diag.DiagnosticWithPath)
			if test.wantPlain {
				if ok {
					t.Fatalf("expected AddError, got path %s", withPath.Path())
				}
				return
			}
			if !ok || !withPath.Path().Equal(path.Root(test.wantPath)) {
				t.Fatalf("path = %v, ok = %t", withPath, ok)
			}
		})
	}
}
