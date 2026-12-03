package update

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"slices"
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
	// MsgStagePrefix + Stage.String() announces each install stage.
	MsgStagePrefix    = "stage_"
	MsgInstallFailed  = "install_failed"
	MsgRolledBack     = "rolled_back"
	MsgNoBackup       = "no_backup"
	MsgRollbackFailed = "rollback_failed"
	MsgFlags          = "flags"
)

var requiredMessages = []string{
	MsgNewer, MsgCurrent, MsgNone, MsgDevBuild, MsgFailed,
	MsgInstallFailed, MsgRolledBack, MsgNoBackup, MsgRollbackFailed, MsgFlags,
}

// StageMsg is the message key announcing stage s.
func StageMsg(s Stage) string { return MsgStagePrefix + s.String() }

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
	keys := slices.Clone(requiredMessages)
	for _, s := range Stages() {
		keys = append(keys, StageMsg(s))
	}
	for _, k := range keys {
		if t[k] == "" {
			return nil, fmt.Errorf("update: %s: %q is missing", TextFile, k)
		}
	}
	return t, nil
}
