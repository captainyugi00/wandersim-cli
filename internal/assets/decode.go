package assets

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
)

// Decode reads the JSON file name from fsys into v, rejecting fields v
// does not declare, so a typo in a data file fails loudly.
func Decode(fsys fs.FS, name string, v any) error {
	raw, err := fs.ReadFile(fsys, name)
	if err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}
