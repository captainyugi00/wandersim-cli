package tui

import (
	"errors"
	"fmt"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

// APIText is the guidance shown when the wandersim API refuses a call,
// one line per error code. Fields ending in a verb are fmt templates:
// links take a URL, the pass-through ones the API's own message.
type APIText struct {
	// Title heads every card with the status and code.
	Title               string `json:"title"`
	InvalidKey          string `json:"invalid_key"`
	InsufficientBalance string `json:"insufficient_balance"`
	AccountSuspended    string `json:"account_suspended"`
	ModelNotFound       string `json:"model_not_found"`
	TooManyRequests     string `json:"too_many_requests"`
	UpstreamUnavailable string `json:"upstream_unavailable"`
	ModelUnavailable    string `json:"model_unavailable"`
	ModelError          string `json:"model_error"`
	InvalidRequest      string `json:"invalid_request"`
	Unknown             string `json:"unknown"`
	// NoKeyTitle heads the card for a turn refused because no API key
	// is set; NoKey says what to do (the key variable, the sign-up page).
	NoKeyTitle string `json:"no_key_title"`
	NoKey      string `json:"no_key"`
}

// GuidanceEntry is a card that says what an API error means and what
// to do about it.
type GuidanceEntry struct {
	Title string
	Body  string
}

// Lines implements Entry.
func (e *GuidanceEntry) Lines(k *kit.Kit, width int) []string {
	g := k.Glyphs()
	bar := k.Paint(kit.ToneDanger, g.Box.Vertical) + " "
	head := k.Truncate(bar+k.Paint(kit.ToneDanger, g.Cross+" "+e.Title), width)
	return append([]string{head}, wrap(k, e.Body, width, kit.ToneText, bar, bar)...)
}

// Version implements Entry; a card never changes.
func (e *GuidanceEntry) Version() uint64 { return 0 }

// guidance returns the card for err, if it is an API error or a call
// refused because no API key is set.
func (m *Model) guidance(err error) (*GuidanceEntry, bool) {
	t, links := m.opts.Text.API, m.opts.Links
	if errors.Is(err, ports.ErrNoAPIKey) {
		return &GuidanceEntry{Title: t.NoKeyTitle, Body: fmt.Sprintf(t.NoKey, m.opts.KeyEnv, links.SignUp)}, true
	}
	var api *domain.APIError
	if !errors.As(err, &api) {
		return nil, false
	}
	code := api.Code.String()
	if api.Raw != "" {
		code = api.Raw
	}
	var body string
	switch api.Code {
	case domain.APIInvalidKey:
		body = fmt.Sprintf(t.InvalidKey, links.Dashboard)
	case domain.APIInsufficientBalance:
		body = fmt.Sprintf(t.InsufficientBalance, links.Billing)
	case domain.APIAccountSuspended:
		body = fmt.Sprintf(t.AccountSuspended, links.Support)
	case domain.APIModelNotFound:
		body = t.ModelNotFound
	case domain.APITooManyRequests:
		body = t.TooManyRequests
	case domain.APIUpstreamUnavailable:
		body = t.UpstreamUnavailable
	case domain.APIModelUnavailable:
		body = t.ModelUnavailable
	case domain.APIModelError:
		body = fmt.Sprintf(t.ModelError, api.Message)
	case domain.APIInvalidRequest:
		body = fmt.Sprintf(t.InvalidRequest, api.Message)
	case domain.APIUnknown:
		body = fmt.Sprintf(t.Unknown, api.Message)
	}
	return &GuidanceEntry{Title: fmt.Sprintf(t.Title, api.Status, code), Body: body}, true
}

// fail shows err: the guidance card for an API error, else a notice.
func (m *Model) fail(err error) {
	if card, ok := m.guidance(err); ok {
		m.transcript.Append(card)
		return
	}
	m.transcript.Append(&NoticeEntry{Text: err.Error(), Tone: kit.ToneDanger})
}
