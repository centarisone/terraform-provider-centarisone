package client

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const (
	redacted  = "[redacted]"
	maxShown  = 1000
	maxFields = 20
)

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

func HasCode(err error, code string) bool {
	var answer *Error
	return errors.As(err, &answer) && answer.Code == code
}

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
	answer := &Error{Status: response.StatusCode, RequestID: shown(response.Header.Get("X-Request-Id"), secrets), retryAfter: retryAfter(response.Header)}
	if json.Unmarshal(body, &envelope) != nil {
		return answer
	}
	answer.Code, answer.Message = shown(envelope.Code, secrets), shown(envelope.Message, secrets)
	for _, field := range envelope.Errors[:min(len(envelope.Errors), maxFields)] {
		answer.Fields = append(answer.Fields, FieldError{shown(field.Field, secrets), shown(field.Message, secrets)})
	}
	return answer
}

func shown(text string, secrets []string) string {
	text = visible(text)
	for _, secret := range secrets {
		if secret == "" {
			continue
		}
		for _, form := range formsOf(secret) {
			text = strings.ReplaceAll(text, visible(form), redacted)
		}
	}
	if runes := []rune(text); len(runes) > maxShown {
		text = string(runes[:maxShown]) + "..."
	}
	return text
}

func formsOf(secret string) []string {
	quoted := strconv.Quote(secret)
	inQuotes := quoted[1 : len(quoted)-1]
	marshaled, _ := json.Marshal(secret)
	inJSON := string(marshaled[1 : len(marshaled)-1])
	inQuery, inPath := url.QueryEscape(secret), url.PathEscape(secret)
	return []string{
		secret,
		inQuery, smallEscapes(inQuery),
		inPath, smallEscapes(inPath),
		inQuotes,
		inJSON, strings.ReplaceAll(inJSON, "/", `\/`), strings.ReplaceAll(inQuotes, "/", `\/`),
		base64.StdEncoding.EncodeToString([]byte(secret)),
		base64.RawStdEncoding.EncodeToString([]byte(secret)),
		base64.RawURLEncoding.EncodeToString([]byte(secret)),
	}
}

var percentEscape = regexp.MustCompile(`%[0-9A-F]{2}`)

func smallEscapes(text string) string {
	return percentEscape.ReplaceAllStringFunc(text, strings.ToLower)
}

func visible(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(text, "?"))
}

func secretsIn(payload []byte) []string {
	var sent struct {
		ClientSecret string `json:"client_secret"`
		Password     string `json:"password"`
	}
	_ = json.Unmarshal(payload, &sent)
	return []string{sent.ClientSecret, sent.Password}
}
