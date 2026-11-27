//go:build unix

package opencode

import (
	"os/exec"
	"syscall"
)

// setupProc puts the server in its own process group so shutdown can signal
// the whole tree (the opencode launcher is a wrapper script around the real
// binary).
func setupProc(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func termSignal() syscall.Signal { return syscall.SIGTERM }

func killSignal() syscall.Signal { return syscall.SIGKILL }

// signalProc sends sig to the command's process group.
func signalProc(cmd *exec.Cmd, sig syscall.Signal) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	return syscall.Kill(-cmd.Process.Pid, sig)
}
