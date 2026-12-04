package domain

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestAPIKeyNeverPrints(t *testing.T) {
	k := APIKey("ws_supersecretvalue1234")
	for _, s := range []string{
		k.String(), fmt.Sprint(k), fmt.Sprintf("%v %s %q %+v %#v", k, k, k, k, k),
		fmt.Sprintf("%v", struct{ K APIKey }{k}),
	} {
		if strings.Contains(s, "supersecret") {
			t.Fatalf("key leaked: %s", s)
		}
	}
	b, err := json.Marshal(struct{ K APIKey }{k})
	if err != nil || strings.Contains(string(b), "supersecret") {
		t.Fatalf("key leaked in JSON: %s %v", b, err)
	}
	if k.String() != "ws_…1234" || k.Reveal() != "ws_supersecretvalue1234" {
		t.Fatalf("got %s", k)
	}
}

func TestAPIKeyShortAndEmpty(t *testing.T) {
	tests := []struct {
		key   APIKey
		shown string
		empty bool
	}{
		{"", "", true},
		{"  ", "…", true},
		{"ws_12", "…", false},
		{"nounderscorekey", "…", false},
	}
	for _, tt := range tests {
		if got := tt.key.String(); got != tt.shown {
			t.Errorf("%q: shown %q, want %q", tt.key.Reveal(), got, tt.shown)
		}
		if tt.key.Empty() != tt.empty {
			t.Errorf("%q: empty %v", tt.key.Reveal(), !tt.empty)
		}
	}
}

func TestAPIErrorCodes(t *testing.T) {
	for _, c := range []APIErrorCode{APITooManyRequests, APIUpstreamUnavailable, APIModelUnavailable} {
		if !c.Retryable() {
			t.Errorf("%s should retry", c)
		}
	}
	for _, c := range []APIErrorCode{APIInvalidKey, APIInsufficientBalance, APIModelNotFound, APIModelError} {
		if c.Retryable() {
			t.Errorf("%s should not retry", c)
		}
	}
	c, err := ParseAPIErrorCode("insufficient_balance")
	if err != nil || c != APIInsufficientBalance {
		t.Fatalf("parse: %v %v", c, err)
	}
	var retry interface{ Retryable() bool }
	var e error = &APIError{Status: 429, Code: APITooManyRequests, Message: "slow down"}
	if !errors.As(e, &retry) || !retry.Retryable() {
		t.Fatal("APIError must expose Retryable")
	}
	if !strings.Contains(e.Error(), "429 too_many_requests") {
		t.Fatal(e.Error())
	}
}

func TestAPIKeyShaped(t *testing.T) {
	tests := []struct {
		key  APIKey
		want bool
	}{
		{"ws_abc123", true},
		{"ws_", false},
		{"", false},
		{"sk_abc123", false},
		{"ws_abc 123", false},
		{"ws_abc\t123", false},
		{"ws_abc\x7f", false},
	}
	for _, tt := range tests {
		if got := tt.key.Shaped("ws_"); got != tt.want {
			t.Errorf("%q: shaped %v, want %v", tt.key.Reveal(), got, tt.want)
		}
	}
}
