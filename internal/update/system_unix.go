//go:build unix

package update

import (
	"os"
	"syscall"
)

// mine says whether a file belongs to the person, and not to the system or a package.
func mine(path string) bool {
	is, err := os.Stat(path)
	if err != nil {
		return false
	}
	has, ok := is.Sys().(*syscall.Stat_t)
	return ok && int(has.Uid) == os.Getuid()
}
