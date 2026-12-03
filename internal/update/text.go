package update

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
)

// TextFile is the update copy, relative to the asset root.
const TextFile = "update.json"

// Message keys every TextFile must define.
const (
	MsgNewer    = "newer"
	MsgCurrent  = "current"
	MsgNone     = "none"
	MsgDevBuild = "dev_build"
	MsgFailed   = "failed"
)

var requiredMessages = []string{MsgNewer, MsgCurrent, MsgNone, MsgDevBuild, MsgFailed}

// Text is the update copy: format strings by key.
type Text map[string]string

// Msg formats the message key.
func (t Text) Msg(key string, args ...any) string { return fmt.Sprintf(t[key], args...) }

// LoadText decodes the update copy, failing on a missing key.
func LoadText(fsys fs.FS) (Text, error) {
	raw, err := fs.ReadFile(fsys, TextFile)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var t Text
	if err := dec.Decode(&t); err != nil {
		return nil, fmt.Errorf("update: %s: %w", TextFile, err)
	}
	for _, k := range requiredMessages {
		if t[k] == "" {
			return nil, fmt.Errorf("update: %s: %q is missing", TextFile, k)
		}
	}
	return t, nil
}
