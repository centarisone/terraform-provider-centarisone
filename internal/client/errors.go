package client

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
)

const redacted = "[redacted]"

// Error is an answer of the admin API other than success.
type Error struct {
	Status    int
	Code      string
	Message   string
	Fields    []FieldError
	RequestID string

	retryAfter time.Duration
}

type FieldError struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

func (e *Error) Error() string {
	var text strings.Builder
	fmt.Fprintf(&text, "HTTP %d", e.Status)
	if e.Code != "" {
		text.WriteString(" " + e.Code)
	}
	if e.Message != "" {
		text.WriteString(": " + e.Message)
	}
	for _, field := range e.Fields {
		fmt.Fprintf(&text, "\n- %s: %s", field.Field, field.Message)
	}
	if e.RequestID != "" {
		text.WriteString("\nRequest ID: " + e.RequestID)
	}
	return text.String()
}

func IsNotFound(err error) bool {
	var answer *Error
	return errors.As(err, &answer) && answer.Status == http.StatusNotFound
}

// NamesField reports whether CentarisOne refused the request because of field.
func NamesField(err error, field string) bool {
	var answer *Error
	return errors.As(err, &answer) &&
		slices.ContainsFunc(answer.Fields, func(f FieldError) bool { return f.Field == field })
}

func parseError(response *http.Response, body []byte, secrets []string) *Error {
	var envelope struct {
		Code    string       `json:"code"`
		Message string       `json:"message"`
		Errors  []FieldError `json:"errors"`
	}
	answer := &Error{Status: response.StatusCode, RequestID: hide(response.Header.Get("X-Request-Id"), secrets), retryAfter: retryAfter(response.Header)}
	if json.Unmarshal(body, &envelope) != nil {
		return answer
	}
	answer.Code, answer.Message = hide(envelope.Code, secrets), hide(envelope.Message, secrets)
	for _, field := range envelope.Errors {
		answer.Fields = append(answer.Fields, FieldError{hide(field.Field, secrets), hide(field.Message, secrets)})
	}
	return answer
}

func hide(text string, secrets []string) string {
	for _, secret := range secrets {
		if secret != "" {
			text = strings.ReplaceAll(text, secret, redacted)
		}
	}
	return text
}

// secretsIn returns the client secret that a request carries, if any.
func secretsIn(payload []byte) []string {
	var sent struct {
		ClientSecret string `json:"client_secret"`
	}
	_ = json.Unmarshal(payload, &sent)
	return []string{sent.ClientSecret}
}
