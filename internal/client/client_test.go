package client

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/iotest"
	"time"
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

func TestErrorHidesOtherFormsOfASecret(t *testing.T) {
	const secret = `~~~???se"cret+of/the%app x&y`
	const credentials = "test-client1:test-secret"
	api := answering(t, 400, "")
	api.clientID = "test-client1"
	tokens := api.httpClient.Transport
	for name, form := range map[string]string{
		"plain":       secret,
		"query":       url.QueryEscape(secret),
		"path":        url.PathEscape(secret),
		"quoted":      strconv.Quote(secret),
		"JSON":        `~~~???se\"cret+of/the%app x\u0026y`,
		"small query": smallEscapes(url.QueryEscape(secret)),
		"small path":  smallEscapes(url.PathEscape(secret)),
		"JSON slash":  `~~~???se\"cret+of\/the%app x\u0026y`,
		"slash only":  `~~~???se\"cret+of\/the%app x&y`,
		"base64 raw":  base64.RawStdEncoding.EncodeToString([]byte(secret)),
		"base64":      base64.StdEncoding.EncodeToString([]byte(secret)),
		"base64 URL":  base64.RawURLEncoding.EncodeToString([]byte(secret)),
		"credentials": base64.StdEncoding.EncodeToString([]byte(credentials)),
	} {
		body, err := json.Marshal(map[string]string{"message": "<" + form + ">"})
		if err != nil {
			t.Fatal(err)
		}
		api.httpClient.Transport = transportFunc(func(req *http.Request) (*http.Response, error) {
			if req.URL.Path == "/oauth/v2/token" {
				return tokens.RoundTrip(req)
			}
			return response(400, string(body)), nil
		})
		err = api.Do(t.Context(), http.MethodPost, "/projects/1/applications", map[string]string{"client_secret": secret}, nil)
		if err == nil || err.Error() != "HTTP 400: <[redacted]>" && err.Error() != `HTTP 400: <"[redacted]">` {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestErrorHidesAPassword(t *testing.T) {
	err := answering(t, 400, `{"message":"no mail-password here"}`).Do(t.Context(), http.MethodPut, "/projects/1/mail-settings", map[string]string{"password": "mail-password"}, nil)
	if err == nil || !strings.HasPrefix(err.Error(), "HTTP 400: no [redacted] here") {
		t.Fatalf("error = %v", err)
	}
}

func TestErrorHidesASecretWithInvisibleCharacters(t *testing.T) {
	for _, secret := range []string{"test-only\u200b", "test\nonly", "\x00test-only"} {
		if got := shown("<"+secret+">", []string{secret}); got != "<[redacted]>" {
			t.Errorf("%q: %q", secret, got)
		}
	}
}

func TestErrorIsSafeForATerminal(t *testing.T) {
	body, err := json.Marshal(map[string]any{
		"message": "red\x1b[31m\x07\r\u202e" + strings.Repeat("m", 2*maxShown),
		"errors":  slices.Repeat([]FieldError{{Field: "slug", Message: "taken"}}, 2*maxFields),
	})
	if err != nil {
		t.Fatal(err)
	}
	err = answering(t, 400, string(body)).Do(t.Context(), http.MethodPost, "/projects", nil, nil)
	if err == nil || strings.ContainsAny(err.Error(), "\x1b\x07\r\u202e") || len(err.Error()) > 2*maxShown || strings.Count(err.Error(), "taken") != maxFields {
		t.Fatalf("err = %q", err)
	}
	if got := shown("req-\xff", nil); got != "req-?" {
		t.Fatalf("request ID = %q", got)
	}
}

func TestCredentialsAreFormEncoded(t *testing.T) {
	api, err := New("https://id.example.test", "test-client", "a+b%c d")
	if err != nil {
		t.Fatal(err)
	}
	var sent string
	api.httpClient.Transport = transportFunc(func(req *http.Request) (*http.Response, error) {
		_, sent, _ = req.BasicAuth()
		return response(401, ""), nil
	})
	_ = api.Do(t.Context(), http.MethodGet, "/projects", nil, nil)
	if sent != "a%2Bb%25c+d" {
		t.Fatalf("sent %q", sent)
	}
}

func TestErrorLeavesOutABodyThatIsNotOfCentarisOne(t *testing.T) {
	err := answering(t, 404, "<html>proxy</html>").Do(t.Context(), http.MethodGet, "/projects/missing", nil, nil)
	if !IsNotFound(err) || strings.Contains(err.Error(), "proxy") {
		t.Fatalf("err = %v", err)
	}
}

func respond(status int, body string, header http.Header) func() (*http.Response, error) {
	return func() (*http.Response, error) {
		answer := response(status, body)
		answer.Header = header
		return answer, nil
	}
}

func TestWritesAreTriedAgainWithTheSameKey(t *testing.T) {
	const made = `{"data":{"id":"1"}}`
	limited := respond(429, `{"code":"too_many_requests"}`, http.Header{"Retry-After": {"7"}})
	busy := respond(409, `{"code":"key_in_progress"}`, nil)
	down := respond(503, "", http.Header{"Retry-After": {"3600"}})
	good := respond(201, made, nil)
	gone := func() (*http.Response, error) { return nil, io.ErrUnexpectedEOF }
	cut := func() (*http.Response, error) {
		answer := response(201, "")
		answer.Body = io.NopCloser(iotest.ErrReader(io.ErrUnexpectedEOF))
		return answer, nil
	}
	unreachable := func() (*http.Response, error) {
		return nil, &net.OpError{Op: "dial", Err: errors.New("refused")}
	}
	tests := []struct {
		name            string
		answers         []func() (*http.Response, error)
		waits           []time.Duration
		wantErr         bool
		wantUnconfirmed bool
	}{
		{name: "rate limit", answers: []func() (*http.Response, error){limited, good}, waits: []time.Duration{7 * time.Second}},
		{name: "still running", answers: []func() (*http.Response, error){gone, busy, good}, waits: []time.Duration{time.Second, 2 * time.Second}},
		{name: "a long wait is cut", answers: []func() (*http.Response, error){down, good}, waits: []time.Duration{time.Minute}},
		{name: "never an answer", answers: []func() (*http.Response, error){gone, gone, gone}, waits: []time.Duration{time.Second, 2 * time.Second}, wantErr: true, wantUnconfirmed: true},
		{name: "refused after a lost answer", answers: []func() (*http.Response, error){gone, respond(409, `{"code":"conflict"}`, nil)}, waits: []time.Duration{time.Second}, wantErr: true, wantUnconfirmed: true},
		{name: "answer cut off", answers: []func() (*http.Response, error){cut, good}, waits: []time.Duration{time.Second}},
		{name: "never finished", answers: []func() (*http.Response, error){busy, busy, busy}, waits: []time.Duration{time.Second, 2 * time.Second}, wantErr: true, wantUnconfirmed: true},
		{name: "never reached", answers: []func() (*http.Response, error){unreachable, unreachable, unreachable}, waits: []time.Duration{time.Second, 2 * time.Second}, wantErr: true},
		{name: "refused", answers: []func() (*http.Response, error){respond(422, "{}", nil)}, wantErr: true},
		{name: "server error", answers: []func() (*http.Response, error){respond(500, "{}", nil)}, wantErr: true, wantUnconfirmed: true},
		{name: "unreadable success", answers: []func() (*http.Response, error){respond(201, "", nil)}, wantErr: true, wantUnconfirmed: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			api := answering(t, 200, "")
			tokens := api.httpClient.Transport
			var keys []string
			api.httpClient.Transport = transportFunc(func(req *http.Request) (*http.Response, error) {
				if req.URL.Path == "/oauth/v2/token" {
					return tokens.RoundTrip(req)
				}
				if body, _ := io.ReadAll(req.Body); string(body) != `{"slug":"shop"}` {
					t.Errorf("body of try %d: %s", len(keys)+1, body)
				}
				keys = append(keys, req.Header.Get("Idempotency-Key"))
				return test.answers[len(keys)-1]()
			})
			var waits []time.Duration
			api.wait = func(_ context.Context, delay time.Duration) error {
				waits = append(waits, delay)
				return nil
			}
			var made struct{ ID string }
			err := api.Do(t.Context(), http.MethodPost, "/projects", map[string]string{"slug": "shop"}, &made)
			if (err != nil) != test.wantErr || IsUnconfirmed(err) != test.wantUnconfirmed {
				t.Fatalf("err = %v, unconfirmed = %t", err, IsUnconfirmed(err))
			}
			if len(keys) != len(test.answers) || keys[0] == "" || len(slices.Compact(keys)) != 1 {
				t.Errorf("keys = %q", keys)
			}
			if !slices.Equal(waits, test.waits) {
				t.Errorf("waits = %v", waits)
			}
		})
	}
}

func TestEachWriteHasItsOwnKeyAndReadsHaveNone(t *testing.T) {
	api := answering(t, 200, `{"data":{}}`)
	answers := api.httpClient.Transport
	var keys []string
	api.httpClient.Transport = transportFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path != "/oauth/v2/token" {
			keys = append(keys, req.Header.Get("Idempotency-Key"))
		}
		return answers.RoundTrip(req)
	})
	for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodPost} {
		if err := api.Do(t.Context(), method, "/projects", nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	if keys[0] != "" || keys[1] == "" || keys[1] == keys[2] {
		t.Fatalf("keys = %q", keys)
	}
}

func TestTokenRequestIsTriedAgainOnlyWhenThatCanHelp(t *testing.T) {
	for status, want := range map[int]int{401: 1, 429: 3, 503: 3} {
		api := answering(t, 200, "")
		tries := 0
		api.httpClient.Transport = transportFunc(func(*http.Request) (*http.Response, error) {
			tries++
			answer := response(status, `{"error_description":"test-secret"}`)
			answer.Header = http.Header{"Retry-After": {"7"}}
			return answer, nil
		})
		api.wait = func(_ context.Context, delay time.Duration) error {
			if delay != 7*time.Second {
				t.Errorf("HTTP %d: waits %v", status, delay)
			}
			return nil
		}
		err := api.Do(t.Context(), http.MethodPost, "/projects", nil, nil)
		if tries != want || err == nil || IsUnconfirmed(err) || err.Error() != fmt.Sprintf("CentarisOne token request: HTTP %d", status) {
			t.Errorf("HTTP %d: %d tries, err = %v", status, tries, err)
		}
	}
}

func TestACancelledRunStopsWaiting(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := sleep(ctx, time.Hour); !errors.Is(err, context.Canceled) {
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
