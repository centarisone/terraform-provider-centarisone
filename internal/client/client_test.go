package client

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func response(code int, body string) *http.Response {
	return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body))}
}

func TestClientRefreshesRejectedTokenAndDecodesEnvelope(t *testing.T) {
	api, err := New("https://id.example.test", "test-client", "test-secret")
	if err != nil {
		t.Fatal(err)
	}
	var tokenRequests, projectRequests int
	api.httpClient.Transport = transportFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/oauth/v2/token":
			id, secret, ok := req.BasicAuth()
			if !ok || id != "test-client" || secret != "test-secret" || req.FormValue("grant_type") != "client_credentials" {
				t.Fatal("unexpected token request")
			}
			tokenRequests++
			return response(200, fmt.Sprintf(`{"access_token":"token-%d","expires_in":60}`, tokenRequests)), nil
		case "/api/v1/projects/123":
			projectRequests++
			if req.Header.Get("Authorization") != fmt.Sprintf("Bearer token-%d", tokenRequests) {
				t.Fatal("request did not use the current token")
			}
			if tokenRequests == 1 {
				return response(401, "expired"), nil
			}
			return response(200, `{"data":{"id":"123"}}`), nil
		default:
			return nil, fmt.Errorf("unexpected request path %s", req.URL.Path)
		}
	})
	for range 2 {
		var project struct{ ID string }
		if err := api.Do(context.Background(), http.MethodGet, "/projects/123", nil, &project); err != nil || project.ID != "123" {
			t.Fatalf("project = %+v, err = %v", project, err)
		}
	}
	if tokenRequests != 2 || projectRequests != 3 {
		t.Fatalf("token requests = %d, project requests = %d", tokenRequests, projectRequests)
	}
}

func answering(t *testing.T, status int, body string) *Client {
	t.Helper()
	api, err := New("https://id.example.test", "test-client", "test-secret")
	if err != nil {
		t.Fatal(err)
	}
	api.httpClient.Transport = transportFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/oauth/v2/token" {
			return response(200, `{"access_token":"test-token","expires_in":60}`), nil
		}
		answer := response(status, body)
		answer.Header = http.Header{"X-Request-Id": {"req-1"}}
		return answer, nil
	})
	return api
}

func TestErrorSaysWhatCentarisOneSays(t *testing.T) {
	api := answering(t, 422, `{"type":"invalid_request_error","code":"project_not_found","message":"Some projects were not found.",`+
		`"data":null,"errors":[{"field":"project_numbers","message":"not found"}]}`)
	err := api.Do(t.Context(), http.MethodPatch, "/organizations/1", map[string]string{}, nil)
	want := "HTTP 422 project_not_found: Some projects were not found.\n- project_numbers: not found\nRequest ID: req-1"
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v", err)
	}
	if !NamesField(err, "project_numbers") || NamesField(err, "slug") || IsNotFound(err) {
		t.Fatalf("wrong kind of error: %v", err)
	}
}

func TestErrorHidesSecrets(t *testing.T) {
	const appSecret = "secret-of-the-application"
	repeated := "test-token test-secret " + appSecret
	api := answering(t, 400, fmt.Sprintf(`{"code":%q,"message":%q,"errors":[{"field":%q,"message":%q}]}`, repeated, repeated, repeated, repeated))
	err := api.Do(t.Context(), http.MethodPost, "/projects/1/applications", map[string]any{"client_secret": appSecret}, nil)
	if err == nil || !strings.Contains(err.Error(), "[redacted] [redacted] [redacted]") {
		t.Fatalf("err = %v", err)
	}
	for _, secret := range []string{"test-token", "test-secret", appSecret} {
		if strings.Contains(err.Error(), secret) {
			t.Errorf("the error shows %s", secret)
		}
	}
}

func TestErrorLeavesOutABodyThatIsNotOfCentarisOne(t *testing.T) {
	err := answering(t, 404, "<html>proxy</html>").Do(t.Context(), http.MethodGet, "/projects/missing", nil, nil)
	if !IsNotFound(err) || strings.Contains(err.Error(), "proxy") {
		t.Fatalf("err = %v", err)
	}
}

func TestIssuerRequiresTLSExceptOnLoopback(t *testing.T) {
	for _, issuer := range []string{"http://id.example.test", "https://user:pass@id.example.test", "https://id.example.test?q=value"} {
		if _, err := New(issuer, "test-client", "test-secret"); err == nil {
			t.Fatalf("accepted issuer %s", issuer)
		}
	}
	if _, err := New("http://127.0.0.1:8080", "test-client", "test-secret"); err != nil {
		t.Fatal(err)
	}
}
