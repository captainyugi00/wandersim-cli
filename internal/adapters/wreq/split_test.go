package wreq

import (
	"encoding/binary"
	"encoding/json"
)

// splitRequest decodes a REQUEST payload; only the fake sidecar needs it.
func splitRequest(p []byte) (requestMeta, []byte, error) {
	var meta requestMeta
	if len(p) < lenSize {
		return meta, nil, errFrame
	}
	end := lenSize + int(binary.BigEndian.Uint32(p))
	if end > len(p) {
		return meta, nil, errFrame
	}
	if err := json.Unmarshal(p[lenSize:end], &meta); err != nil {
		return meta, nil, err
	}
	return meta, p[end:], nil
}
