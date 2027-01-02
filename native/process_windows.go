package native

import (
	"os"
	"os/exec"
	"strconv"
	"syscall"

	"golang.org/x/sys/windows"
)

// detach keeps a console window from opening.
func detach(command *exec.Cmd) {
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW | windows.CREATE_NEW_PROCESS_GROUP}
}

// terminate also ends the processes that it has started. Windows can't ask
// programs without a window.
func terminate(p *os.Process) {
	command := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(p.Pid))
	detach(command)
	if command.Run() != nil {
		kill(p)
	}
}

func kill(p *os.Process) { p.Kill() }
