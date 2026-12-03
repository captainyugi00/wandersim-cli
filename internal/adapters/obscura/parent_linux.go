package obscura

import (
	"os/exec"
	"syscall"
)

// keepWithParent makes the kernel kill obscura if the CLI dies without
// closing the manager, so even a crash leaves no orphan.
func keepWithParent(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
}
