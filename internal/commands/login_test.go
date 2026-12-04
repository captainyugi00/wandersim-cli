package commands

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/domain"
	"github.com/captainyugi00/wandersim-cli/internal/ports"
	"github.com/captainyugi00/wandersim-cli/internal/testutil/golden"
)

const secret = "ws_topsecretvalue9876"

// memKeys is a key store in memory, with an optional environment key
// that wins and that Forget leaves.
type memKeys struct {
	saved, env domain.APIKey
	saves      int
}

func (m *memKeys) APIKey(context.Context) (domain.APIKey, error) {
	switch {
	case !m.env.Empty():
		return m.env, nil
	case !m.saved.Empty():
		return m.saved, nil
	}
	return "", ports.ErrNoAPIKey
}

func (m *memKeys) Save(_ context.Context, k domain.APIKey) error {
	m.saved = k
	m.saves++
	return nil
}

func (m *memKeys) Forget(context.Context) error {
	m.saved = ""
	return nil
}

// checker answers every key with models, or fails with err.
type checker struct {
	models int
	err    error
	got    []domain.APIKey
}

func (c *checker) CheckKey(_ context.Context, k domain.APIKey) (int, error) {
	c.got = append(c.got, k)
	return c.models, c.err
}

var testAccount = Account{
	Env: "WANDERSIM_API_KEY", Prefix: "ws_", Timeout: time.Second,
	Dashboard: "https://wandersim.lol/dashboard", SignUp: "https://wandersim.lol/login?mode=sign-up",
}

func loginSet(t *testing.T, keys ports.KeyStore, c KeyChecker) *Set {
	t.Helper()
	cat, err := LoadCatalogue(assets.FS())
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewSet(subset(cat, LoginName, LogoutName), Login(keys, c, testAccount), Logout(keys, testAccount))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func openLogin(t *testing.T, s *Set) View {
	t.Helper()
	o, ok := mustRun(t, s, "/login").(Open)
	if !ok {
		t.Fatal("/login opens the key entry")
	}
	return o.View
}

// signIn types key into the entry, presses enter, and runs the check.
func signIn(t *testing.T, v View, key string) Outcome {
	t.Helper()
	v.Type(key)
	b, ok := mustOutcome(t, v).(Batch)
	if !ok || len(b) != 2 {
		t.Fatalf("enter checks the key: %+v", b)
	}
	if n, ok := b[0].(Notice); !ok || strings.Contains(n.Text, "topsecret") {
		t.Fatalf("the checking notice must not show the key: %+v", b[0])
	}
	task, ok := b[1].(Task)
	if !ok {
		t.Fatalf("the check runs as a task: %+v", b[1])
	}
	return task.Run(context.Background())
}

func TestLoginMasksAndSaves(t *testing.T) {
	keys, c := &memKeys{}, &checker{models: 7}
	v := openLogin(t, loginSet(t, keys, c))
	golden.Assert(t, "login_empty", render(t, v))
	v.Type("  " + secret + "\n")
	screen := render(t, v)
	golden.Assert(t, "login_typed", screen)
	if strings.Contains(screen, "topsecret") {
		t.Fatal("the entry shows the key")
	}
	v.Type("")
	out := signIn(t, v, "")
	n, ok := out.(Notice)
	if !ok || n.Tone != kit.ToneSuccess || !strings.Contains(n.Text, "ws_…9876") || !strings.Contains(n.Text, "7 models") {
		t.Fatalf("signed in notice: %+v", out)
	}
	if strings.Contains(n.Text, "topsecret") || keys.saved != secret || len(c.got) != 1 || c.got[0] != secret {
		t.Fatalf("saved %q checked %v", keys.saved.Reveal(), c.got)
	}
}

func TestLoginReplacesAKey(t *testing.T) {
	keys := &memKeys{saved: "ws_oldkeyvalue1111"}
	v := openLogin(t, loginSet(t, keys, &checker{models: 1}))
	if !strings.Contains(render(t, v), "replaces the key in use, ws_…1111") {
		t.Fatalf("the entry names the key it replaces:\n%s", render(t, v))
	}
	if _, ok := signIn(t, v, secret).(Notice); !ok || keys.saved != secret {
		t.Fatalf("replaced with %v", keys.saved)
	}
}

func TestLoginRefusesBeforeChecking(t *testing.T) {
	c := &checker{}
	v := openLogin(t, loginSet(t, &memKeys{}, c))
	if _, done := v.Nav(context.Background(), NavSelect); done || !strings.Contains(render(t, v), "paste your key first") {
		t.Fatal("an empty entry stays open")
	}
	v.Type("sk-notawandersimkey")
	if _, done := v.Nav(context.Background(), NavSelect); done || !strings.Contains(render(t, v), "keys start with ws_") {
		t.Fatalf("a key of the wrong shape stays open:\n%s", render(t, v))
	}
	if strings.Contains(render(t, v), "notawandersim") {
		t.Fatal("the refusal quotes the key")
	}
	nav(v, NavErase)
	if len(c.got) != 0 {
		t.Fatal("nothing is checked until the shape is right")
	}
	if out, done := v.Nav(context.Background(), NavCancel); !done || out != (None{}) {
		t.Fatal("esc cancels")
	}
}

func TestLoginRejectedKeyIsNotSaved(t *testing.T) {
	keys := &memKeys{}
	apiErr := &domain.APIError{Status: 401, Code: domain.APIInvalidKey, Message: "invalid api key"}
	out := signIn(t, openLogin(t, loginSet(t, keys, &checker{err: apiErr})), secret)
	f, ok := out.(Failure)
	if !ok || !errors.Is(f.Err, apiErr) {
		t.Fatalf("a rejected key is a failure for the shell's guidance: %+v", out)
	}
	if keys.saves != 0 {
		t.Fatal("a rejected key must not be saved")
	}
}

func TestLoginWarnsWhenTheEnvironmentWins(t *testing.T) {
	keys := &memKeys{env: "ws_fromenvironment2222"}
	b, ok := signIn(t, openLogin(t, loginSet(t, keys, &checker{models: 3})), secret).(Batch)
	if !ok || len(b) != 2 {
		t.Fatalf("want a success and a warning: %+v", b)
	}
	if n, ok := b[1].(Notice); !ok || n.Tone != kit.ToneDanger || !strings.Contains(n.Text, "$WANDERSIM_API_KEY") ||
		!strings.Contains(n.Text, "ws_…2222") {
		t.Fatalf("warning %+v", b[1])
	}
}

func TestLogout(t *testing.T) {
	tests := []struct {
		name string
		keys *memKeys
		want string
		tone kit.Tone
	}{
		{"saved", &memKeys{saved: secret}, "signed out · ws_…9876 forgotten", kit.ToneSuccess},
		{"none", &memKeys{}, "no key is saved", kit.ToneMuted},
		{"environment", &memKeys{saved: secret, env: "ws_fromenvironment2222"}, "ws_…2222 still comes from $WANDERSIM_API_KEY", kit.ToneDanger},
	}
	for _, tt := range tests {
		n, ok := mustRun(t, loginSet(t, tt.keys, &checker{}), "/logout").(Notice)
		if !ok || !strings.Contains(n.Text, tt.want) || n.Tone != tt.tone {
			t.Errorf("%s: %+v", tt.name, n)
		}
		if tt.keys.saved != "" || strings.Contains(n.Text, "topsecret") {
			t.Errorf("%s: the saved key is forgotten and never shown", tt.name)
		}
	}
}
