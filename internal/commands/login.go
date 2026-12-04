package commands

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode"

	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
)

// Names of the sign-in commands.
const (
	LoginName  Name = "login"
	LogoutName Name = "logout"
)

// KeyChecker asks the wandersim API whether a key works.
type KeyChecker interface {
	// CheckKey lists the models key can use and returns how many there
	// are. A rejected key fails with a *domain.APIError; no error may
	// quote the key.
	CheckKey(ctx context.Context, key domain.APIKey) (models int, err error)
}

// Account says where keys come from, for the sign-in copy.
type Account struct {
	// Env is the environment variable that holds a key and wins over
	// the saved one.
	Env string
	// Prefix starts every key.
	Prefix string
	// Timeout bounds the check.
	Timeout time.Duration
	// Dashboard is where keys are shown and re-rolled; SignUp makes an
	// account.
	Dashboard string
	SignUp    string
}

// Login opens a masked entry for the API key. Enter checks the key with
// the API and saves it only if the API accepts it; an existing key is
// replaced. The key is never shown, echoed or put in the prompt history.
func Login(keys ports.KeyStore, check KeyChecker, acct Account) Command {
	return Func{N: LoginName, F: func(ctx context.Context, spec Spec, _ Invocation) Outcome {
		cur, err := keys.APIKey(ctx)
		if err != nil && !errors.Is(err, ports.ErrNoAPIKey) {
			return failed(err)
		}
		return Open{View: &loginView{keys: keys, check: check, acct: acct, spec: spec, current: cur}}
	}}
}

// Logout forgets the saved key. A key from the environment stays, and
// the notice says how to remove it.
func Logout(keys ports.KeyStore, acct Account) Command {
	return Func{N: LogoutName, F: func(ctx context.Context, spec Spec, _ Invocation) Outcome {
		before, err := keys.APIKey(ctx)
		if err != nil && !errors.Is(err, ports.ErrNoAPIKey) {
			return failed(err)
		}
		if err := keys.Forget(ctx); err != nil {
			return failed(err)
		}
		after, err := keys.APIKey(ctx)
		switch {
		case err == nil:
			return Notice{Text: spec.Msg("env_stays", after, acct.Env), Tone: kit.ToneDanger}
		case !errors.Is(err, ports.ErrNoAPIKey):
			return failed(err)
		case before.Empty():
			return Notice{Text: spec.Msg("none"), Tone: kit.ToneMuted}
		}
		return Notice{Text: spec.Msg("signed_out", before), Tone: kit.ToneSuccess}
	}}
}

type loginView struct {
	keys  ports.KeyStore
	check KeyChecker
	acct  Account
	spec  Spec
	// current is the key in use, if any, shown redacted.
	current domain.APIKey
	typed   []rune
	status  string
}

// Type takes typed or pasted text. Spaces and line breaks around a
// pasted key are dropped.
func (v *loginView) Type(text string) {
	for _, r := range text {
		if !unicode.IsSpace(r) && !unicode.IsControl(r) {
			v.typed = append(v.typed, r)
		}
	}
	v.status = ""
}

func (v *loginView) Nav(_ context.Context, n Nav) (Outcome, bool) {
	switch n {
	case NavCancel:
		v.typed = nil
		return None{}, true
	case NavErase:
		if len(v.typed) > 0 {
			v.typed = v.typed[:len(v.typed)-1]
		}
		v.status = ""
	case NavSelect:
		key := domain.APIKey(string(v.typed))
		switch {
		case key.Empty():
			v.status = v.spec.Msg("need_key")
		case !key.Shaped(v.acct.Prefix):
			v.status = v.spec.Msg("bad_shape", v.acct.Prefix)
		default:
			v.typed = nil
			return Batch{
				Notice{Text: v.spec.Msg("checking", key), Tone: kit.ToneMuted},
				Task{Run: func(ctx context.Context) Outcome { return v.signIn(ctx, key) }},
			}, true
		}
	case NavUp, NavDown:
	}
	return nil, false
}

// signIn checks key with the API, then saves it.
func (v *loginView) signIn(ctx context.Context, key domain.APIKey) Outcome {
	ctx, cancel := context.WithTimeout(ctx, v.acct.Timeout)
	defer cancel()
	n, err := v.check.CheckKey(ctx, key)
	if err != nil {
		return Failure{Err: err}
	}
	if err := v.keys.Save(ctx, key); err != nil {
		return failed(err)
	}
	ok := Notice{Text: v.spec.Msg("signed_in", key, n), Tone: kit.ToneSuccess}
	if inUse, err := v.keys.APIKey(ctx); err == nil && inUse != key {
		return Batch{ok, Notice{Text: v.spec.Msg("env_wins", v.acct.Env, inUse), Tone: kit.ToneDanger}}
	}
	return ok
}

func (v *loginView) Lines(k *kit.Kit, width int) []string {
	g := k.Glyphs()
	about := v.spec.Msg("new", v.acct.SignUp)
	if !v.current.Empty() {
		about = v.spec.Msg("replace", v.current)
	}
	label := v.spec.Msg("field") + " "
	// One mask per character, as many as fit beside the label and caret.
	room := max(1, width-kit.Width(panelIndent+label)-1)
	field := k.Paint(kit.ToneStrong, strings.Repeat(g.Mask, min(len(v.typed), room)))
	if len(v.typed) == 0 {
		field = k.Paint(kit.ToneDim, v.spec.Msg("placeholder", v.acct.Prefix))
	}
	entry := k.Paint(kit.ToneMuted, label) + field + k.Caret(true)
	foot := k.Paint(kit.ToneMuted, v.spec.Msg("legend", v.acct.Dashboard))
	if v.status != "" {
		foot = k.Paint(kit.ToneDanger, v.status)
	}
	rows := []string{k.Paint(kit.ToneMuted, about), entry, foot}
	out := make([]string, 0, len(rows)+1)
	out = append(out, panelHead(k, v.spec, width))
	for _, l := range rows {
		out = append(out, k.Truncate(panelIndent+l, width))
	}
	return out
}

// panelIndent sets panel lines in under the title.
const panelIndent = "  "
