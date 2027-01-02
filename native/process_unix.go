//go:build !windows

package native

import (
	"os"
	"os/exec"
	"syscall"
)

// detach keeps keys like Ctrl+C in the terminal from reaching it.
func detach(command *exec.Cmd) { command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

// terminate asks the process, and those it has started, to end.
func terminate(p *os.Process) { syscall.Kill(-p.Pid, syscall.SIGTERM) }

func kill(p *os.Process) { syscall.Kill(-p.Pid, syscall.SIGKILL) }
