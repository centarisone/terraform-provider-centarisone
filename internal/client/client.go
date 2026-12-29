package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const maxResponse = 8 << 20

type Client struct {
	issuer, clientID, clientSecret string
	httpClient                     *http.Client
	mu                             sync.Mutex
	token                          string
	expires                        time.Time
}

func New(issuer, clientID, clientSecret string) (*Client, error) {
	parsed, err := url.Parse(issuer)
	if err != nil || parsed.Hostname() == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.ForceQuery {
		return nil, errors.New("issuer must be an absolute URL without credentials, query, or fragment")
	}
	host := parsed.Hostname()
	loopback := host == "localhost" || host == "127.0.0.1" || host == "::1"
	if parsed.Scheme != "https" && !(parsed.Scheme == "http" && loopback) {
		return nil, errors.New("issuer requires HTTPS except on loopback")
	}
	if clientID == "" || clientSecret == "" {
		return nil, errors.New("client ID and client secret are required")
	}
	return &Client{
		issuer: strings.TrimRight(issuer, "/"), clientID: clientID, clientSecret: clientSecret,
		httpClient: &http.Client{
			Timeout:       30 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

type statusError struct{ status int }

func (e statusError) Error() string { return fmt.Sprintf("HTTP %d", e.status) }

func IsNotFound(err error) bool { return hasStatus(err, http.StatusNotFound) }

func IsConflict(err error) bool { return hasStatus(err, http.StatusConflict) }

func hasStatus(err error, want int) bool {
	var status statusError
	return errors.As(err, &status) && status.status == want
}

func (c *Client) accessToken(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Now().Before(c.expires) {
		return c.token, nil
	}
	form := url.Values{"grant_type": {"client_credentials"}}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.issuer+"/oauth/v2/token", strings.NewReader(form.Encode()))
	if err != nil {
		return "", errors.New("construct token request")
	}
	request.SetBasicAuth(c.clientID, c.clientSecret)
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response, err := c.httpClient.Do(request)
	if err != nil {
		return "", errors.New("send CentarisOne token request")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("CentarisOne token request: HTTP %d", response.StatusCode)
	}
	var token struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int64  `json:"expires_in"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, maxResponse)).Decode(&token); err != nil || token.AccessToken == "" || token.ExpiresIn < 1 || token.ExpiresIn > int64((365*24*time.Hour)/time.Second) {
		return "", errors.New("invalid CentarisOne token response")
	}
	c.token = token.AccessToken
	lifetime := time.Duration(token.ExpiresIn) * time.Second
	c.expires = time.Now().Add(lifetime - min(lifetime/10, 30*time.Second))
	return c.token, nil
}

func (c *Client) Do(ctx context.Context, method, path string, input, output any) error {
	var payload []byte
	if input != nil {
		var err error
		payload, err = json.Marshal(input)
		if err != nil {
			return errors.New("encode CentarisOne request")
		}
	}
	for attempt := 0; attempt < 2; attempt++ {
		token, err := c.accessToken(ctx)
		if err != nil {
			return err
		}
		err = c.send(ctx, method, path, payload, token, output)
		var status statusError
		if attempt != 0 || !errors.As(err, &status) || status.status != http.StatusUnauthorized {
			return err
		}
		c.mu.Lock()
		if c.token == token {
			c.expires = time.Time{}
		}
		c.mu.Unlock()
	}
	return errors.New("CentarisOne authentication failed")
}

func (c *Client) send(ctx context.Context, method, path string, payload []byte, token string, output any) error {
	request, err := http.NewRequestWithContext(ctx, method, c.issuer+"/api/v1"+path, bytes.NewReader(payload))
	if err != nil {
		return errors.New("construct CentarisOne API request")
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Accept", "application/json")
	if payload != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := c.httpClient.Do(request)
	if err != nil {
		return errors.New("send CentarisOne API request")
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return statusError{status: response.StatusCode}
	}
	if output == nil {
		return nil
	}
	var envelope struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, maxResponse)).Decode(&envelope); err != nil || len(envelope.Data) == 0 || bytes.Equal(envelope.Data, []byte("null")) {
		return errors.New("invalid CentarisOne response envelope")
	}
	if err := json.Unmarshal(envelope.Data, output); err != nil {
		return errors.New("invalid CentarisOne response data")
	}
	return nil
}
