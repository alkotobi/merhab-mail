//go:build !unix

package opencode

import (
	"os/exec"
	"syscall"
)

// setupProc is a no-op on platforms without process groups.
func setupProc(cmd *exec.Cmd) {}

func termSignal() syscall.Signal { return syscall.SIGTERM }

func killSignal() syscall.Signal { return syscall.SIGKILL }

// signalProc force-kills the command; process groups are unavailable here.
func signalProc(cmd *exec.Cmd, _ syscall.Signal) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	return cmd.Process.Kill()
}
