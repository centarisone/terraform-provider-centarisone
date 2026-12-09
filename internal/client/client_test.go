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

func TestClientStatusErrorOmitsResponseBody(t *testing.T) {
	api, err := New("https://id.example.test", "test-client", "test-secret")
	if err != nil {
		t.Fatal(err)
	}
	api.httpClient.Transport = transportFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/oauth/v2/token" {
			return response(200, `{"access_token":"test-token","expires_in":60}`), nil
		}
		return response(404, `{"message":"private resource metadata"}`), nil
	})
	err = api.Do(context.Background(), http.MethodGet, "/projects/missing", nil, nil)
	if !IsNotFound(err) || strings.Contains(err.Error(), "private resource") {
		t.Fatalf("unexpected status error: %v", err)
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
