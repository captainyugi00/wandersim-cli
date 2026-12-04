package roster

import (
	"testing"

	"github.com/captainyugi00/wandersim-cli/internal/domain"
)

func signalled(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

func TestWatchBroadcasts(t *testing.T) {
	r := newRoster()
	a, stopA := r.Watch()
	defer stopA()
	b, stopB := r.Watch()
	r.Apply(domain.AgentStatusChanged{Meta: meta("a1"), Status: domain.AgentWorking})
	if !signalled(a) || !signalled(b) {
		t.Fatal("every watcher is signalled")
	}
	stopB()
	r.Apply(domain.AgentStatusChanged{Meta: meta("a1"), Status: domain.AgentDone})
	if signalled(b) {
		t.Fatal("a stopped watcher is not signalled")
	}
	if !signalled(a) {
		t.Fatal("the other watcher still is")
	}
}
