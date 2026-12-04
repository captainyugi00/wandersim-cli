package doctor

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

// TextFile is the copy of `wandersim doctor` and `wandersim setup`,
// relative to the asset root.
const TextFile = "doctor.json"

// Message keys every TextFile must define, besides a mark per status,
// a setup message per stage and a label per registered check.
const (
	MsgSummaryOK   = "summary_ok"
	MsgSummaryFail = "summary_fail"

	MsgVersionCurrent = "version_current"
	MsgVersionNewer   = "version_newer"
	MsgVersionDev     = "version_dev"
	MsgVersionUnknown = "version_unknown"
	MsgPythonEnv      = "python_env"
	MsgPythonSystem   = "python_system"
	MsgPythonMissing  = "python_missing"
	MsgWreqOK         = "wreq_ok"
	MsgWreqMismatch   = "wreq_mismatch"
	MsgWreqMissing    = "wreq_missing"
	MsgSidecarOK      = "sidecar_ok"
	MsgSidecarFailed  = "sidecar_failed"
	MsgObscuraOK      = "obscura_ok"
	MsgObscuraMissing = "obscura_missing"
	MsgObscuraBroken  = "obscura_broken"
	MsgKeyOK          = "key_ok"
	MsgKeyMissing     = "key_missing"
	MsgKeyFailed      = "key_failed"
	MsgKeyMock        = "key_mock"
	MsgDirOK          = "dir_ok"
	MsgDirFailed      = "dir_failed"

	MsgSetupSystem    = "setup_system"
	MsgSetupDisabled  = "setup_disabled"
	MsgSetupFailed    = "setup_failed"
	MsgSetupCancelled = "setup_cancelled"

	MsgBrowserDisabled    = "browser_disabled"
	MsgBrowserUnsupported = "browser_unsupported"
	MsgBrowserFailed      = "browser_failed"

	// msgHintPrefix + GOOS is the per-OS hint for installing Python;
	// hintDefault covers every other OS.
	msgHintPrefix = "hint_python_"
	hintDefault   = "default"
	hintWindows   = "windows"
	hintDarwin    = "darwin"

	markPrefix  = "mark_"
	labelPrefix = "check_"
	setupPrefix = "setup_"
	// browserPrefix + a domain.BrowserStage announces that stage.
	browserPrefix = "browser_"
)

var requiredMessages = []string{
	MsgSummaryOK, MsgSummaryFail,
	MsgVersionCurrent, MsgVersionNewer, MsgVersionDev, MsgVersionUnknown,
	MsgPythonEnv, MsgPythonSystem, MsgPythonMissing,
	MsgWreqOK, MsgWreqMismatch, MsgWreqMissing, MsgSidecarOK, MsgSidecarFailed,
	MsgObscuraOK, MsgObscuraMissing, MsgObscuraBroken, MsgKeyOK, MsgKeyMissing, MsgKeyFailed, MsgKeyMock, MsgDirOK, MsgDirFailed,
	MsgSetupSystem, MsgSetupDisabled, MsgSetupFailed, MsgSetupCancelled,
	MsgBrowserDisabled, MsgBrowserUnsupported, MsgBrowserFailed,
	msgHintPrefix + hintDefault, msgHintPrefix + hintWindows, msgHintPrefix + hintDarwin,
}

// Text is the copy: format strings by key.
type Text map[string]string

// Msg formats the message key.
func (t Text) Msg(key string, args ...any) string { return fmt.Sprintf(t[key], args...) }

// Mark is the status column for s.
func (t Text) Mark(s Status) string { return t[markPrefix+s.String()] }

// Label is the check's name as printed; the raw name if the copy has
// none.
func (t Text) Label(n Name) string {
	if l, ok := t[labelPrefix+string(n)]; ok {
		return l
	}
	return string(n)
}

// HasLabel reports whether the copy labels the check.
func (t Text) HasLabel(n Name) bool {
	_, ok := t[labelPrefix+string(n)]
	return ok
}

// Stage announces a setup stage.
func (t Text) Stage(s domain.SetupStage, args ...any) string {
	return t.Msg(setupPrefix+s.String(), args...)
}

// BrowserStage announces a stage of installing obscura.
func (t Text) BrowserStage(s domain.BrowserStage, args ...any) string {
	return t.Msg(browserPrefix+s.String(), args...)
}

// PythonHint tells the user how to get Python (or uv) on goos.
func (t Text) PythonHint(goos, minPython string) string {
	key := msgHintPrefix + goos
	if _, ok := t[key]; !ok {
		key = msgHintPrefix + hintDefault
	}
	return t.Msg(key, minPython)
}

// LoadText decodes the copy, failing on a missing key.
func LoadText(fsys fs.FS) (Text, error) {
	raw, err := fs.ReadFile(fsys, TextFile)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var t Text
	if err := dec.Decode(&t); err != nil {
		return nil, fmt.Errorf("doctor: %s: %w", TextFile, err)
	}
	keys := append([]string(nil), requiredMessages...)
	for _, s := range Statuses() {
		keys = append(keys, markPrefix+s.String())
	}
	for _, s := range domain.SetupStages() {
		keys = append(keys, setupPrefix+s.String())
	}
	for _, s := range domain.BrowserStages() {
		keys = append(keys, browserPrefix+s.String())
	}
	for _, k := range keys {
		if t[k] == "" {
			return nil, fmt.Errorf("doctor: %s: %q is missing", TextFile, k)
		}
	}
	return t, nil
}
