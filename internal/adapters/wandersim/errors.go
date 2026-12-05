package wandersim

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

// Errors this package detects itself.
var (
	ErrTooLarge = errors.New("wandersim: response too large")
	ErrProtocol = errors.New("wandersim: malformed response")
)

// truncatedError is a stream that ended before the API said it was
// done. Sending the call again may succeed.
type truncatedError struct{}

func (truncatedError) Error() string   { return "wandersim: stream ended before [DONE]" }
func (truncatedError) Retryable() bool { return true }

// ErrTruncated is returned when the stream ends without a finish.
var ErrTruncated error = truncatedError{}

// invalidRequestCodes are the API's 400 codes, all one kind to the CLI:
// the request was malformed.
var invalidRequestCodes = []string{"invalid_json", "invalid_max_tokens", "invalid_stream", "invalid_n"}

// statusCodes is the documented code of each error status, used when a
// reply has the status but not the JSON error body (a proxy's page).
var statusCodes = map[int]domain.APIErrorCode{
	http.StatusBadRequest:         domain.APIInvalidRequest,
	http.StatusUnauthorized:       domain.APIInvalidKey,
	http.StatusPaymentRequired:    domain.APIInsufficientBalance,
	http.StatusForbidden:          domain.APIAccountSuspended,
	http.StatusNotFound:           domain.APIModelNotFound,
	http.StatusTooManyRequests:    domain.APITooManyRequests,
	http.StatusBadGateway:         domain.APIUpstreamUnavailable,
	http.StatusServiceUnavailable: domain.APIModelUnavailable,
}

// errorBody is the API's error shape: {"error":{"message","type","code"}}.
type errorBody struct {
	Error *apiError `json:"error"`
}

type apiError struct {
	Message string `json:"message"`
	Type    string `json:"type"`
	// Code is usually a string; a passed-through model error may carry a
	// number.
	Code json.RawMessage `json:"code"`
}

// code returns the code as text, whatever its JSON type.
func (e apiError) code() string {
	var s string
	if json.Unmarshal(e.Code, &s) == nil {
		return s
	}
	if raw := bytes.TrimSpace(e.Code); len(raw) > 0 && !bytes.Equal(raw, []byte("null")) {
		return string(raw)
	}
	return ""
}

// toDomain classifies the error. A documented code maps to its enum
// value; one of the 400 codes to APIInvalidRequest; no code at all to
// APIModelError (the model's own error, passed through with its
// message); any other code to APIUnknown. Raw always keeps the code
// as sent.
func (e apiError) toDomain(status int) *domain.APIError {
	raw := e.code()
	out := &domain.APIError{Status: status, Raw: raw, Message: e.Message}
	switch c, err := domain.ParseAPIErrorCode(raw); {
	case raw == "":
		out.Code = domain.APIModelError
	case err == nil:
		out.Code = c
	case slices.Contains(invalidRequestCodes, raw):
		out.Code = domain.APIInvalidRequest
	default:
		out.Code = domain.APIUnknown
	}
	if out.Message == "" {
		out.Message = http.StatusText(status)
	}
	return out
}

// replyError turns a non-2xx reply into an error: the API's documented
// error as *domain.APIError, else a *domain.APIError from the status
// when the status is documented, else a *ports.StatusError. A wait the
// reply asks for in Retry-After is kept.
func replyError(status int, retryAfter string, raw []byte) error {
	var body errorBody
	var out *domain.APIError
	switch code, known := statusCodes[status]; {
	case json.Unmarshal(raw, &body) == nil && body.Error != nil:
		out = body.Error.toDomain(status)
	case known:
		out = &domain.APIError{Status: status, Code: code, Raw: code.String(), Message: snippet(raw, status)}
	default:
		return &ports.StatusError{Status: status, Msg: snippet(raw, status), RetryAfter: parseRetryAfter(retryAfter)}
	}
	if d := parseRetryAfter(retryAfter); d > 0 {
		return &delayedError{APIError: out, wait: d}
	}
	return out
}

// forModel names model in err when err is an API error: a 502 or 503
// is usually one model's upstream, and the API's message does not say
// which.
func forModel(err error, model domain.ModelID) error {
	var api *domain.APIError
	if errors.As(err, &api) && api.Model == "" {
		api.Model = model
	}
	return err
}

// maxSnippet caps how much of a non-JSON error body becomes the message.
const maxSnippet = 200

// snippet is the start of an unexpected error body, or the status text.
func snippet(raw []byte, status int) string {
	s := strings.TrimSpace(string(raw))
	if s == "" {
		return http.StatusText(status)
	}
	if r := []rune(s); len(r) > maxSnippet {
		s = string(r[:maxSnippet]) + "…"
	}
	return s
}

// parseRetryAfter reads a Retry-After header in seconds; dates and
// garbage give zero.
func parseRetryAfter(v string) time.Duration {
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || n <= 0 {
		return 0
	}
	return time.Duration(n) * time.Second
}

// delayedError is an API error that names how long to wait before
// trying again; mw/resilience honours it through ports.Delayer.
type delayedError struct {
	*domain.APIError
	wait time.Duration
}

func (e *delayedError) Unwrap() error        { return e.APIError }
func (e *delayedError) Delay() time.Duration { return e.wait }
