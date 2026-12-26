package update

import (
	"os"
	"os/exec"
	"syscall"
)

// below has a program end when this one is killed, so that there are never two.
func below(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM} }

func hidden(*exec.Cmd) {}

func swap(from, to string) error { return os.Rename(from, to) }

// Replace has another program go on in the place of this one, for whoever started it.
func Replace(program string, arguments []string) error {
	return syscall.Exec(program, append([]string{program}, arguments...), os.Environ())
}
