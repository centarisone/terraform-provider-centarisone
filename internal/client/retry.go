package client

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"time"
)

const (
	maxTries      = 3
	firstDelay    = time.Second
	maxRetryAfter = time.Minute
	keyInProgress = "key_in_progress"
)

// lostError is a request without an answer. sent is false when it cannot have reached the server.
type lostError struct {
	action string
	sent   bool
}

func (e *lostError) Error() string { return e.action + ": no answer" }

// tokenError is a refusal of the token endpoint. The request itself was not sent.
type tokenError struct {
	status     int
	retryAfter time.Duration
}

func (e *tokenError) Error() string {
	return fmt.Sprintf("CentarisOne token request: HTTP %d", e.status)
}

func lost(action string, err error) error {
	var dial *net.OpError
	return &lostError{action: action, sent: !errors.As(err, &dial) || dial.Op != "dial"}
}

// unconfirmedError is a write that failed, although CentarisOne may have done it.
type unconfirmedError struct{ cause error }

func (e *unconfirmedError) Error() string { return e.cause.Error() }

func (e *unconfirmedError) Unwrap() error { return e.cause }

// IsUnconfirmed reports whether CentarisOne may have done the write that returned err.
func IsUnconfirmed(err error) bool {
	var unconfirmed *unconfirmedError
	return errors.As(err, &unconfirmed)
}

func mayHaveRun(err error) bool {
	if IsUnconfirmed(err) {
		return true
	}
	var missing *lostError
	if errors.As(err, &missing) {
		return missing.sent
	}
	var answer *Error
	return errors.As(err, &answer) && (answer.Status >= http.StatusInternalServerError || answer.Code == keyInProgress)
}

func worthAnotherTry(err error) bool {
	var missing *lostError
	if errors.As(err, &missing) {
		return true
	}
	var refused *tokenError
	if errors.As(err, &refused) {
		return temporary(refused.status)
	}
	var answer *Error
	return errors.As(err, &answer) && (temporary(answer.Status) || answer.Code == keyInProgress)
}

func temporary(status int) bool {
	return status == http.StatusTooManyRequests || status == http.StatusBadGateway ||
		status == http.StatusServiceUnavailable || status == http.StatusGatewayTimeout
}

func delayBefore(try int, err error) time.Duration {
	var refused *tokenError
	if errors.As(err, &refused) && refused.retryAfter > 0 {
		return refused.retryAfter
	}
	var answer *Error
	if errors.As(err, &answer) && answer.retryAfter > 0 {
		return answer.retryAfter
	}
	return firstDelay << (try - 1)
}

func retryAfter(header http.Header) time.Duration {
	seconds, err := strconv.Atoi(header.Get("Retry-After"))
	if err != nil || seconds < 0 {
		return 0
	}
	return time.Duration(min(seconds, int(maxRetryAfter/time.Second))) * time.Second
}

func sleep(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
