package update

import (
	"os"
	"os/exec"
	"syscall"
)

func below(*exec.Cmd) {}

func hidden(*exec.Cmd) {}

func swap(from, to string) error { return os.Rename(from, to) }

func Replace(program string, arguments []string) error {
	return syscall.Exec(program, append([]string{program}, arguments...), os.Environ())
}
