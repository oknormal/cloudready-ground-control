package update

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"time"
)

func below(*exec.Cmd) {}

func hidden(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true} }

// swap can't write over a program that runs, but it can give it another name. That one goes with the folder of the update.
func swap(from, to string) error {
	aside := fmt.Sprintf("%s-aside-%d", from, time.Now().UnixNano())
	if err := os.Rename(to, aside); err != nil {
		return err
	}
	if err := os.Rename(from, to); err != nil {
		return errors.Join(err, os.Rename(aside, to))
	}
	return nil
}

// Replace isn't there on Windows: the program goes on as the Keeper itself.
func Replace(string, []string) error { return errors.ErrUnsupported }

// mine: what counts there is whether the folder can be written.
func mine(path string) bool { _, err := os.Stat(path); return err == nil }
