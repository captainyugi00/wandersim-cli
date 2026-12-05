package domain

import (
	"fmt"
	"net/http"

	"github.com/captainyugi00/wandersim-cli/internal/enum"
)

// APIErrorCode is the code of an error the wandersim API returned.
type APIErrorCode uint8

// API error codes, as the API documents them. APIModelError covers
// errors the model itself returned, which are passed through with their
// own message; APIUnknown covers any code this build does not know.
const (
	APIUnknown APIErrorCode = iota
	APIInvalidRequest
	APIInvalidKey
	APIInsufficientBalance
	APIAccountSuspended
	APIModelNotFound
	APITooManyRequests
	APIUpstreamUnavailable
	APIModelUnavailable
	APIModelError
)

var apiErrorCodes = enum.New[APIErrorCode]("api error code",
	"unknown", "invalid_request", "invalid_api_key", "insufficient_balance", "account_suspended",
	"model_not_found", "too_many_requests", "upstream_unavailable", "model_unavailable", "model_error")

func (c APIErrorCode) String() string                { return apiErrorCodes.Name(c) }
func (c APIErrorCode) Valid() bool                   { return apiErrorCodes.Valid(c) }
func (c APIErrorCode) MarshalText() ([]byte, error)  { return []byte(c.String()), nil }
func (c *APIErrorCode) UnmarshalText(b []byte) error { return apiErrorCodes.Unmarshal(c, b) }
func ParseAPIErrorCode(s string) (APIErrorCode, error) {
	return apiErrorCodes.Parse(s)
}

// Retryable reports whether the same request may succeed later without
// the user changing anything.
func (c APIErrorCode) Retryable() bool {
	switch c {
	case APITooManyRequests, APIUpstreamUnavailable, APIModelUnavailable:
		return true
	case APIUnknown, APIInvalidRequest, APIInvalidKey, APIInsufficientBalance,
		APIAccountSuspended, APIModelNotFound, APIModelError:
		return false
	}
	return false
}

// APIError is an error response from the wandersim API.
type APIError struct {
	// Status is the HTTP status code.
	Status int
	Code   APIErrorCode
	// Raw is the code string as the API sent it, kept when Code is
	// APIUnknown or APIInvalidRequest so nothing is lost.
	Raw     string
	Message string
	// Model is the model the failed call asked for, when it named one:
	// an unreachable upstream is usually one model's, not the API's.
	Model ModelID
}

func (e *APIError) Error() string {
	if e.Model != "" {
		return fmt.Sprintf("wandersim api: %s: %d %s: %s", e.Model, e.Status, e.Code, e.Message)
	}
	return fmt.Sprintf("wandersim api: %d %s: %s", e.Status, e.Code, e.Message)
}

// Retryable lets the resilience middleware retry the call.
// An unrecognised code is judged by its status: an overloaded or
// unreachable upstream (429, 502, 503) is worth trying again.
func (e *APIError) Retryable() bool {
	return e.Code.Retryable() || e.Code == APIUnknown && e.Overloaded()
}

// Overloaded reports whether the upstream was overloaded or unreachable
// (429, 502, 503), which the account gate backs off from.
func (e *APIError) Overloaded() bool {
	switch e.Code {
	case APITooManyRequests, APIUpstreamUnavailable, APIModelUnavailable:
		return true
	case APIUnknown, APIInvalidRequest, APIInvalidKey, APIInsufficientBalance,
		APIAccountSuspended, APIModelNotFound, APIModelError:
	}
	return e.Status == http.StatusTooManyRequests || e.Status == http.StatusBadGateway || e.Status == http.StatusServiceUnavailable
}
