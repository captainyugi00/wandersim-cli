package ports

import (
	"fmt"

	"github.com/captainyugi00/wandersim-cli/internal/enum"
)

// TransportErrorKind classifies a failed request, so retry policy can
// decide without knowing which transport ran it.
type TransportErrorKind uint8

// Transport error kinds.
const (
	// TransportUnavailable: the transport cannot run (e.g. Python or wreq
	// missing). Retrying will not help until the user fixes it.
	TransportUnavailable TransportErrorKind = iota
	// TransportExited: the transport process died mid-request.
	TransportExited
	TransportConnect
	TransportTimeout
	TransportTLS
	TransportProtocol
	TransportCancelled
	TransportInternal
)

var transportKinds = enum.New[TransportErrorKind]("transport error",
	"unavailable", "exited", "connect", "timeout", "tls", "protocol", "cancelled", "internal")

// String names the kind.
func (k TransportErrorKind) String() string { return transportKinds.Name(k) }

// ParseTransportErrorKind maps a wire name to a kind.
func ParseTransportErrorKind(s string) (TransportErrorKind, error) { return transportKinds.Parse(s) }

// Retryable reports whether the same request may succeed if sent again.
func (k TransportErrorKind) Retryable() bool {
	switch k {
	case TransportExited, TransportConnect, TransportTimeout, TransportInternal:
		return true
	case TransportUnavailable, TransportTLS, TransportProtocol, TransportCancelled:
		return false
	default:
		return false
	}
}

// TransportError is the error every Transport returns for a failed
// request.
type TransportError struct {
	Kind TransportErrorKind
	Msg  string
}

func (e *TransportError) Error() string { return fmt.Sprintf("transport %s: %s", e.Kind, e.Msg) }

// Retryable reports whether the request may succeed if sent again.
func (e *TransportError) Retryable() bool { return e.Kind.Retryable() }
